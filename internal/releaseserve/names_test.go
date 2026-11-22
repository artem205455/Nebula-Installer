package releaseserve

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode"
)

// TestCanonicalName pins the only cleaning the server performs: whitespace and the
// invisible formatting characters that cannot be part of an asset name. Every
// printable character stays, so two different names still compare as different.
func TestCanonicalName(t *testing.T) {
	cases := []struct {
		label   string
		in      string
		want    string
		removed []string
	}{
		{"clean manifest name", "launcher-manifest.json", "launcher-manifest.json", nil},
		{"clean package name", "nebula-launcher-1.0.0.zip", "nebula-launcher-1.0.0.zip", nil},
		{"word joiner", "launcher-manifest.json\u2060", "launcher-manifest.json", []string{"U+2060"}},
		{"zero width space", "client-manifest.json\u200B", "client-manifest.json", []string{"U+200B"}},
		{"bom in front", "\uFEFFclient-manifest.json", "client-manifest.json", []string{"U+FEFF"}},
		{"soft hyphen", "nebula-client-1.0.0.zip\u00AD", "nebula-client-1.0.0.zip", []string{"U+00AD"}},
		{"zero width joiner", "nebula-launcher-1.0.0.zip\u200D", "nebula-launcher-1.0.0.zip", []string{"U+200D"}},
		{"right-to-left mark", "launcher-manifest.json\u200F", "launcher-manifest.json", []string{"U+200F"}},
		{"trailing crlf", "launcher-manifest.json\r\n", "launcher-manifest.json", []string{"U+000D", "U+000A"}},
		{"surrounding spaces", " launcher-manifest.json ", "launcher-manifest.json", []string{"U+0020", "U+0020"}},
		{"tab inside", "launcher\tmanifest.json", "launchermanifest.json", []string{"U+0009"}},
		// Nothing is invented: an invisible character inside a name is removed, it
		// is not turned into the separator that would make the name match.
		{"a hyphen is not invented", "launcher\u200Bmanifest.json", "launchermanifest.json", []string{"U+200B"}},
		{"case is preserved", "Nebula-Manifest.JSON", "Nebula-Manifest.JSON", nil},
	}
	for _, tc := range cases {
		got, removed := canonicalName(tc.in)
		if got != tc.want {
			t.Fatalf("%s: canonicalName(%q) = %q, want %q", tc.label, tc.in, got, tc.want)
		}
		if len(removed) != len(tc.removed) {
			t.Fatalf("%s: removed %v, want %v", tc.label, removed, tc.removed)
		}
		for i := range removed {
			if removed[i] != tc.removed[i] {
				t.Fatalf("%s: removed %v, want %v", tc.label, removed, tc.removed)
			}
		}
	}
}

// TestCanonicalNameKeepsPrintableText is the guard against over-cleaning: a name
// that is merely unusual must come back untouched.
func TestCanonicalNameKeepsPrintableText(t *testing.T) {
	for _, name := range []string{"nebula-клиент.zip", "nebula-client-1.0.0+.zip", "Nebula_1.0.zip"} {
		got, removed := canonicalName(name)
		if got != name || removed != nil {
			t.Fatalf("canonicalName(%q) = %q / %v, want it untouched", name, got, removed)
		}
	}
}

// TestValidateNamesRefusesADamagedName is the startup guard: the names the routes
// compare against are written down once, and a stray character in one of them
// must stop the process instead of failing every request.
func TestValidateNamesRefusesADamagedName(t *testing.T) {
	cfg := FromEnv("test")
	if err := cfg.ValidateNames(); err != nil {
		t.Fatalf("the shipped names must be valid: %v", err)
	}
	if cfg.Launcher.ManifestName != "launcher-manifest.json" || cfg.Client.ManifestName != "client-manifest.json" {
		t.Fatalf("unexpected manifest names: %q, %q", cfg.Launcher.ManifestName, cfg.Client.ManifestName)
	}

	damaged := map[string]func(*Config){
		"word joiner": func(c *Config) { c.Launcher.ManifestName = "launcher-manifest.json\u2060" },
		"bom":         func(c *Config) { c.Client.ManifestName = "\uFEFFclient-manifest.json" },
		"trailing space": func(c *Config) {
			c.Launcher.ManifestName = "launcher-manifest.json "
		},
		"wrong name": func(c *Config) { c.Client.ManifestName = "client-manifest.json.bak" },
		"missing":    func(c *Config) { c.Launcher.ManifestName = "" },
	}
	for label, damage := range damaged {
		broken := cfg
		damage(&broken)
		if err := broken.ValidateNames(); err == nil {
			t.Fatalf("%s: a damaged manifest name must be refused", label)
		}
	}
}

// TestSourceFilesContainNoInvisibleCharacters is the fix at the source. The asset
// names the server compares against come from Go literals, workflow files and env
// files; one invisible character in any of them breaks a whole component while
// looking identical on screen, so the repository itself is checked.
func TestSourceFilesContainNoInvisibleCharacters(t *testing.T) {
	root := filepath.Join("..", "..")
	scanned := 0
	var offenders []string

	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			switch entry.Name() {
			case ".git", "node_modules", "vendor", "build", "dist":
				return fs.SkipDir
			}
			return nil
		}
		switch filepath.Ext(entry.Name()) {
		case ".go", ".yml", ".yaml", ".json", ".service", ".example":
		default:
			return nil
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		scanned++
		line := 1
		for _, r := range string(data) {
			if r == '\n' {
				line++
				continue
			}
			if unicode.IsSpace(r) || !isInvisible(r) {
				continue
			}
			offenders = append(offenders, fmt.Sprintf("%s:%d: %s", path, line, codepoint(r)))
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
	if scanned == 0 {
		t.Fatal("no source files were scanned; the guard is not looking where it should")
	}
	if len(offenders) > 0 {
		t.Fatalf("a source file contains an invisible character that would break an asset name:\n%s",
			strings.Join(offenders, "\n"))
	}
}
