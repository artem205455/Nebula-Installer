//go:build windows

package paths

import (
	"errors"
	"syscall"
	"unsafe"
)

// kernel32 is loaded directly: asking Windows how much room a drive has must
// not pull a cgo dependency into an installer that otherwise has none.
var (
	kernel32            = syscall.NewLazyDLL("kernel32.dll")
	getDiskFreeSpaceExW = kernel32.NewProc("GetDiskFreeSpaceExW")
)

// FreeSpace reports the bytes available to the current user and the total size
// of the volume that holds dir. A quota or a full drive changes the first
// number, which is why it is the one the installer checks.
func FreeSpace(dir string) (free, total uint64, err error) {
	p, err := syscall.UTF16PtrFromString(dir)
	if err != nil {
		return 0, 0, err
	}
	var freeToCaller, totalBytes, totalFree uint64
	r, _, callErr := getDiskFreeSpaceExW.Call(
		uintptr(unsafe.Pointer(p)),
		uintptr(unsafe.Pointer(&freeToCaller)),
		uintptr(unsafe.Pointer(&totalBytes)),
		uintptr(unsafe.Pointer(&totalFree)),
	)
	if r == 0 {
		if callErr == syscall.Errno(0) {
			callErr = errors.New("GetDiskFreeSpaceEx failed")
		}
		return 0, 0, callErr
	}
	return freeToCaller, totalBytes, nil
}
