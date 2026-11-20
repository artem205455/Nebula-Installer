// Package archive extracts release packages without ever writing outside the
// destination directory.
//
// The threat model is a malicious or corrupted package: "../" traversal,
// absolute paths, Windows drive letters, NTFS alternate data streams, reserved
// device names, symlinks and decompression bombs all have to be rejected before
// anything touches the disk.
package archive

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/nebula-client/installer/internal/paths"
)

// Sentinel errors for callers that classify failures.
var (
	ErrUnsafePath = errors.New("archive contains an unsafe path")
	ErrLimit      = errors.New("archive exceeds the configured limits")
	ErrSymlink    = errors.New("archive contains a symbolic link")
	ErrFormat     = errors.New("unsupported or corrupt archive")
)

// Limits bounds what an archive may expand to.
type Limits struct {
	MaxFiles     int
	MaxFileSize  int64
	MaxTotalSize int64
	MaxPathLen   int
}

// DefaultLimits are generous for a Minecraft client and still stop a bomb.
func DefaultLimits() Limits {
	return Limits{
		MaxFiles:     200_000,
		MaxFileSize:  2 << 30, // 2 GiB per file
		MaxTotalSize: 8 << 30, // 8 GiB in total
		MaxPathLen:   240,     // stay clear of MAX_PATH without long path support
	}
}

// Progress reports extraction progress.
type Progress struct {
	Entries int
	Done    int
	Bytes   int64
	Current string
}

// Summary describes what was extracted.
type Summary struct {
	Files   int
	Dirs    int
	Bytes   int64
	Skipped int
}

// SecureJoin resolves a zip entry name inside root and refuses anything that
// could escape it or hit a Windows device. It is exported because it is the
// single most security critical function in the installer and is worth testing
// on its own.
func SecureJoin(root, name string, maxLen int) (string, error) {
	if name == "" {
		return "", errors.New("empty entry name")
	}
	if strings.ContainsRune(name, 0) {
		return "", errors.New("entry name contains a NUL byte")
	}
	// Normalise separators first: zip files written on Windows contain "\".
	clean := strings.ReplaceAll(name, "\\", "/")
	if strings.HasPrefix(clean, "/") {
		return "", errors.New("entry name is absolute")
	}
	if strings.HasPrefix(clean, "//") {
		return "", errors.New("entry name is a UNC path")
	}
	segments := strings.Split(clean, "/")
	out := make([]string, 0, len(segments))
	for _, seg := range segments {
		switch seg {
		case "", ".":
			continue
		case "..":
			return "", errors.New("entry name escapes the destination")
		}
		if strings.ContainsRune(seg, ':') {
			return "", errors.New("entry name contains a drive letter or alternate data stream")
		}
		if strings.HasSuffix(seg, ".") || strings.HasSuffix(seg, " ") {
			return "", fmt.Errorf("entry segment %q ends with a dot or space", seg)
		}
		if paths.IsReservedName(seg) {
			return "", fmt.Errorf("entry segment %q is a reserved device name", seg)
		}
		out = append(out, seg)
	}
	if len(out) == 0 {
		return "", errors.New("entry name has no usable path")
	}
	target := filepath.Join(root, filepath.Join(out...))
	if !paths.IsSubPath(root, target) {
		return "", errors.New("entry name escapes the destination")
	}
	if maxLen > 0 && len(target) > maxLen {
		return "", fmt.Errorf("path is %d characters, limit is %d", len(target), maxLen)
	}
	return target, nil
}

// ExtractZip unpacks zipPath into destDir, which is created if needed.
func ExtractZip(ctx context.Context, zipPath, destDir string, limits Limits, onProgress func(Progress)) (Summary, error) {
	var sum Summary
	if limits.MaxFiles == 0 {
		limits = DefaultLimits()
	}
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return sum, fmt.Errorf("%w: %v", ErrFormat, err)
	}
	defer zr.Close()

	if len(zr.File) > limits.MaxFiles {
		return sum, fmt.Errorf("%w: %d entries, limit is %d", ErrLimit, len(zr.File), limits.MaxFiles)
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return sum, err
	}

	total := int64(0)
	entries := len(zr.File)
	for i := range zr.File {
		if err := ctx.Err(); err != nil {
			return sum, err
		}
		f := zr.File[i]
		if skipEntry(f.Name) {
			sum.Skipped++
			continue
		}
		target, err := SecureJoin(destDir, f.Name, limits.MaxPathLen)
		if err != nil {
			return sum, fmt.Errorf("%w: %q: %v", ErrUnsafePath, f.Name, err)
		}
		if err := rejectSymlinkComponents(destDir, target); err != nil {
			return sum, fmt.Errorf("%q: %w", f.Name, err)
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return sum, err
			}
			sum.Dirs++
			continue
		}
		if f.Mode()&os.ModeSymlink != 0 {
			return sum, fmt.Errorf("%w: %q", ErrSymlink, f.Name)
		}
		if !f.Mode().IsRegular() && f.Mode()&os.ModeType != 0 {
			return sum, fmt.Errorf("%w: %q is not a regular file", ErrUnsafePath, f.Name)
		}
		size := int64(f.UncompressedSize64)
		if size > limits.MaxFileSize {
			return sum, fmt.Errorf("%w: %q declares %d bytes, per-file limit is %d", ErrLimit, f.Name, size, limits.MaxFileSize)
		}
		if total+size > limits.MaxTotalSize {
			return sum, fmt.Errorf("%w: total expands past %d bytes", ErrLimit, limits.MaxTotalSize)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return sum, err
		}
		if err := extractFile(ctx, f, target, limits, &total); err != nil {
			return sum, err
		}
		sum.Files++
		sum.Bytes = total
		if onProgress != nil {
			onProgress(Progress{Entries: entries, Done: i + 1, Bytes: total, Current: f.Name})
		}
	}
	return sum, nil
}

func extractFile(ctx context.Context, f *zip.File, target string, limits Limits, total *int64) error {
	rc, err := f.Open()
	if err != nil {
		return fmt.Errorf("%w: read %q: %v", ErrFormat, f.Name, err)
	}
	defer rc.Close()

	out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	buf := make([]byte, 128<<10)
	written, copyErr := copyLimited(ctx, out, rc, limits.MaxFileSize, limits.MaxTotalSize-*total, buf)
	if closeErr := out.Close(); copyErr == nil && closeErr != nil {
		copyErr = closeErr
	}
	if copyErr != nil {
		return fmt.Errorf("extract %q: %w", f.Name, copyErr)
	}
	*total += written
	if declared := int64(f.UncompressedSize64); declared > 0 && written != declared {
		return fmt.Errorf("%w: %q produced %d of %d bytes", ErrFormat, f.Name, written, declared)
	}
	return nil
}

// copyLimited copies at most maxFile bytes and, across the whole archive, at
// most maxRemaining bytes, checking ctx on every chunk.
func copyLimited(ctx context.Context, dst io.Writer, src io.Reader, maxFile, maxRemaining int64, buf []byte) (int64, error) {
	var written int64
	for {
		if err := ctx.Err(); err != nil {
			return written, err
		}
		room := maxFile - written
		if remaining := maxRemaining - written; remaining < room {
			room = remaining
		}
		if room <= 0 {
			// Confirm the stream really ended at the limit instead of failing
			// a file that is exactly as large as it is allowed to be.
			var probe [1]byte
			n, err := src.Read(probe[:])
			switch {
			case n > 0:
				return written, ErrLimit
			case errors.Is(err, io.EOF):
				return written, nil
			case err != nil:
				return written, err
			default:
				continue
			}
		}
		if int64(len(buf)) > room {
			buf = buf[:room]
		}
		n, rerr := src.Read(buf)
		if n > 0 {
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return written, werr
			}
			written += int64(n)
		}
		if errors.Is(rerr, io.EOF) {
			return written, nil
		}
		if rerr != nil {
			return written, rerr
		}
	}
}

// skipEntry drops entries that carry no content: OS metadata, and the "./"
// placeholders that "zip -r ." style archives contain. Failing the whole
// installation over a cosmetic entry would be wrong.
func skipEntry(name string) bool {
	clean := strings.ReplaceAll(name, "\\", "/")
	if strings.HasPrefix(clean, "__MACOSX/") || strings.Contains(clean, "/__MACOSX/") {
		return true
	}
	if trimmed := strings.Trim(clean, "/"); trimmed == "" || trimmed == "." {
		return true
	}
	base := clean
	if i := strings.LastIndexByte(base, '/'); i >= 0 {
		base = base[i+1:]
	}
	return base == ".DS_Store"
}

// rejectSymlinkComponents refuses to write through a link that already exists
// inside the destination.
//
// SecureJoin stops ".." in the archive itself; this stops the other half of the
// attack, where a symbolic link or junction planted in the install folder (by an
// earlier package, by the user, or by another program) redirects an innocent
// entry such as "mods/hud.jar" outside the folder.
func rejectSymlinkComponents(root, target string) error {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnsafePath, err)
	}
	if rel == "." {
		return nil
	}
	current := root
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		if part == "" || part == "." {
			continue
		}
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				// Nothing exists from here on, so we create the rest ourselves.
				return nil
			}
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: %s is a symbolic link", ErrUnsafePath, current)
		}
	}
	return nil
}

// Contains reports whether the archive has an entry with exactly this name.
//
// The release tool uses it to refuse publishing a package that lacks the
// entrypoint its manifest names: that mistake would otherwise surface only on a
// user's machine, after the whole download.
func Contains(zipPath, name string) (bool, error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return false, fmt.Errorf("%w: %v", ErrFormat, err)
	}
	defer zr.Close()

	want := normaliseEntryName(name)
	for _, f := range zr.File {
		if normaliseEntryName(f.Name) == want {
			return true, nil
		}
	}
	return false, nil
}

func normaliseEntryName(name string) string {
	clean := strings.ReplaceAll(name, "\\", "/")
	return strings.TrimPrefix(strings.TrimPrefix(clean, "./"), "/")
}
