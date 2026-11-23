//go:build !windows

package paths

import "syscall"

// FreeSpace reports the bytes available to the current user and the total size
// of the volume that holds dir, so the same checks behave the same way while
// the installer is developed off Windows.
func FreeSpace(dir string) (free, total uint64, err error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, 0, err
	}
	block := uint64(st.Bsize)
	return uint64(st.Bavail) * block, uint64(st.Blocks) * block, nil
}
