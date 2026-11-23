//go:build !windows

package shell

// Notify does nothing where there is no message box. Callers write the same
// text to the log first, so the information is never only in this call.
func Notify(title, text string) error {
	return nil
}
