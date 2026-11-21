package archive_test

import (
	"archive/zip"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nebula-client/installer/internal/archive"
)

func TestSecureJoinAcceptsNormalNames(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"mods/hud.jar", `mods\hud.jar`, "./config/nebula.toml", "dir/./file.txt", "a/b/c/d.txt"} {
		if _, err := archive.SecureJoin(root, name, 240); err != nil {
			t.Errorf("SecureJoin(%q) = %v, want success", name, err)
		}
	}
}

func TestSecureJoinRejectsEscapes(t *testing.T) {
	root := t.TempDir()
	cases := []string{
		"",
		"../evil.txt",
		"a/../../evil.txt",
		`a\..\..\evil.txt`,
		"/etc/passwd",
		`C:\Windows\System32\evil.dll`,
		`\\server\share\evil.txt`,
		"//server/share/evil.txt",
		"mods/hud.jar:stream",
		"con.txt",
		"nul",
		"COM1.log",
		"lpt9.dat",
		"dir./file.txt",
		"dir /file.txt",
	}
	for _, name := range cases {
		if _, err := archive.SecureJoin(root, name, 240); err == nil {
			t.Errorf("SecureJoin(%q) should have been refused", name)
		}
	}
}

func TestSecureJoinRespectsLengthLimit(t *testing.T) {
	root := t.TempDir()
	if _, err := archive.SecureJoin(root, strings.Repeat("a", 100)+"/f.txt", 40); err == nil {
		t.Fatal("an over-long path must be refused")
	}
}

func TestExtractZipHappyPath(t *testing.T) {
	src := map[string]string{
		"Nebula.exe":              "launcher",
		"mods/nebula-hud.jar":     "jar-bytes",
		"config/nebula.toml":      "enabled = true\n",
	}
	zipPath := writeZip(t, func(zw *zip.Writer) error {
		for name, content := range src {
			w, err := zw.Create(name)
			if err != nil {
				return err
			}
			if _, err := w.Write([]byte(content)); err != nil {
				return err
			}
		}
		return nil
	})

	dest := filepath.Join(t.TempDir(), "out")
	sum, err := archive.ExtractZip(context.Background(), zipPath, dest, archive.DefaultLimits(), nil)
	if err != nil {
		t.Fatalf("ExtractZip: %v", err)
	}
	if sum.Files != len(src) {
		t.Fatalf("extracted %d files, want %d", sum.Files, len(src))
	}
	for name, content := range src {
		got, err := os.ReadFile(filepath.Join(dest, filepath.FromSlash(name)))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if string(got) != content {
			t.Errorf("%s = %q, want %q", name, got, content)
		}
	}
}

func TestExtractZipRejectsTraversal(t *testing.T) {
	zipPath := writeZip(t, func(zw *zip.Writer) error {
		w, err := zw.Create("../escape.txt")
		if err != nil {
			return err
		}
		_, err = w.Write([]byte("pwned"))
		return err
	})

	parent := t.TempDir()
	dest := filepath.Join(parent, "out")
	if _, err := archive.ExtractZip(context.Background(), zipPath, dest, archive.DefaultLimits(), nil); !errors.Is(err, archive.ErrUnsafePath) {
		t.Fatalf("got %v, want ErrUnsafePath", err)
	}
	if _, err := os.Stat(filepath.Join(parent, "escape.txt")); !os.IsNotExist(err) {
		t.Fatal("a traversal entry was written outside the destination")
	}
}

func TestExtractZipRejectsSymlink(t *testing.T) {
	zipPath := writeZip(t, func(zw *zip.Writer) error {
		hdr := &zip.FileHeader{Name: "link"}
		hdr.SetMode(os.ModeSymlink | 0o777)
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			return err
		}
		_, err = w.Write([]byte("../../etc/passwd"))
		return err
	})

	if _, err := archive.ExtractZip(context.Background(), zipPath, t.TempDir(), archive.DefaultLimits(), nil); !errors.Is(err, archive.ErrSymlink) {
		t.Fatalf("got %v, want ErrSymlink", err)
	}
}

func TestExtractZipEnforcesFileSizeLimit(t *testing.T) {
	zipPath := writeZip(t, func(zw *zip.Writer) error {
		w, err := zw.Create("big.bin")
		if err != nil {
			return err
		}
		_, err = w.Write([]byte(strings.Repeat("x", 64)))
		return err
	})
	limits := archive.Limits{MaxFiles: 10, MaxFileSize: 8, MaxTotalSize: 1 << 20, MaxPathLen: 240}
	if _, err := archive.ExtractZip(context.Background(), zipPath, t.TempDir(), limits, nil); !errors.Is(err, archive.ErrLimit) {
		t.Fatalf("got %v, want ErrLimit", err)
	}
}

func TestExtractZipEnforcesTotalSizeLimit(t *testing.T) {
	zipPath := writeZip(t, func(zw *zip.Writer) error {
		for _, name := range []string{"a.bin", "b.bin"} {
			w, err := zw.Create(name)
			if err != nil {
				return err
			}
			if _, err := w.Write([]byte("12345678")); err != nil {
				return err
			}
		}
		return nil
	})
	limits := archive.Limits{MaxFiles: 10, MaxFileSize: 8, MaxTotalSize: 10, MaxPathLen: 240}
	if _, err := archive.ExtractZip(context.Background(), zipPath, t.TempDir(), limits, nil); !errors.Is(err, archive.ErrLimit) {
		t.Fatalf("got %v, want ErrLimit", err)
	}
}

func TestExtractZipSkipsOSMetadata(t *testing.T) {
	zipPath := writeZip(t, func(zw *zip.Writer) error {
		for _, name := range []string{"__MACOSX/._Nebula.exe", "mods/.DS_Store", "Nebula.exe"} {
			w, err := zw.Create(name)
			if err != nil {
				return err
			}
			if _, err := w.Write([]byte("x")); err != nil {
				return err
			}
		}
		return nil
	})
	dest := t.TempDir()
	sum, err := archive.ExtractZip(context.Background(), zipPath, dest, archive.DefaultLimits(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if sum.Files != 1 || sum.Skipped != 2 {
		t.Fatalf("files=%d skipped=%d, want 1/2", sum.Files, sum.Skipped)
	}
}

func TestExtractZipCancelled(t *testing.T) {
	zipPath := writeZip(t, func(zw *zip.Writer) error {
		w, err := zw.Create("a.txt")
		if err != nil {
			return err
		}
		_, err = w.Write([]byte("x"))
		return err
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := archive.ExtractZip(ctx, zipPath, t.TempDir(), archive.DefaultLimits(), nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context.Canceled", err)
	}
}

func TestExtractZipCorruptArchive(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bad.zip")
	if err := os.WriteFile(path, []byte("this is not a zip"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := archive.ExtractZip(context.Background(), path, t.TempDir(), archive.DefaultLimits(), nil); !errors.Is(err, archive.ErrFormat) {
		t.Fatalf("got %v, want ErrFormat", err)
	}
}

func writeZip(t *testing.T, fill func(*zip.Writer) error) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "archive.zip")
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create zip: %v", err)
	}
	zw := zip.NewWriter(f)
	if err := fill(zw); err != nil {
		t.Fatalf("fill zip: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip writer: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close zip file: %v", err)
	}
	return path
}


func TestExtractZipSkipsPlaceholderEntries(t *testing.T) {
	// "zip -r ." style archives carry a directory entry for "./"; it has no
	// content and must not fail the whole installation.
	zipPath := writeZip(t, func(zw *zip.Writer) error {
		if _, err := zw.CreateHeader(&zip.FileHeader{Name: "./"}); err != nil {
			return err
		}
		for _, name := range []string{".", "Nebula.exe"} {
			w, err := zw.Create(name)
			if err != nil {
				return err
			}
			if _, err := w.Write([]byte("x")); err != nil {
				return err
			}
		}
		return nil
	})
	sum, err := archive.ExtractZip(context.Background(), zipPath, t.TempDir(), archive.DefaultLimits(), nil)
	if err != nil {
		t.Fatalf("ExtractZip: %v", err)
	}
	if sum.Files != 1 || sum.Skipped != 2 {
		t.Fatalf("files=%d skipped=%d, want 1/2", sum.Files, sum.Skipped)
	}
}

func TestExtractZipRejectsSymlinkInsideDestination(t *testing.T) {
	outside := t.TempDir()
	dest := t.TempDir()
	// The other half of zip slip: the archive is innocent, but a link already in
	// the install folder redirects an entry outside it.
	if err := os.Symlink(outside, filepath.Join(dest, "mods")); err != nil {
		t.Skipf("symlinks are not available here: %v", err)
	}
	zipPath := writeZip(t, func(zw *zip.Writer) error {
		w, err := zw.Create("mods/hud.jar")
		if err != nil {
			return err
		}
		_, err = w.Write([]byte("payload"))
		return err
	})

	_, err := archive.ExtractZip(context.Background(), zipPath, dest, archive.DefaultLimits(), nil)
	if !errors.Is(err, archive.ErrUnsafePath) {
		t.Fatalf("got %v, want ErrUnsafePath", err)
	}
	if _, statErr := os.Stat(filepath.Join(outside, "hud.jar")); !os.IsNotExist(statErr) {
		t.Fatal("a file was written through the link, outside the destination")
	}
}

func TestContains(t *testing.T) {
	zipPath := writeZip(t, func(zw *zip.Writer) error {
		w, err := zw.Create("Nebula/Nebula.exe")
		if err != nil {
			return err
		}
		_, err = w.Write([]byte("x"))
		return err
	})

	ok, err := archive.Contains(zipPath, "Nebula/Nebula.exe")
	if err != nil || !ok {
		t.Fatalf("Contains = %v, %v; want true", ok, err)
	}
	ok, err = archive.Contains(zipPath, "Nebula.exe")
	if err != nil || ok {
		t.Fatalf("Contains at the archive root = %v, %v; want false", ok, err)
	}
	if _, err := archive.Contains(filepath.Join(t.TempDir(), "missing.zip"), "Nebula.exe"); !errors.Is(err, archive.ErrFormat) {
		t.Fatalf("got %v, want ErrFormat", err)
	}
}
