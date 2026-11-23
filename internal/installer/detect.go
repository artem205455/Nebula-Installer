package installer

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/nebula-client/installer/internal/config"
	"github.com/nebula-client/installer/internal/paths"
)

// Candidate is one folder that may already hold a Nebula installation, with
// what was found in it. It is what the welcome screen shows instead of blindly
// offering the default folder: a player who installed to a second drive should
// be offered that folder, not be told to install again.
type Candidate struct {
	// Path is the cleaned, absolute folder.
	Path string `json:"path"`
	// Source says why the folder was considered, in words the UI can show:
	// "recorded" (a previous run installed there), "default", "program files".
	Source string `json:"source"`
	// Installed is the installation record found there, nil when there is none.
	Installed *Marker `json:"installed"`
	// EntrypointPresent says the launcher executable is actually there, which
	// is what "usable" means.
	EntrypointPresent bool `json:"entrypointPresent"`
}

// Usable reports whether the candidate holds a launcher that can be started.
func (c Candidate) Usable() bool {
	return c.EntrypointPresent
}

// DetectExisting lists the folders Nebula may already be installed in, most
// useful first: a working launcher, then only a record, then merely considered
// folders. The list is never empty — the default folder is always a candidate —
// and it costs a handful of stat calls, so the UI can call it on startup.
func DetectExisting() []Candidate {
	seen := make(map[string]bool, 4)
	out := make([]Candidate, 0, 4)

	add := func(dir, source string) {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			return
		}
		clean := filepath.Clean(dir)
		key := strings.ToLower(clean)
		if seen[key] {
			return
		}
		seen[key] = true

		c := Candidate{Path: clean, Source: source}
		// A corrupt record is reported as "no record": detection must never
		// fail because of one broken folder, and Inspect is what calls it out.
		if marker, err := ReadMarker(clean); err == nil {
			c.Installed = marker
		}
		if _, err := InstalledEntrypoint(clean); err == nil {
			c.EntrypointPresent = true
		}
		out = append(out, c)
	}

	add(paths.LastInstallDir(), "recorded")
	add(paths.DefaultInstallDir(), "default")
	if dir := strings.TrimSpace(os.Getenv("ProgramFiles")); dir != "" {
		add(filepath.Join(dir, config.ProductName), "program files")
	}
	if dir := strings.TrimSpace(os.Getenv("ProgramFiles(x86)")); dir != "" {
		add(filepath.Join(dir, config.ProductName), "program files")
	}

	// Stable, so two folders of the same rank keep the order they were added in
	// and the recorded folder stays ahead of the default one.
	sort.SliceStable(out, func(i, j int) bool {
		return candidateRank(out[i]) < candidateRank(out[j])
	})
	return out
}

// candidateRank orders the candidates: launchable first, then those with only a
// record, then the folders that were merely considered.
func candidateRank(c Candidate) int {
	switch {
	case c.EntrypointPresent:
		return 0
	case c.Installed != nil:
		return 1
	default:
		return 2
	}
}
