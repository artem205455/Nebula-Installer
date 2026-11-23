// Command nebula-brandicon proves that a built Windows executable really carries
// the Nebula icon in its PE resources.
//
// The icon itself is produced from the project's own PNG by cmd/nebula-icon;
// this command is the check that the build embedded it, because a Wails
// application without resources silently falls back to the framework's icon and
// looks like somebody else's program in Explorer.
//
//	go run ./cmd/nebula-brandicon -verify-pe build/bin/NebulaInstaller.exe
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/nebula-client/installer/internal/brandicon"
)

func main() {
	verify := flag.String("verify-pe", "", "the Windows executable to inspect")
	flag.Parse()

	if *verify == "" {
		fmt.Fprintln(os.Stderr, "nebula-brandicon: pass -verify-pe <NebulaInstaller.exe>")
		os.Exit(2)
	}

	icons, err := brandicon.InspectPEIcon(*verify)
	if err != nil {
		fail("%s: %v", *verify, err)
	}
	if !icons.HasIcon() {
		fail("%s carries no icon resources (groups=%d, images=%d)", *verify, icons.Groups, icons.Images)
	}
	fmt.Printf("%s carries the Nebula icon: %d icon group(s), %d image(s)\n",
		*verify, icons.Groups, icons.Images)
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "nebula-brandicon: "+format+"\n", args...)
	os.Exit(1)
}
