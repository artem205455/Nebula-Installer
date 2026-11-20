// Package logx is a tiny file logger. The installer runs in a GUI subsystem
// binary on Windows, so stderr is usually detached; a rotated log file is the
// only way a user can hand us something to debug.
package logx

import (
	"io"
	"log"
	"os"
	"path/filepath"
	"sync"
)

// maxSize is the size at which the log file is rotated once.
const maxSize = 2 << 20

// Logger is a concurrency safe append-only logger.
type Logger struct {
	mu   sync.Mutex
	path string
	file *os.File
	out  *log.Logger
}

// New opens (or creates) the log file at path, rotating it if it grew past
// maxSize.
func New(path string) (*Logger, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	if st, err := os.Stat(path); err == nil && st.Size() > maxSize {
		_ = os.Remove(path + ".1")
		_ = os.Rename(path, path+".1")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, err
	}
	return &Logger{
		path: path,
		file: f,
		out:  log.New(io.MultiWriter(f, os.Stderr), "", log.LstdFlags|log.Lmicroseconds|log.Lmsgprefix),
	}, nil
}

// Discard returns a logger that writes nowhere. It keeps call sites clean when
// the log file could not be opened.
func Discard() *Logger {
	return &Logger{out: log.New(io.Discard, "", 0)}
}

// Printf writes a formatted line.
func (l *Logger) Printf(format string, args ...any) {
	if l == nil || l.out == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.out.Printf(format, args...)
}

// Path is the log file location, empty for a discarding logger.
func (l *Logger) Path() string {
	if l == nil {
		return ""
	}
	return l.path
}

// Close flushes and closes the underlying file.
func (l *Logger) Close() error {
	if l == nil || l.file == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	err := l.file.Close()
	l.file = nil
	return err
}
