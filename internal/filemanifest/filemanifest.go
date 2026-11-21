// Package filemanifest writes the checksum manifest that ships inside a Nebula
// installation (nebula-files.json).
//
// It exists because the manifest has to describe the *whole* payload — the
// launcher, the client jar, the Forge profile — and no single repository builds
// all of that. The client's Gradle task can only describe its own jar, so the
// release pipeline runs this after the launcher's and the client's artefacts are
// assembled and before the archive is packed. Writing it earlier produces a
// manifest for an installation that never exists.
package filemanifest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/nebula-client/installer/internal/verify"
)

// Name is the manifest's file name, which the client and the launcher both know.
const Name = "nebula-files.json"

// Schema is the manifest version this tool writes and both readers understand.
const Schema = 1

// maxFiles is a hard cap, matching the readers' own limits.
const maxFiles = 65536

// Entry is one described file.
type Entry struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Manifest is the document written next to the files it describes.
type Manifest struct {
	Schema      int     `json:"schema"`
	Client      string  `json:"client"`
	Channel     string  `json:"channel"`
	GeneratedAt string  `json:"generatedAt"`
	Files       []Entry `json:"files"`
}

// Options configures a write.
type Options struct {
	// SourceDir is the payload root whose contents are described.
	SourceDir string
	// Output is the file to write. Defaults to <SourceDir>/nebula-files.json.
	Output string
	// Client is the client version recorded in the document.
	Client string
	// Channel is the release channel recorded in the document.
	Channel string
	// Excludes are shell-style patterns matched against the slash separated
	// path and against the base name.
	Excludes []string
	// Require lists paths that must exist, so a release cannot be signed with a
	// payload that is missing its launcher or its client jar.
	Require []string
	// Now is the clock, injected for tests.
	Now func() time.Time
	// MaxFiles overrides the cap, for tests.
	MaxFiles int
}

// Write walks the payload, hashes every file and writes the manifest.
func Write(ctx context.Context, opt Options) (*Manifest, error) {
	if strings.TrimSpace(opt.SourceDir) == "" {
		return nil, errors.New("filemanifest: no payload folder")
	}
	root, err := filepath.Abs(opt.SourceDir)
	if err != nil {
		return nil, err
	}
	st, err := os.Stat(root)
	if err != nil {
		return nil, fmt.Errorf("filemanifest: %w", err)
	}
	if !st.IsDir() {
		return nil, fmt.Errorf("filemanifest: %s is not a folder", root)
	}
	output := strings.TrimSpace(opt.Output)
	if output == "" {
		output = filepath.Join(root, Name)
	}
	output, err = filepath.Abs(output)
	if err != nil {
		return nil, err
	}
	if opt.Client == "" {
		return nil, errors.New("filemanifest: no client version; pass -client")
	}
	if opt.Channel == "" {
		opt.Channel = "stable"
	}
	if opt.MaxFiles <= 0 {
		opt.MaxFiles = maxFiles
	}
	if opt.Now == nil {
		opt.Now = time.Now
	}

	files, err := collect(ctx, root, output, opt.Excludes, opt.MaxFiles)
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("filemanifest: %s has no files to describe", root)
	}
	if err := requirePaths(files, opt.Require); err != nil {
		return nil, err
	}

	document := &Manifest{
		Schema:      Schema,
		Client:      opt.Client,
		Channel:     opt.Channel,
		GeneratedAt: opt.Now().UTC().Truncate(time.Second).Format(time.RFC3339),
		Files:       files,
	}
	encoded, err := json.MarshalIndent(document, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(output), 0o755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(output, append(encoded, '\n'), 0o644); err != nil {
		return nil, err
	}
	return document, nil
}

// collect walks the payload in the order filepath.WalkDir gives (lexical), which
// makes the document reproducible for a given tree.
func collect(ctx context.Context, root, output string, excludes []string, maxFiles int) ([]Entry, error) {
	var files []Entry
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if p == root {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if excluded(rel, d.Name(), excludes) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		// The manifest cannot describe itself: its digest would change as it is
		// written. A stale copy inside the payload is replaced, not listed.
		if absolute, absErr := filepath.Abs(p); absErr == nil && absolute == output {
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return fmt.Errorf("filemanifest: %s is a symbolic link, which a payload must not contain", rel)
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("filemanifest: %s is not a regular file", rel)
		}
		info, infoErr := d.Info()
		if infoErr != nil {
			return infoErr
		}
		sum, hashErr := verify.SHA256File(p)
		if hashErr != nil {
			return fmt.Errorf("filemanifest: cannot hash %s: %w", rel, hashErr)
		}
		files = append(files, Entry{Path: rel, Size: info.Size(), SHA256: sum})
		if len(files) > maxFiles {
			return fmt.Errorf("filemanifest: %s holds more than %d files", root, maxFiles)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files, nil
}

// requirePaths fails when a path the caller insists on is not in the payload.
func requirePaths(files []Entry, required []string) error {
	have := make(map[string]bool, len(files))
	for _, entry := range files {
		have[strings.ToLower(entry.Path)] = true
	}
	var missing []string
	for _, want := range required {
		clean := strings.Trim(strings.ReplaceAll(strings.TrimSpace(want), "\\", "/"), "/")
		if clean == "" {
			continue
		}
		if !have[strings.ToLower(clean)] {
			missing = append(missing, clean)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return fmt.Errorf("filemanifest: the payload is missing %s — assemble every artefact before writing the manifest",
			strings.Join(missing, ", "))
	}
	return nil
}

func excluded(rel, base string, patterns []string) bool {
	for _, pattern := range patterns {
		if pattern == "" {
			continue
		}
		if ok, err := path.Match(pattern, rel); err == nil && ok {
			return true
		}
		if ok, err := path.Match(pattern, base); err == nil && ok {
			return true
		}
	}
	return base == ".git" || strings.HasPrefix(rel, ".git/")
}
