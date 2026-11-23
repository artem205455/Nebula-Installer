package installer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/nebula-client/installer/internal/config"
	"github.com/nebula-client/installer/internal/paths"
)

// Health is what an existing installation looks like when it is inspected
// instead of replaced. Every problem it lists is one the repair path can fix by
// reinstalling the release over the same folder.
type Health struct {
	Path string `json:"path"`
	// Exists is false when the folder itself is missing.
	Exists bool `json:"exists"`
	// Installed is the installation record, nil when there is none.
	Installed *Marker `json:"installed"`
	// Entrypoint is the absolute path of the launcher inside the folder.
	Entrypoint string `json:"entrypoint"`
	// EntrypointPresent says the launcher is there and can be started.
	EntrypointPresent bool `json:"entrypointPresent"`
	// Writable says a probe file could be written into the folder.
	Writable bool `json:"writable"`
	// FilesOnDisk and FilesRecorded compare what is there with what the record
	// says was installed; a shortfall is the fingerprint of a partial install.
	FilesOnDisk   int   `json:"filesOnDisk"`
	FilesRecorded int   `json:"filesRecorded"`
	BytesOnDisk   int64 `json:"bytesOnDisk"`
	// ChannelMatches is false when the folder belongs to another channel.
	ChannelMatches bool `json:"channelMatches"`
	// FreeBytes and TotalBytes describe the volume the folder lives on.
	FreeBytes  uint64 `json:"freeBytes"`
	TotalBytes uint64 `json:"totalBytes"`
	// Problems are human readable, already formatted for the UI detail line.
	Problems []string `json:"problems"`
}

// Healthy reports whether the installation is complete enough to run.
func (h Health) Healthy() bool {
	return h.Exists && len(h.Problems) == 0
}

// Inspect examines an install folder without changing anything except the
// write probe, which EnsureDir removes again. It never fails because of what it
// finds: a missing folder, a corrupt record or a half-deleted installation all
// come back as a report with problems, because that is exactly the state the
// repair path exists for.
func Inspect(dir string) (*Health, error) {
	resolved, err := paths.NormalizeUserPath(dir)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrTarget, err)
	}
	h := &Health{Path: resolved, ChannelMatches: true}

	st, statErr := os.Stat(resolved)
	if statErr != nil {
		if errors.Is(statErr, os.ErrNotExist) {
			h.Problems = append(h.Problems, "the folder does not exist")
			return h, nil
		}
		return nil, fmt.Errorf("%w: %v", ErrTarget, statErr)
	}
	if !st.IsDir() {
		return nil, fmt.Errorf("%w: %s is a file, not a folder", ErrTarget, resolved)
	}
	h.Exists = true

	marker, markerErr := ReadMarker(resolved)
	if markerErr != nil {
		h.Problems = append(h.Problems, markerErr.Error())
	}
	h.Installed = marker
	switch {
	case marker != nil:
		h.FilesRecorded = marker.Files
		if !strings.EqualFold(marker.Channel, config.Channel) && marker.Channel != "" {
			h.ChannelMatches = false
			h.Problems = append(h.Problems, fmt.Sprintf(
				"the installation follows the %q channel while this installer tracks %q",
				marker.Channel, config.Channel))
		}
	case markerErr == nil:
		h.Problems = append(h.Problems, "there is no Nebula installation in this folder")
	}

	entry := config.DefaultEntrypoint
	if marker != nil && strings.TrimSpace(marker.Entrypoint) != "" {
		entry = marker.Entrypoint
	}
	h.Entrypoint = filepath.Join(resolved, entry)
	if _, err := os.Stat(h.Entrypoint); err != nil {
		h.Problems = append(h.Problems, fmt.Sprintf("%s is missing", entry))
	} else {
		h.EntrypointPresent = true
	}

	files, bytes, countErr := countInstallFiles(resolved)
	if countErr != nil {
		h.Problems = append(h.Problems, countErr.Error())
	}
	h.FilesOnDisk = files
	h.BytesOnDisk = bytes
	if marker != nil && marker.Files > 0 && files < marker.Files {
		h.Problems = append(h.Problems, fmt.Sprintf(
			"%d of the %d recorded files are missing", marker.Files-files, marker.Files))
	}

	if err := paths.EnsureDir(resolved); err != nil {
		h.Problems = append(h.Problems, "the folder is not writable: "+err.Error())
	} else {
		h.Writable = true
	}

	if free, total, err := paths.FreeSpace(resolved); err == nil {
		h.FreeBytes = free
		h.TotalBytes = total
	}
	return h, nil
}

// Repair reinstalls the published release over an existing installation. It is
// the same run as an install, with one precondition: the folder must already
// hold something that belongs to Nebula, so "repair" can never quietly become
// "install into somebody else's folder".
func Repair(ctx context.Context, opt Options) (*Result, error) {
	opt.applyDefaults()
	target := strings.TrimSpace(opt.TargetDir)
	if target == "" {
		target = paths.DefaultInstallDir()
	}
	health, err := Inspect(target)
	if err != nil {
		return nil, err
	}
	if !health.Exists || (health.Installed == nil && !health.EntrypointPresent) {
		return nil, fmt.Errorf("%w: there is nothing to repair in %s", ErrTarget, health.Path)
	}
	opt.TargetDir = health.Path
	opt.Repair = true
	return Run(ctx, opt)
}

// countInstallFiles counts the files the installation owns, skipping the two
// folders the installer manages itself, so the number can be compared with the
// record written at install time.
func countInstallFiles(root string) (files int, bytes int64, err error) {
	err = filepath.WalkDir(root, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if p == root {
				return nil
			}
			name := d.Name()
			if strings.EqualFold(name, config.MarkerDir) || strings.EqualFold(name, config.StagingDir) {
				return filepath.SkipDir
			}
			return nil
		}
		info, infoErr := d.Info()
		if infoErr != nil {
			return infoErr
		}
		files++
		bytes += info.Size()
		return nil
	})
	return files, bytes, err
}
