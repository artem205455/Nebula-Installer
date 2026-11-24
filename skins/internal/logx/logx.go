// Package logx is Nebula Skins' structured log: slog on stdout, with a handler
// that removes anything that could be a credential.
//
// The service logs requests, stage changes and failures. It never logs a
// header, a body or a query string of an authenticated request, and the
// attribute names that could carry a token are replaced before a record is
// written: a log that leaks one refresh token is a log that has to be rotated.
package logx

import (
	"context"
	"io"
	"log/slog"
	"os"
	"strings"
)

// redactedKeys are the attribute names whose value is never written.
var redactedKeys = []string{
	"authorization",
	"cookie",
	"set-cookie",
	"token",
	"access",
	"refresh",
	"secret",
	"password",
	"dsn",
	"code",
	"state",
}

// New builds the service's logger. Debug lowers the level to Debug.
func New(debug bool) *slog.Logger {
	return NewWith(os.Stdout, debug)
}

// NewWith builds a logger that writes to w, for a test.
func NewWith(w io.Writer, debug bool) *slog.Logger {
	level := slog.LevelInfo
	if debug {
		level = slog.LevelDebug
	}
	base := slog.NewTextHandler(w, &slog.HandlerOptions{
		Level: level,
		ReplaceAttr: func(_ []string, attr slog.Attr) slog.Attr {
			if isRedacted(attr.Key) {
				return slog.String(attr.Key, "redacted")
			}
			return attr
		},
	})
	return slog.New(&handler{next: base})
}

// Discard is a logger that writes nothing, for a test.
func Discard() *slog.Logger {
	return slog.New(slog.NewTextHandler(discardWriter{}, &slog.HandlerOptions{Level: slog.LevelError + 1}))
}

// isRedacted reports whether an attribute name could carry a credential.
func isRedacted(key string) bool {
	lowered := strings.ToLower(strings.TrimSpace(key))
	for _, candidate := range redactedKeys {
		if strings.Contains(lowered, candidate) {
			return true
		}
	}
	return false
}

// handler drops the attributes a caller should not have passed at all, so a
// record never carries a header map or a body with a token inside it.
type handler struct {
	next slog.Handler
}

func (h *handler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.next.Enabled(ctx, level)
}

func (h *handler) Handle(ctx context.Context, record slog.Record) error {
	cleaned := slog.NewRecord(record.Time, record.Level, record.Message, record.PC)
	record.Attrs(func(attr slog.Attr) bool {
		if attr.Key == "headers" || attr.Key == "body" || attr.Key == "query" {
			return true
		}
		cleaned.AddAttrs(attr)
		return true
	})
	return h.next.Handle(ctx, cleaned)
}

func (h *handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	kept := make([]slog.Attr, 0, len(attrs))
	for _, attr := range attrs {
		if attr.Key == "headers" || attr.Key == "body" || attr.Key == "query" {
			continue
		}
		kept = append(kept, attr)
	}
	return &handler{next: h.next.WithAttrs(kept)}
}

func (h *handler) WithGroup(name string) slog.Handler {
	return &handler{next: h.next.WithGroup(name)}
}

type discardWriter struct{}

func (discardWriter) Write(p []byte) (int, error) { return len(p), nil }
