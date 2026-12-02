package installer

import (
	"context"
	"errors"
	"os"
	"strings"
)

// Sentinel errors. The UI maps these to localised messages, so their identity
// matters more than their wording.
var (
	// ErrTarget means the install folder is unusable.
	ErrTarget = errors.New("invalid install folder")
	// ErrNetwork covers transport failures, timeouts and bad HTTP statuses.
	ErrNetwork = errors.New("network error")
	// ErrManifest means the manifest was missing, malformed or for another
	// channel.
	ErrManifest = errors.New("invalid release manifest")
	// ErrSignature means the Ed25519 signature did not verify.
	ErrSignature = errors.New("release signature check failed")
	// ErrIntegrity means the SHA-256 of the package did not match.
	ErrIntegrity = errors.New("package integrity check failed")
	// ErrDecrypt means an encrypted package could not be opened.
	ErrDecrypt = errors.New("package decryption failed")
	// ErrPackage means the archive was unsafe, truncated or incomplete.
	ErrPackage = errors.New("invalid release package")
	// ErrArchitecture means the package names a launcher built for a CPU this
	// product does not support, or one that cannot run on this machine.
	ErrArchitecture = errors.New("incompatible launcher architecture")
	// ErrDisk covers local file system failures.
	ErrDisk = errors.New("file system error")
)

// Error codes handed to the frontend.
const (
	CodeCancelled    = "cancelled"
	CodeNetwork      = "network"
	CodeManifest     = "manifest"
	CodeArchitecture = "architecture"
	CodeSignature    = "signature"
	CodeIntegrity    = "integrity"
	CodeDecrypt      = "decrypt"
	CodeTarget       = "target"
	CodePermission   = "permission"
	CodeDisk         = "disk"
	CodeUnknown      = "unknown"
)

// IsCancelled reports whether the run stopped because the caller asked it to.
func IsCancelled(err error) bool {
	return errors.Is(err, context.Canceled)
}

// Classify turns an error into a stable code for the UI.
func Classify(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, context.Canceled):
		return CodeCancelled
	case errors.Is(err, ErrNetwork):
		return CodeNetwork
	case errors.Is(err, ErrSignature):
		return CodeSignature
	case errors.Is(err, ErrIntegrity):
		return CodeIntegrity
	case errors.Is(err, ErrDecrypt):
		return CodeDecrypt
	case errors.Is(err, ErrManifest), errors.Is(err, ErrPackage):
		return CodeManifest
	case errors.Is(err, ErrArchitecture):
		return CodeArchitecture
	case errors.Is(err, ErrTarget):
		return CodeTarget
	case errors.Is(err, os.ErrPermission):
		return CodePermission
	case errors.Is(err, ErrDisk), errors.Is(err, os.ErrNotExist):
		return CodeDisk
	}
	return CodeUnknown
}

// HumanMessage is the technical text written to the log and shown as a detail
// line under a localised UI message.
func HumanMessage(err error) string {
	if err == nil {
		return ""
	}
	msg := strings.TrimSpace(err.Error())
	if msg == "" {
		return "unknown error"
	}
	return msg
}
