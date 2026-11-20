// Package pack builds the release archive and its digest.
//
// The archive must be reproducible: same input directory, same bytes out. That
// is why entries are written in lexical order, timestamps are pinned to one
// value and no OS specific metadata is stored. PB-1 of every release can then be
// verified by a third party who unpacks the zip and rebuilds it.
package pack

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// Options configures a pack run.
type Options struct {
	// SourceDir is the directory whose contents become the archive root.
	SourceDir string
	// Output is the zip file to write. It must not be inside SourceDir.
	Output string
	// Prefix puts every entry under this folder inside the archive.
	Prefix string
	// ModTime is stamped on every entry so the output is reproducible.
	ModTime time.Time
	// Excludes are shell style patterns matched against the slash separated
	// path relative to SourceDir and against the base name.
	Excludes []string
}

// Result describes the produced archive.
type Result struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
	Files  int    `json:"files"`
}

type entry struct {
	rel   string
	mode  fs.FileMode
	isDir bool
}

// Zip writes a deterministic zip archive and returns its size and SHA-256.
func Zip(ctx context.Context, opt Options) (*Result, error) {
	if strings.TrimSpace(opt.SourceDir) == "" {
		return nil, errors.New("pack: source directory is required")
	}
	if strings.TrimSpace(opt.Output) == "" {
		return nil, errors.New("pack: output path is required")
	}
	src, err := filepath.Abs(opt.SourceDir)
	if err != nil {
		return nil, err
	}
	st, err := os.Stat(src)
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		return nil, fmt.Errorf("pack: %s is not a directory", src)
	}
	out, err := filepath.Abs(opt.Output)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(out); err == nil {
		return nil, fmt.Errorf("pack: %s already exists", out)
	}
	mtime := opt.ModTime.UTC()
	if mtime.IsZero() {
		mtime = time.Date(2020, time.January, 1, 0, 0, 0, 0, time.UTC)
	}

	entries, err := collect(ctx, src, opt.Excludes)
	if err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("pack: %s has no files to pack", src)
	}

	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(out, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, err
	}

	hasher := sha256.New()
	counter := &countingWriter{w: io.MultiWriter(file, hasher)}
	zw := zip.NewWriter(counter)
	files := 0
	buf := make([]byte, 256<<10)

	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			_ = zw.Close()
			_ = file.Close()
			_ = os.Remove(out)
			return nil, err
		}
		name := e.rel
		if p := strings.Trim(strings.TrimSpace(opt.Prefix), "/"); p != "" {
			name = path.Join(p, name)
		}
		if e.isDir {
			hdr := &zip.FileHeader{Name: name + "/", Modified: mtime, Method: zip.Store}
			hdr.SetMode(fs.ModeDir | 0o755)
			if _, err := zw.CreateHeader(hdr); err != nil {
				_ = zw.Close()
				_ = file.Close()
				_ = os.Remove(out)
				return nil, err
			}
			continue
		}
		hdr := &zip.FileHeader{Name: name, Modified: mtime, Method: zip.Deflate}
		hdr.SetMode(e.mode.Perm())
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			_ = zw.Close()
			_ = file.Close()
			_ = os.Remove(out)
			return nil, err
		}
		in, err := os.Open(filepath.Join(src, filepath.FromSlash(e.rel)))
		if err != nil {
			_ = zw.Close()
			_ = file.Close()
			_ = os.Remove(out)
			return nil, err
		}
		_, copyErr := io.CopyBuffer(w, in, buf)
		closeErr := in.Close()
		if copyErr != nil {
			_ = zw.Close()
			_ = file.Close()
			_ = os.Remove(out)
			return nil, copyErr
		}
		if closeErr != nil {
			_ = zw.Close()
			_ = file.Close()
			_ = os.Remove(out)
			return nil, closeErr
		}
		files++
	}

	if err := zw.Close(); err != nil {
		_ = file.Close()
		_ = os.Remove(out)
		return nil, err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		_ = os.Remove(out)
		return nil, err
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(out)
		return nil, err
	}

	return &Result{
		Path:   out,
		Size:   counter.n,
		SHA256: hex.EncodeToString(hasher.Sum(nil)),
		Files:  files,
	}, nil
}

// collect walks the source tree in lexical order, which filepath.WalkDir
// guarantees, and drops excluded paths.
func collect(ctx context.Context, root string, excludes []string) ([]entry, error) {
	var out []entry
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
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
		switch {
		case d.IsDir():
			out = append(out, entry{rel: rel, mode: fs.ModeDir | 0o755, isDir: true})
		case d.Type()&fs.ModeSymlink != 0:
			return fmt.Errorf("pack: %s is a symbolic link, which releases must not contain", rel)
		case !d.Type().IsRegular():
			return fmt.Errorf("pack: %s is not a regular file", rel)
		default:
			info, ierr := d.Info()
			if ierr != nil {
				return ierr
			}
			out = append(out, entry{rel: rel, mode: info.Mode()})
		}
		return nil
	})
	return out, err
}

func excluded(rel, base string, patterns []string) bool {
	for _, p := range patterns {
		if p == "" {
			continue
		}
		if ok, err := path.Match(p, rel); err == nil && ok {
			return true
		}
		if ok, err := path.Match(p, base); err == nil && ok {
			return true
		}
	}
	// Never ship VCS metadata, even if nobody excluded it explicitly.
	return base == ".git" || strings.HasPrefix(rel, ".git/")
}

type countingWriter struct {
	w io.Writer
	n int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}
