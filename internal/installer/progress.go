package installer

// stageRange is a stage and its relative weight in the overall progress bar.
type stageRange struct {
	stage  Stage
	weight float64
}

type span struct {
	start float64
	end   float64
}

// tracker maps per stage fractions onto one overall percentage, so the bar only
// ever moves forward even though downloading and extracting report separately.
type tracker struct {
	emit  func(Progress)
	spans map[Stage]span
}

func newTracker(stages []stageRange, base, width float64, emit func(Progress)) *tracker {
	t := &tracker{emit: emit, spans: make(map[Stage]span, len(stages))}
	total := 0.0
	for _, s := range stages {
		if s.weight > 0 {
			total += s.weight
		}
	}
	if total == 0 {
		return t
	}
	acc := base
	for _, s := range stages {
		share := s.weight / total * width
		t.spans[s.stage] = span{start: acc, end: acc + share}
		acc += share
	}
	return t
}

// stage announces the beginning of a stage.
func (t *tracker) stage(s Stage) {
	t.sub(s, 0, "", 0, 0, 0, 0)
}

// sub reports a fraction (0..1) of a stage.
func (t *tracker) sub(s Stage, frac float64, detail string, done, total int64, speed float64, eta int) {
	sp, ok := t.spans[s]
	if !ok || t.emit == nil {
		return
	}
	switch {
	case frac < 0:
		frac = 0
	case frac > 1:
		frac = 1
	}
	pct := sp.start
	if sp.end > sp.start {
		pct = sp.start + frac*(sp.end-sp.start)
	}
	t.emit(Progress{
		Stage:      s,
		Percent:    pct,
		Message:    stageLabel(s),
		Detail:     detail,
		BytesDone:  done,
		BytesTotal: total,
		SpeedBps:   speed,
		ETA:        eta,
	})
}

// stageLabel is the English fallback text; the UI localises by Stage instead.
func stageLabel(s Stage) string {
	switch s {
	case StagePrepare:
		return "Preparing"
	case StageManifest:
		return "Reading release manifest"
	case StageDownload:
		return "Downloading Nebula Launcher"
	case StageVerify:
		return "Verifying SHA-256 checksum"
	case StageDecrypt:
		return "Decrypting package"
	case StageExtract:
		return "Installing files"
	case StageCommit:
		return "Finishing installation"
	case StageShortcut:
		return "Creating desktop shortcut"
	case StageCleanup:
		return "Cleaning up"
	case StageDone:
		return "Installation complete"
	default:
		return "Working"
	}
}
