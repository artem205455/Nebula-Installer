package releaseserve

import (
	"fmt"
	"strings"
	"unicode"
)

// Release asset names are the only handle an asset has: the GitHub API lists them
// by name, and a client asks for one by name. The comparison is therefore byte
// for byte — which means a single invisible character inside a published name is
// enough to make a release that looks perfect on screen unreachable, and to
// produce an error message that appears to name the right asset.
//
// Two rules keep this file narrow, and nothing here goes wider:
//
//   - Only an asset name is ever cleaned, never another string, and never a
//     manifest body or a URL.
//   - Only characters that cannot be part of a Nebula asset name are removed:
//     whitespace (a valid name contains none) and the invisible formatting
//     characters listed below. Every printable character stays exactly as it is,
//     so two genuinely different names still compare as different.
//
// A cleaned name is reported as a NameFixup, so an operator learns which release
// asset needs renaming instead of the problem disappearing quietly.

// isInvisible reports whether r is a zero-width or formatting character that has
// been seen inside a published asset name, or a control character, which can
// never be part of one:
//
//	U+00AD soft hyphen              U+180E mongolian vowel separator
//	U+200B zero width space         U+200C zero width non-joiner
//	U+200D zero width joiner        U+200E left-to-right mark
//	U+200F right-to-left mark       U+202A..U+202E bidi embedding and override
//	U+2060 word joiner              U+2061..U+2064 invisible operators
//	U+FEFF zero width no-break space (a BOM when it arrives in front of text)
func isInvisible(r rune) bool {
	switch r {
	case '\u00AD', '\u180E', '\u200B', '\u200C', '\u200D', '\u200E', '\u200F',
		'\u202A', '\u202B', '\u202C', '\u202D', '\u202E',
		'\u2060', '\u2061', '\u2062', '\u2063', '\u2064', '\uFEFF':
		return true
	}
	return r < 0x20 || r == 0x7F
}

// NameFixup records a published asset name that had to be cleaned before it could
// be compared with the name a request asks for.
type NameFixup struct {
	// Published is the name exactly as the release lists it.
	Published string `json:"published"`
	// Cleaned is the name after the characters that cannot be part of one were
	// removed; that is what was matched.
	Cleaned string `json:"cleaned"`
	// Removed lists the removed codepoints as "U+2060", in the order they
	// appeared.
	Removed []string `json:"removed"`
}

// canonicalName removes the characters that cannot be part of a release asset
// name. A name that needs no cleaning is returned unchanged with no removals, so
// the common path allocates nothing and never rewrites a name.
func canonicalName(name string) (string, []string) {
	dirty := false
	for _, r := range name {
		if unicode.IsSpace(r) || isInvisible(r) {
			dirty = true
			break
		}
	}
	if !dirty {
		return name, nil
	}
	var b strings.Builder
	b.Grow(len(name))
	removed := make([]string, 0, 2)
	for _, r := range name {
		if unicode.IsSpace(r) || isInvisible(r) {
			removed = append(removed, codepoint(r))
			continue
		}
		b.WriteRune(r)
	}
	return b.String(), removed
}

// codepoint renders a rune the way somebody can search for it.
func codepoint(r rune) string { return fmt.Sprintf("U+%04X", r) }

// describeRemoved renders removed codepoints for a message or a log line.
func describeRemoved(removed []string) string {
	if len(removed) == 0 {
		return "none"
	}
	return strings.Join(removed, ", ")
}

// quoteName escapes a name for an error body: %q renders U+2060 as \u2060
// instead of an indistinguishable absence of anything.
func quoteName(name string) string { return fmt.Sprintf("%q", name) }
