package version_test

import (
	"reflect"
	"testing"

	"github.com/nebula-client/installer/internal/version"
)

func TestParse(t *testing.T) {
	cases := []struct {
		in                     string
		major, minor, patch    int
		pre                    []string
		ok                     bool
	}{
		{in: "1", major: 1, ok: true},
		{in: "v1.2.3", major: 1, minor: 2, patch: 3, ok: true},
		{in: "1.8.9", major: 1, minor: 8, patch: 9, ok: true},
		{in: "2.0.0-beta.1", major: 2, pre: []string{"beta", "1"}, ok: true},
		{in: "1.0.0+build.5", major: 1, ok: true},
		{in: "", ok: false},
		{in: "1.2.3.4", ok: false},
		{in: "a.b.c", ok: false},
		{in: "1..3", ok: false},
		{in: "1.0.0-", ok: false},
	}
	for _, c := range cases {
		got, err := version.Parse(c.in)
		if c.ok && err != nil {
			t.Errorf("Parse(%q) failed: %v", c.in, err)
			continue
		}
		if !c.ok {
			if err == nil {
				t.Errorf("Parse(%q) should have failed, got %+v", c.in, got)
			}
			continue
		}
		if got.Major != c.major || got.Minor != c.minor || got.Patch != c.patch {
			t.Errorf("Parse(%q) = %d.%d.%d", c.in, got.Major, got.Minor, got.Patch)
		}
		if !reflect.DeepEqual(got.Pre, c.pre) {
			t.Errorf("Parse(%q) prerelease = %v, want %v", c.in, got.Pre, c.pre)
		}
	}
}

func TestCompare(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.0.0", "1.0.0", 0},
		{"1.0.0", "1.0.1", -1},
		{"1.0.1", "1.0.0", 1},
		{"2.0.0", "1.9.9", 1},
		{"1.0.0-beta", "1.0.0", -1},
		{"1.0.0", "1.0.0-beta", 1},
		{"1.0.0-beta.2", "1.0.0-beta.10", -1},
		{"1.0.0-alpha", "1.0.0-beta", -1},
		{"v1.4.2", "1.4.2", 0},
	}
	for _, c := range cases {
		a, err := version.Parse(c.a)
		if err != nil {
			t.Fatalf("Parse(%q): %v", c.a, err)
		}
		b, err := version.Parse(c.b)
		if err != nil {
			t.Fatalf("Parse(%q): %v", c.b, err)
		}
		if got := a.Compare(b); got != c.want {
			t.Errorf("%s.Compare(%s) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestIsNewerAndAtLeast(t *testing.T) {
	if !version.IsNewer("1.0.0", "1.0.1") {
		t.Error("1.0.1 should be newer than 1.0.0")
	}
	if version.IsNewer("1.0.1", "1.0.0") {
		t.Error("1.0.0 should not be newer than 1.0.1")
	}
	if !version.AtLeast("1.2.0", "1.2.0") {
		t.Error("a version must be at least itself")
	}
	if !version.AtLeast("1.3.0", "1.2.0") {
		t.Error("1.3.0 should satisfy 1.2.0")
	}
	if version.AtLeast("1.1.0", "1.2.0") {
		t.Error("1.1.0 must not satisfy 1.2.0")
	}
	// Unparsable versions degrade to string comparison instead of exploding.
	if version.IsNewer("garbage", "garbage") {
		t.Error("identical unparsable versions must not count as newer")
	}
}
