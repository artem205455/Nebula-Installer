// Command nebula-brandicon proves that a built Windows executable carries the
// Nebula icon itself, not merely an icon resource.
//
// The framework ships a default icon — a white square with a grey W — and that
// default is a perfectly valid RT_GROUP_ICON/RT_ICON pair, so counting resources
// proves nothing. This command compares the images inside the executable with the
// icon file the build generated from frontend/dist/logo.png, frame by frame, by
// their pixels, and refuses an executable that carries a different picture.
//
//	go run ./cmd/nebula-brandicon -verify-pe build/bin/NebulaInstaller.exe -ico build/windows/icon.ico
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/nebula-client/installer/internal/brandicon"
)

func main() {
	verify := flag.String("verify-pe", "", "the Windows executable to inspect")
	icoPath := flag.String("ico", "build/windows/icon.ico", "the icon the build generated from the logo")
	flag.Parse()

	if *verify == "" {
		fmt.Fprintln(os.Stderr, "nebula-brandicon: pass -verify-pe <NebulaInstaller.exe>")
		os.Exit(2)
	}

	match, err := brandicon.VerifyIcon(*verify, *icoPath)
	if err != nil {
		fail("%v", err)
	}
	fmt.Printf("%s carries the Nebula icon: %d of %d frames match %s (%.1f%% blue)\n",
		*verify, match.Matched, match.Frames, *icoPath, match.Blue)
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "nebula-brandicon: "+format+"\n", args...)
	os.Exit(1)
}
