// Package health answers /healthz as docs/CONTRACT-SKINS.md §6.1 defines it:
// the service, the database and the skin directory, in one small body and one
// honest status code.
//
// A check says what it found and nothing about a request: no DSN, no path, no
// token, no error text from the driver.
package health

import (
	"context"
	"net/http"
)

// Report is the body /healthz answers with.
type Report struct {
	// Status is "ok" or "unavailable".
	Status string `json:"status"`
	// Version is the running build.
	Version string `json:"version"`
	// DB is "ok" or "unavailable".
	DB string `json:"db"`
	// Storage is "ok" or "unavailable".
	Storage string `json:"storage"`
	// Error names the first failing check, and is absent when nothing failed.
	Error string `json:"error,omitempty"`
}

// Checker probes what the service depends on. A nil probe is not checked.
type Checker struct {
	Version      string
	PingDB       func(ctx context.Context) error
	CheckStorage func(ctx context.Context) error
}

// Check runs the probes and returns the body with its status code: 200 when
// everything answers, 503 when something does not.
func (c Checker) Check(ctx context.Context) (Report, int) {
	report := Report{Status: "ok", Version: c.Version, DB: "ok", Storage: "ok"}

	if c.PingDB != nil {
		if err := c.PingDB(ctx); err != nil {
			report.DB = "unavailable"
			report.Status = "unavailable"
			report.Error = "db_unavailable"
		}
	}
	if c.CheckStorage != nil {
		if err := c.CheckStorage(ctx); err != nil {
			report.Storage = "unavailable"
			if report.Status == "ok" {
				report.Status = "unavailable"
				report.Error = "storage_unavailable"
			}
		}
	}

	code := http.StatusOK
	if report.Status != "ok" {
		code = http.StatusServiceUnavailable
	}
	return report, code
}
