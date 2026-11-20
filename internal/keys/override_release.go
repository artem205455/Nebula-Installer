//go:build !dev

package keys

// overrideKey is a no-op in release builds: the embedded keyring is the only
// source of trust.
func overrideKey(string) string { return "" }
