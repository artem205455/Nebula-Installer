// Command nebula-brandicon turns the project's own mark into the Windows icon
// the installer carries, and checks that a built executable really has one.
//
// It exists because a Wails application without resources falls back to the
// framework's own icon: the window shows the mark, Explorer and the taskbar show
// something else. The icon is generated at build time from frontend/dist/logo.svg,
// so it is always the same artwork as the window, and -verify-pe reads the built
// executable's resource directory to prove the icon is inside the file.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/nebula-client/installer/internal/brandicon"
)

func main() {
	svgPath := flag.String("svg", "frontend/dist/logo.svg", "the mark to rasterise")
	outDir := flag.String("out-dir", "build", "where appicon.png and windows/icon.ico are written")
	verify := flag.String("verify-pe", "", "only check that this Windows executable carries icon resources")
	flag.Parse()

	if *verify != "" {
		verifyIcon(*verify)
		return
	}

	art, err := brandicon.LoadSVG(*svgPath)
	if err != nil {
		fail("read %s: %v", *svgPath, err)
	}
	pngData, err := art.EncodePNG(512)
	if err != nil {
		fail("encode the application icon: %v", err)
	}
	icoData, err := art.EncodeICO(brandicon.Sizes)
	if err != nil {
		fail("encode the Windows icon: %v", err)
	}

	windowsDir := filepath.Join(*outDir, "windows")
	if err := os.MkdirAll(windowsDir, 0o755); err != nil {
		fail("create %s: %v", windowsDir, err)
	}
	pngPath := filepath.Join(*outDir, "appicon.png")
	if err := os.WriteFile(pngPath, pngData, 0o644); err != nil {
		fail("write %s: %v", pngPath, err)
	}
	icoPath := filepath.Join(windowsDir, "icon.ico")
	if err := os.WriteFile(icoPath, icoData, 0o644); err != nil {
		fail("write %s: %v", icoPath, err)
	}

	sizes := ""
	for i, s := range brandicon.Sizes {
		if i > 0 {
			sizes += ", "
		}
		sizes += fmt.Sprintf("%d", s)
	}
	fmt.Printf("wrote %s (%d bytes, 512 px) and %s (%d bytes, %s px)\n",
		pngPath, len(pngData), icoPath, len(icoData), sizes)
}

// verifyIcon fails the build when the executable carries no icon resources.
func verifyIcon(path string) {
	icons, err := brandicon.InspectPEIcon(path)
	if err != nil {
		fail("%s: %v", path, err)
	}
	if !icons.HasIcon() {
		fail("%s carries no icon resources (groups=%d, images=%d)", path, icons.Groups, icons.Images)
	}
	fmt.Printf("%s carries the Nebula icon: %d icon group(s), %d image(s)\n",
		path, icons.Groups, icons.Images)
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "nebula-brandicon: "+format+"\n", args...)
	os.Exit(1)
}
