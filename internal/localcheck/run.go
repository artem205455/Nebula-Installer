package localcheck

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"sync"

	"github.com/nebula-client/installer/internal/logx"
)

// ErrBusy is returned when a run is asked for while one is already in flight.
var ErrBusy = errors.New("a verification is already running")

// Statuses. They are set only from the script's own markers: a step that did
// not run is never reported as passed.
const (
	StatusRunning    = "running"
	StatusPassed     = "passed"
	StatusFailed     = "failed"
	StatusSkipped    = "skipped"
	StatusStopped    = "stopped"
	StatusUnfinished = "unfinished"
)

// The markers the script prints. They are the contract between it, this package
// and frontend/dist/app.js: the id after the marker is the id of the step.
const (
	markStart = "=== "
	markPass  = "--- PASS: "
	markFail  = "--- FAIL: "
	markSkip  = "--- SKIP: "
	markExit  = "--- EXIT: "
)

// StepResult is what one step did.
type StepResult struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Exit   int    `json:"exit"`
}

// Summary counts what the run reported. It is counted here, not in the window:
// a skipped step is counted apart from the ones that passed.
type Summary struct {
	Steps   int `json:"steps"`
	Passed  int `json:"passed"`
	Failed  int `json:"failed"`
	Skipped int `json:"skipped"`
}

// Result is what a finished run reported. Error is set when the run could not
// report any step at all, which the window shows instead of a clean summary.
type Result struct {
	ExitCode int          `json:"exitCode"`
	Steps    []StepResult `json:"steps"`
	Summary  Summary      `json:"summary"`
	Stopped  bool         `json:"stopped"`
	Error    string       `json:"error"`
}

// Runner runs the script for the window. One run at a time: every step writes
// into the same build cache and the same working copies, and two runs would
// fight over them.
type Runner struct {
	setup  Setup
	logger *logx.Logger

	mu      sync.Mutex
	running bool
	stopped bool
	cmd     *exec.Cmd
	cancel  context.CancelFunc
}

// NewRunner constructs a runner for one setup. A nil logger is accepted, which
// keeps the call sites clean when the log file could not be opened.
func NewRunner(setup Setup, logger *logx.Logger) *Runner {
	if logger == nil {
		logger = logx.Discard()
	}
	return &Runner{setup: setup, logger: logger}
}

// Setup is where this runner's script is.
func (r *Runner) Setup() Setup {
	return r.setup
}

// Running reports whether a run is in flight.
func (r *Runner) Running() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.running
}

// Run runs one step, or every step when only is empty, and returns when the
// script has finished. onLine receives every line as it arrives and onStep every
// status change, so the window follows the run instead of waiting for it.
func (r *Runner) Run(ctx context.Context, only string, onLine func(string), onStep func(StepResult)) (Result, error) {
	r.mu.Lock()
	if r.running {
		r.mu.Unlock()
		return Result{Error: ErrBusy.Error()}, ErrBusy
	}
	// Claim the slot while the lock is still held: two calls arriving at the
	// same time must not both pass the check above.
	r.running = true
	r.stopped = false
	r.mu.Unlock()

	defer func() {
		r.mu.Lock()
		r.running = false
		r.stopped = false
		r.cmd = nil
		r.cancel = nil
		r.mu.Unlock()
	}()

	if !r.setup.Found {
		return Result{Error: r.setup.Reason}, errors.New(r.setup.Reason)
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	cmd, err := command(runCtx, r.setup, only, false)
	if err != nil {
		r.logger.Printf("verify: cannot run: %v", err)
		return Result{Error: err.Error()}, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		r.logger.Printf("verify: no output pipe: %v", err)
		return Result{Error: err.Error()}, err
	}
	// The host's own errors - a script that cannot be loaded, a parse error -
	// go to stderr, which the script's own output never uses. They are kept
	// and shown after the run, and they are what the window shows when no step
	// was reported at all.
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	r.mu.Lock()
	r.cmd = cmd
	r.cancel = cancel
	r.mu.Unlock()

	r.logger.Printf("verify: start script=%s root=%s only=%q", r.setup.Script, r.setup.Root, only)
	if err := cmd.Start(); err != nil {
		r.logger.Printf("verify: start failed: %v", err)
		return Result{Error: err.Error()}, err
	}

	// Every line is read as it is printed. A line is never dropped for being
	// long: a tool's own output is what the window is showing.
	reader := bufio.NewReaderSize(stdout, 32*1024)
	marks := newParser()
	code := 0

	for {
		line, readErr := reader.ReadString('\n')
		text := strings.TrimRight(line, "\r\n")
		switch {
		case text == "":
		case strings.HasPrefix(text, markExit):
			if value, ok := exitValue(text); ok {
				code = value
			}
		default:
			if step, ok := marks.record(text); ok && onStep != nil {
				onStep(step)
			}
			if onLine != nil {
				onLine(text)
			}
		}
		if readErr != nil {
			if readErr != io.EOF {
				r.logger.Printf("verify: read: %v", readErr)
			}
			break
		}
	}

	waitErr := cmd.Wait()

	r.mu.Lock()
	stopped := r.stopped
	r.mu.Unlock()

	// The script's own exit is the answer; the process code is only a fallback
	// for a script that ended before it printed one.
	if cmd.ProcessState != nil {
		if observed := cmd.ProcessState.ExitCode(); observed > 0 && code == 0 {
			code = observed
		}
	}

	hostError := strings.TrimSpace(stderr.String())
	if hostError != "" && !stopped {
		for _, line := range strings.Split(hostError, "\n") {
			line = strings.TrimRight(line, "\r")
			if line == "" {
				continue
			}
			r.logger.Printf("verify: stderr: %s", line)
			if onLine != nil {
				onLine(line)
			}
		}
	}

	res := Result{ExitCode: code, Stopped: stopped}
	res.Steps = marks.results(stopped)
	res.Summary = summarise(res.Steps)
	if !stopped && len(res.Steps) == 0 {
		switch {
		case hostError != "":
			res.Error = "the script printed no step: " + snippet(hostError)
		case waitErr != nil:
			res.Error = "the script stopped before reporting a step: " + waitErr.Error()
		default:
			res.Error = "the script printed no step, so nothing was verified"
		}
	}

	r.logger.Printf("verify: done exit=%d passed=%d failed=%d skipped=%d stopped=%t",
		res.ExitCode, res.Summary.Passed, res.Summary.Failed, res.Summary.Skipped, res.Stopped)
	return res, nil
}

// Stop asks the running script to stop, and the tools it started with it: a
// `go test` left behind would keep writing into the build cache after the
// window said the run had stopped.
func (r *Runner) Stop() {
	r.mu.Lock()
	cmd := r.cmd
	cancel := r.cancel
	running := r.running
	if running {
		r.stopped = true
	}
	r.mu.Unlock()
	if !running {
		return
	}
	r.logger.Printf("verify: stop requested")
	// The tree is killed first, while the parent is still there to be walked.
	killTree(cmd)
	if cancel != nil {
		cancel()
	}
}

// parser reads the script's markers as the lines arrive. It reports nothing
// that a marker did not say: a step that printed nothing is left open, and
// results closes it as stopped or unfinished.
type parser struct {
	steps []StepResult
	index map[string]int
	open  string
}

func newParser() *parser {
	return &parser{index: map[string]int{}}
}

// record reads one line and returns the step whose status the line changed.
func (p *parser) record(line string) (StepResult, bool) {
	switch {
	case strings.HasPrefix(line, markStart):
		id := firstField(strings.TrimPrefix(line, markStart))
		if id == "" {
			return StepResult{}, false
		}
		p.open = id
		return p.set(id, StatusRunning, 0), true
	case strings.HasPrefix(line, markPass):
		return p.finish(firstField(strings.TrimPrefix(line, markPass)), StatusPassed, 0)
	case strings.HasPrefix(line, markFail):
		rest := strings.TrimPrefix(line, markFail)
		return p.finish(firstField(rest), StatusFailed, exitCodeOf(rest))
	case strings.HasPrefix(line, markSkip):
		return p.finish(firstField(strings.TrimPrefix(line, markSkip)), StatusSkipped, 0)
	}
	return StepResult{}, false
}

func (p *parser) set(id, status string, exit int) StepResult {
	if at, ok := p.index[id]; ok {
		p.steps[at].Status = status
		p.steps[at].Exit = exit
		return p.steps[at]
	}
	p.index[id] = len(p.steps)
	step := StepResult{ID: id, Status: status, Exit: exit}
	p.steps = append(p.steps, step)
	return step
}

func (p *parser) finish(id, status string, exit int) (StepResult, bool) {
	if id == "" {
		return StepResult{}, false
	}
	p.open = ""
	return p.set(id, status, exit), true
}

// finishOpen closes a step that started and never reported a result, so the
// window shows it as stopped or unfinished instead of leaving it running.
func (p *parser) finishOpen(stopped bool) {
	if p.open == "" {
		return
	}
	status := StatusUnfinished
	if stopped {
		status = StatusStopped
	}
	id := p.open
	p.open = ""
	p.set(id, status, 0)
}

// results closes whatever is still open and returns everything the script
// reported, in the order it reported it.
func (p *parser) results(stopped bool) []StepResult {
	p.finishOpen(stopped)
	steps := make([]StepResult, len(p.steps))
	copy(steps, p.steps)
	return steps
}

// summarise counts the outcomes. Steps that never reported are counted in
// Steps only, never as passed.
func summarise(steps []StepResult) Summary {
	summary := Summary{Steps: len(steps)}
	for _, step := range steps {
		switch step.Status {
		case StatusPassed:
			summary.Passed++
		case StatusFailed:
			summary.Failed++
		case StatusSkipped:
			summary.Skipped++
		}
	}
	return summary
}

// firstField is the id a marker carries: ids never contain a space.
func firstField(text string) string {
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}

// exitCodeOf reads the "(exit N)" a FAIL marker carries.
func exitCodeOf(text string) int {
	if !strings.HasSuffix(text, ")") {
		return 0
	}
	open := strings.LastIndex(text, "(exit ")
	if open < 0 {
		return 0
	}
	value := strings.TrimSpace(text[open+len("(exit ") : len(text)-1])
	code, err := strconv.Atoi(value)
	if err != nil || code < 0 {
		return 0
	}
	return code
}

// exitValue reads the "--- EXIT: N" marker the host prints after the script.
func exitValue(text string) (int, bool) {
	code, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(text, markExit)))
	if err != nil {
		return 0, false
	}
	return code, true
}
