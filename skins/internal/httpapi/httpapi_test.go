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

// newBare is a handler with no database behind it, for the routes that need
// none.
func newBare(checker health.Checker) http.Handler {
	return New(Config{Checks: checker, Logger: logx.Discard()})
}

func TestHealthzIsOk(t *testing.T) {
	handler := newBare(health.Checker{Version: "1.0.0"})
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
	handler := newBare(health.Checker{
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
	if recorder.Body.String() == "" {
		t.Fatal("the 503 carries no body")
	}
}

func TestUnknownPathIsTheContractsError(t *testing.T) {
	handler := newBare(health.Checker{})
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/v1/no-such-thing", nil))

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
	if got := recorder.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
}

// TestTheWrongMethodIsRefused is §6.6: the answer is this service's JSON 405
// with the methods the route serves, not the mux's plain text.
func TestTheWrongMethodIsRefused(t *testing.T) {
	handler := newBare(health.Checker{})
	cases := []struct {
		method string
		path   string
		allow  string
	}{
		{http.MethodPost, "/healthz", "GET"},
		{http.MethodGet, "/v1/link/start", "POST"},
		{http.MethodGet, "/v1/logout", "POST"},
		{http.MethodGet, "/v1/me/skin", "POST, DELETE"},
		{http.MethodPost, "/v1/users/7c9e6679-7425-40de-944b-e07fc1f90ae7", "GET"},
	}
	for _, testCase := range cases {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(testCase.method, testCase.path, nil))
		if recorder.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s %s = %d, want 405", testCase.method, testCase.path, recorder.Code)
		}
		if got := recorder.Header().Get("Allow"); got != testCase.allow {
			t.Fatalf("%s %s: Allow = %q, want %q", testCase.method, testCase.path, got, testCase.allow)
		}
		var body errorBody
		if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
			t.Fatalf("the body is not JSON: %v", err)
		}
		if body.Error != "method_not_allowed" {
			t.Fatalf("%s %s: unexpected body: %+v", testCase.method, testCase.path, body)
		}
	}
}

// TestProbeReadsARunningService is what -healthcheck uses.
func TestProbeReadsARunningService(t *testing.T) {
	server := httptest.NewServer(newBare(health.Checker{Version: "test"}))
	defer server.Close()

	code, err := Probe(context.Background(), server.Client(), server.URL+"/healthz")
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if code != http.StatusOK {
		t.Fatalf("Probe = %d, want 200", code)
	}
}


// TestTheLicenceRoutesAreGone is the free product: the licence is removed, so
// a client that still asks for one is answered like any unknown path, and
// nothing of it can stand between a player and a launch.
func TestTheLicenceRoutesAreGone(t *testing.T) {
	handler := newBare(health.Checker{})
	for _, path := range []string{
		"/v1/licence",
		"/v1/licence/activate",
		"/v1/licence/revoke",
		"/v1/licence/ticket",
		"/v1/licence/key",
	} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, path, nil))
		if recorder.Code != http.StatusNotFound {
			t.Fatalf("POST %s = %d, want 404", path, recorder.Code)
		}
		var body errorBody
		if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s: the body is not JSON: %v", path, err)
		}
		if body.Error != "not_found" {
			t.Fatalf("%s: unexpected body: %+v", path, body)
		}
	}
}
