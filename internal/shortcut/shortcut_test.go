package shortcut

import (
	"errors"
	"runtime"
	"testing"
)

func TestSpecValidation(t *testing.T) {
	if err := (Spec{}).validate(); !errors.Is(err, ErrInvalidSpec) {
		t.Fatalf("empty spec: got %v, want ErrInvalidSpec", err)
	}
	if err := (Spec{Name: "Nebula Client"}).validate(); !errors.Is(err, ErrInvalidSpec) {
		t.Fatalf("missing target: got %v, want ErrInvalidSpec", err)
	}
	if err := (Spec{Name: "Nebula Client", TargetPath: `C:\Nebula\Nebula.exe`}).validate(); err != nil {
		t.Fatalf("valid spec rejected: %v", err)
	}
}

func TestCreateRejectsInvalidSpec(t *testing.T) {
	if _, err := Create(Spec{}); !errors.Is(err, ErrInvalidSpec) {
		t.Fatalf("got %v, want ErrInvalidSpec", err)
	}
}

func TestCreateOnNonWindowsIsUnsupported(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("on Windows this would create a real shortcut")
	}
	if _, err := Create(Spec{Name: "Nebula Client", TargetPath: `C:\Nebula\Nebula.exe`}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("got %v, want ErrUnsupported", err)
	}
}

func TestLastLine(t *testing.T) {
	cases := map[string]string{
		"":                                "",
		"\r\n\r\n":                        "",
		"warning\r\nC:\\Users\\me\\Desktop\\Nebula Client.lnk\r\n": `C:\Users\me\Desktop\Nebula Client.lnk`,
		"single line":                     "single line",
		"a\n\n  b  \n\n":                  "b",
	}
	for in, want := range cases {
		if got := lastLine(in); got != want {
			t.Errorf("lastLine(%q) = %q, want %q", in, got, want)
		}
	}
}
