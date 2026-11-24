package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nebula-client/installer/skins/internal/health"
	"github.com/nebula-client/installer/skins/internal/logx"
)

func newHandler(checker health.Checker) http.Handler {
	return New(checker, logx.Discard())
}

func TestHealthzIsOk(t *testing.T) {
	handler := newHandler(health.Checker{Version: "1.0.0"})
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/healthz", nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", recorder.Code)
	}
	if got := recorder.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
		t.Fatalf("Content-Type = %q", got)
	}
	if got := recorder.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
	if got := recorder.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q, want nosniff", got)
	}

	var report health.Report
	if err := json.Unmarshal(recorder.Body.Bytes(), &report); err != nil {
		t.Fatalf("the body is not JSON: %v (%s)", err, recorder.Body.String())
	}
	if report.Status != "ok" || report.Version != "1.0.0" || report.DB != "ok" || report.Storage != "ok" {
		t.Fatalf("unexpected report: %+v", report)
	}
}

func TestHealthzIsUnavailable(t *testing.T) {
	handler := newHandler(health.Checker{
		Version: "1.0.0",
		PingDB:  func(context.Context) error { return errors.New("down") },
	})
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/healthz", nil))

	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", recorder.Code)
	}
	var report health.Report
	if err := json.Unmarshal(recorder.Body.Bytes(), &report); err != nil {
		t.Fatalf("the body is not JSON: %v", err)
	}
	if report.Status != "unavailable" || report.Error != "db_unavailable" {
		t.Fatalf("unexpected report: %+v", report)
	}
}

func TestUnknownPathIsTheContractsError(t *testing.T) {
	handler := newHandler(health.Checker{})
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/v1/me", nil))

	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", recorder.Code)
	}
	var body errorBody
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("the body is not JSON: %v", err)
	}
	if body.Error != "not_found" || body.Message == "" {
		t.Fatalf("unexpected body: %+v", body)
	}
}

func TestTheWrongMethodIsRefused(t *testing.T) {
	handler := newHandler(health.Checker{})
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/healthz", nil))

	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", recorder.Code)
	}
	var body errorBody
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("the body is not JSON: %v", err)
	}
	if body.Error != "method_not_allowed" {
		t.Fatalf("unexpected body: %+v", body)
	}
}
