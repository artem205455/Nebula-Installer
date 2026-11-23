//go:build windows

package shell

import (
	"syscall"
	"unsafe"
)

// user32 is loaded for the message box only. A headless run has no window of
// its own, so this is the only way to tell the user what happened.
var procMessageBoxW = syscall.NewLazyDLL("user32.dll").NewProc("MessageBoxW")

// Notify shows a modal information box and returns once it is dismissed.
func Notify(title, text string) error {
	t, err := syscall.UTF16PtrFromString(title)
	if err != nil {
		return err
	}
	body, err := syscall.UTF16PtrFromString(text)
	if err != nil {
		return err
	}
	const mbOK, mbIconInformation = 0x00000000, 0x00000040
	if _, _, callErr := procMessageBoxW.Call(
		0,
		uintptr(unsafe.Pointer(body)),
		uintptr(unsafe.Pointer(t)),
		uintptr(mbOK|mbIconInformation),
	); callErr != syscall.Errno(0) {
		return callErr
	}
	return nil
}
