// Package version implements the small subset of semantic versioning the
// installer needs: parsing, comparison and "is this release newer".
package version

import (
	"fmt"
	"strconv"
	"strings"
)

// Version is a parsed semantic version. Build metadata is discarded because it
// carries no ordering information.
type Version struct {
	Major int
	Minor int
	Patch int
	Pre   []string
	Raw   string
}

// Parse accepts "1", "1.2", "1.2.3", an optional leading "v", an optional
// "-prerelease" suffix and an optional "+build" suffix.
func Parse(s string) (Version, error) {
	v := Version{Raw: strings.TrimSpace(s)}
	if v.Raw == "" {
		return v, fmt.Errorf("version is empty")
	}
	core := v.Raw
	if i := strings.IndexByte(core, '+'); i >= 0 {
		core = core[:i]
	}
	if i := strings.IndexByte(core, '-'); i >= 0 {
		pre := strings.TrimPrefix(core[i:], "-")
		core = core[:i]
		if pre == "" {
			return v, fmt.Errorf("invalid version %q: empty prerelease", v.Raw)
		}
		v.Pre = strings.Split(pre, ".")
	}
	core = strings.TrimPrefix(core, "v")
	if core == "" {
		return v, fmt.Errorf("invalid version %q", v.Raw)
	}
	parts := strings.Split(core, ".")
	if len(parts) > 3 {
		return v, fmt.Errorf("invalid version %q: too many segments", v.Raw)
	}
	targets := []*int{&v.Major, &v.Minor, &v.Patch}
	for i, p := range parts {
		if p == "" {
			return v, fmt.Errorf("invalid version %q: empty segment", v.Raw)
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return v, fmt.Errorf("invalid version %q: %q is not a number", v.Raw, p)
		}
		*targets[i] = n
	}
	return v, nil
}

// Compare returns -1, 0 or 1 following semver precedence rules.
func (v Version) Compare(o Version) int {
	if c := cmpInt(v.Major, o.Major); c != 0 {
		return c
	}
	if c := cmpInt(v.Minor, o.Minor); c != 0 {
		return c
	}
	if c := cmpInt(v.Patch, o.Patch); c != 0 {
		return c
	}
	return comparePre(v.Pre, o.Pre)
}

// IsNewer reports whether candidate is a later version than current. When
// either side cannot be parsed the two strings are compared literally, which is
// the safest behaviour for an installer.
func IsNewer(current, candidate string) bool {
	cur, err1 := Parse(current)
	cand, err2 := Parse(candidate)
	if err1 != nil || err2 != nil {
		return strings.TrimSpace(current) != strings.TrimSpace(candidate)
	}
	return cand.Compare(cur) > 0
}

// AtLeast reports whether have >= want, falling back to string equality.
func AtLeast(have, want string) bool {
	h, err1 := Parse(have)
	w, err2 := Parse(want)
	if err1 != nil || err2 != nil {
		return strings.TrimSpace(have) == strings.TrimSpace(want)
	}
	return h.Compare(w) >= 0
}

func comparePre(a, b []string) int {
	switch {
	case len(a) == 0 && len(b) == 0:
		return 0
	case len(a) == 0:
		return 1 // a release outranks a prerelease
	case len(b) == 0:
		return -1
	}
	for i := 0; i < len(a) && i < len(b); i++ {
		if c := comparePrePart(a[i], b[i]); c != 0 {
			return c
		}
	}
	return cmpInt(len(a), len(b))
}

func comparePrePart(a, b string) int {
	ai, aerr := strconv.Atoi(a)
	bi, berr := strconv.Atoi(b)
	switch {
	case aerr == nil && berr == nil:
		return cmpInt(ai, bi)
	case aerr == nil:
		return -1 // numeric identifiers rank lower than alphanumeric
	case berr == nil:
		return 1
	default:
		return strings.Compare(a, b)
	}
}

func cmpInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}
