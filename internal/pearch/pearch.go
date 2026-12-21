// Package pearch reads the machine type out of a Windows executable's PE
// header.
//
// The installer uses it to refuse a package whose launcher was built for a
// different architecture before it is committed to the install folder. The
// manifest carries no architecture field, and the package digest only proves
// the bytes are the ones that were signed — not that they can run here.
package pearch

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
)

// Machine types from the PE/COFF specification.
const (
	MachineI386  uint16 = 0x014c
	MachineAMD64 uint16 = 0x8664
	MachineARM64 uint16 = 0xaa64
)

// Machine reads the COFF machine field of one executable.
func Machine(path string) (uint16, error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer file.Close()

	var dos [0x40]byte
	if _, err := io.ReadFull(file, dos[:]); err != nil {
		return 0, errors.New("the file is too short to be a Windows executable")
	}
	if dos[0] != 'M' || dos[1] != 'Z' {
		return 0, errors.New("not a Windows executable")
	}
	offset := int64(binary.LittleEndian.Uint32(dos[0x3c:0x40]))
	if offset <= 0 {
		return 0, errors.New("the PE header offset is invalid")
	}

	var header [24]byte
	if _, err := file.ReadAt(header[:], offset); err != nil {
		return 0, errors.New("the PE header is truncated")
	}
	if header[0] != 'P' || header[1] != 'E' || header[2] != 0 || header[3] != 0 {
		return 0, errors.New("not a PE image")
	}
	return binary.LittleEndian.Uint16(header[4:6]), nil
}

// Name renders a machine type for a message a person reads.
func Name(machine uint16) string {
	switch machine {
	case MachineAMD64:
		return "x64"
	case MachineI386:
		return "x86 (32-bit)"
	case MachineARM64:
		return "ARM64"
	default:
		return fmt.Sprintf("machine 0x%04x", machine)
	}
}
