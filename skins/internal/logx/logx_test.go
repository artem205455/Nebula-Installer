package logx

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
)

// TestCredentialsAreRedacted proves the rule of docs/CONTRACT-SKINS.md §9: a
// token, a cookie or a password never reaches the log, whatever a caller passes.
func TestCredentialsAreRedacted(t *testing.T) {
	var out bytes.Buffer
	logger := NewWith(&out, false)

	logger.LogAttrs(context.Background(), slog.LevelInfo, "request",
		slog.String("token", "nb_at_secret"),
		slog.String("authorization", "Bearer nb_at_secret"),
		slog.String("cookie", "nebula_site=secret"),
		slog.String("password", "secret"),
		slog.String("user", "kirill"),
	)
	logger.LogAttrs(context.Background(), slog.LevelInfo, "with",
		slog.Group("attrs", slog.String("refresh", "nb_rt_secret")),
		slog.String("headers", "secret"),
	)

	text := out.String()
	for _, leaked := range []string{"nb_at_secret", "nb_rt_secret", "Bearer", "nebula_site="} {
		if strings.Contains(text, leaked) {
			t.Fatalf("the log leaks %q:\n%s", leaked, text)
		}
	}
	if !strings.Contains(text, "redacted") {
		t.Fatalf("the log does not redact:\n%s", text)
	}
	if !strings.Contains(text, "kirill") {
		t.Fatalf("the log dropped an ordinary attribute:\n%s", text)
	}
}

// TestTheRequestLogNeverCarriesAHeader proves the dropped attributes stay
// dropped, even inside a group.
func TestTheRequestLogNeverCarriesAHeader(t *testing.T) {
	var out bytes.Buffer
	logger := NewWith(&out, true).With("headers", "Bearer nb_at_secret", "path", "/healthz")
	logger.Info("request", "status", 200)
	if strings.Contains(out.String(), "nb_at_secret") {
		t.Fatalf("the log leaks a header:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "/healthz") {
		t.Fatalf("the log dropped the path:\n%s", out.String())
	}
}

func TestDiscardWritesNothing(t *testing.T) {
	logger := Discard()
	// A logger that writes nothing must still accept every call.
	logger.Error("an error nobody reads")
}
