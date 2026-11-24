package health

import (
	"context"
	"errors"
	"net/http"
	"testing"
)

func TestCheckIsOkWhenEverythingAnswers(t *testing.T) {
	checker := Checker{Version: "1.0.0"}
	report, code := checker.Check(context.Background())
	if code != http.StatusOK || report.Status != "ok" {
		t.Fatalf("Check = %d %q, want 200 ok", code, report.Status)
	}
	if report.Version != "1.0.0" || report.DB != "ok" || report.Storage != "ok" || report.Error != "" {
		t.Fatalf("unexpected report: %+v", report)
	}
}

func TestCheckReportsTheDatabase(t *testing.T) {
	checker := Checker{
		PingDB: func(context.Context) error {
			return errors.New("the server is down")
		},
	}
	report, code := checker.Check(context.Background())
	if code != http.StatusServiceUnavailable {
		t.Fatalf("Check = %d, want 503", code)
	}
	if report.Status != "unavailable" || report.DB != "unavailable" || report.Error != "db_unavailable" {
		t.Fatalf("unexpected report: %+v", report)
	}
	if report.Storage != "ok" {
		t.Fatalf("the storage probe was not run: %+v", report)
	}
}

func TestCheckReportsTheStorage(t *testing.T) {
	checker := Checker{
		PingDB: func(context.Context) error { return nil },
		CheckStorage: func(context.Context) error {
			return errors.New("the directory is read-only")
		},
	}
	report, code := checker.Check(context.Background())
	if code != http.StatusServiceUnavailable {
		t.Fatalf("Check = %d, want 503", code)
	}
	if report.Storage != "unavailable" || report.Error != "storage_unavailable" || report.DB != "ok" {
		t.Fatalf("unexpected report: %+v", report)
	}
}

// TestCheckKeepsTheErrorTextOut proves the report carries the check's name and
// never the error text, which could contain a DSN or a path.
func TestCheckKeepsTheErrorTextOut(t *testing.T) {
	checker := Checker{
		PingDB: func(context.Context) error {
			return errors.New("nebula:secret@tcp(127.0.0.1:3306)/nebula_skins")
		},
	}
	report, _ := checker.Check(context.Background())
	if report.Error != "db_unavailable" {
		t.Fatalf("the report carries the driver's text: %+v", report)
	}
}
