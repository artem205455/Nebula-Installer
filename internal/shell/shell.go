// Package shell starts processes and reveals folders on the host OS.
package shell

import "errors"

// ErrEmptyPath is returned when a path argument is blank.
var ErrEmptyPath = errors.New("path is empty")
