package pearch

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writePE writes the smallest file the header reader has to understand: a DOS
// header pointing at a COFF header with the machine the caller names.
func writePE(t *testing.T, machine uint16) string {
	t.Helper()
	data := make([]byte, 0x200)
	copy(data, "MZ")
	const peOffset = 0x80
	binary.LittleEndian.PutUint32(data[0x3c:0x40], peOffset)
	copy(data[peOffset:], "PE\x00\x00")
	binary.LittleEndian.PutUint16(data[peOffset+4:peOffset+6], machine)

	path := filepath.Join(t.TempDir(), "fixture.exe")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestMachineReadsTheCOFFField(t *testing.T) {
	cases := map[uint16]string{
		MachineAMD64: "x64",
		MachineI386:  "x86 (32-bit)",
		MachineARM64: "ARM64",
	}
	for machine, want := range cases {
		got, err := Machine(writePE(t, machine))
		if err != nil {
			t.Fatalf("%s: %v", want, err)
		}
		if got != machine {
			t.Fatalf("machine = 0x%04x, want 0x%04x", got, machine)
		}
		if Name(got) != want {
			t.Fatalf("Name(0x%04x) = %q, want %q", got, Name(got), want)
		}
	}
}

func TestMachineRejectsWhatIsNotAnExecutable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "plain.txt")
	// Long enough to hold the DOS header, so the refusal below is the "MZ"
	// check and not the length check the truncated-header test covers.
	body := []byte(strings.Repeat("plain text ", 8))
	if err := os.WriteFile(path, body, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Machine(path); err == nil || !strings.Contains(err.Error(), "not a Windows executable") {
		t.Fatalf("got %v, want a refusal", err)
	}
}

func TestMachineRejectsATruncatedHeader(t *testing.T) {
	data := make([]byte, 0x90)
	copy(data, "MZ")
	binary.LittleEndian.PutUint32(data[0x3c:0x40], 0x200) // past the end
	path := filepath.Join(t.TempDir(), "truncated.exe")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Machine(path); err == nil {
		t.Fatal("a header past the end of the file must be refused")
	}
}

func TestNameOfAnUnknownMachineIsExplicit(t *testing.T) {
	if got := Name(0x1234); !strings.Contains(got, "0x1234") {
		t.Fatalf("Name(0x1234) = %q", got)
	}
}
