//go:build !windows

package uninstall

// Register refuses on platforms that have no such registry.
func Register(info Info) error {
	if err := info.Validate(); err != nil {
		return err
	}
	return ErrUnsupported
}

// Remove refuses on platforms that have no such registry.
func Remove(key string) error {
	if _, err := RemoveScript(key); err != nil {
		return err
	}
	return ErrUnsupported
}

// ScheduleSelfDelete refuses on platforms without the Windows deletion rules
// that make it necessary in the first place.
func ScheduleSelfDelete(dir string, pid int) error {
	if _, err := SelfDeleteScript(dir, pid); err != nil {
		return err
	}
	return ErrUnsupported
}
