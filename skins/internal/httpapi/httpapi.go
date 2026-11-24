// Package httpapi is Nebula Skins' HTTP surface.
//
// At this stage it carries exactly one route, GET /healthz, as
// docs/CONTRACT-SKINS.md §6.1 defines it. Everything else answers the
// contract's JSON error shape, so a client never has to parse HTML from this
// service, and the request log carries the method, the route and the duration
// only: no header, no body, no query string.
package httpapi

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"github.com/nebula-client/installer/skins/internal/health"
)

// errorBody is the error shape of the contract.
type errorBody struct {
	Error   string `json:"error"`
	Message string `json:"message"`
}

// New builds the service's handler.
func New(checks health.Checker, logger *slog.Logger) http.Handler {
	if logger == nil {
		logger = slog.Default()
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		report, code := checks.Check(r.Context())
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, code, report)
	})
	// Every other path and method is the contract's error, not Go's plain
	// "404 page not found".
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.URL.Path != "/healthz" && r.URL.Path != "" {
			writeError(w, http.StatusNotFound, "not_found", "no such endpoint")
			return
		}
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "use GET /healthz")
	})
	return withRecovery(withRequestLog(mux, logger), logger)
}

// writeJSON writes one body with its status code.
func writeJSON(w http.ResponseWriter, code int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}

// writeError writes the contract's error shape.
func writeError(w http.ResponseWriter, code int, name, message string) {
	writeJSON(w, code, errorBody{Error: name, Message: message})
}

// statusWriter remembers the status code for the request log.
type statusWriter struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (s *statusWriter) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusWriter) Write(p []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	n, err := s.ResponseWriter.Write(p)
	s.bytes += n
	return n, err
}

// withRequestLog records one line per request, without anything a request
// carries: the method, the route, the status and how long it took.
func withRequestLog(next http.Handler, logger *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		writer := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(writer, r)
		status := writer.status
		if status == 0 {
			status = http.StatusOK
		}
		logger.Info("request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", status,
			"bytes", writer.bytes,
			"duration", time.Since(started).Round(time.Millisecond).String(),
		)
	})
}

// withRecovery turns a panic into a 500 with the contract's shape, and one log
// line that carries the panic value and not the request.
func withRecovery(next http.Handler, logger *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if recovered := recover(); recovered != nil {
				logger.Error("panic while handling a request",
					"method", r.Method, "path", r.URL.Path, "panic", recovered)
				writeError(w, http.StatusInternalServerError, "internal", "the request could not be handled")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// Probe asks a running service whether it is healthy, for -healthcheck.
func Probe(ctx context.Context, client *http.Client, url string) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	return resp.StatusCode, nil
}
