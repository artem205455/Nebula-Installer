//go:build !windows

package shortcut

// create refuses to pretend on platforms without .lnk files. The installer
// treats this as a warning, never as a failed installation, so development on
// macOS or Linux behaves sensibly.
func create(spec Spec) (string, error) {
	if err := spec.validate(); err != nil {
		return "", err
	}
	return "", ErrUnsupported
}

// Create is the platform entry point used by the installer.
var Create = create
