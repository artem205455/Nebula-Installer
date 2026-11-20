//go:build dev

package keys

import (
	"os"
	"strings"
)

// overrideKey lets a development build take the public key from the
// environment. It only exists under the "dev" build tag, so a release binary
// can never be talked out of its embedded key by an environment variable.
func overrideKey(string) string {
	return strings.TrimSpace(os.Getenv("NEBULA_RELEASE_PUBKEY"))
}
