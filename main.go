// Command NebulaInstaller is the Nebula Client installer: a small Wails
// application that verifies a signed release manifest, downloads the package,
// checks its SHA-256, unpacks it safely and puts a shortcut on the desktop.
package main

import (
	"embed"
	"log"
	"os"

	"github.com/nebula-client/installer/internal/config"
 feat/cosmetics-profile-route
	"github.com/nebula-client/installer/internal/netroute"

	"github.com/nebula-client/installer/internal/platform"
 main
	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
)

// The frontend is hand written HTML/CSS/JS with no build step, so `wails build`
// only has to embed it. Keeping a bundler out of an installer keeps the build
// reproducible and the binary small.
//
//go:embed all:frontend/dist
var assets embed.FS

func main() {
	// A hand-built 32-bit binary would otherwise start and fail deep inside an
	// install. The shipped build is windows/amd64, which Windows already refuses
	// on 32-bit-only systems; this is the safety net for local builds.
	if err := platform.Supported(); err != nil {
		log.Fatalf("nebula installer: %v", err)
	}

	// Windows starts the same executable from the Apps & features entry; there
	// is no second uninstaller binary to ship, and no window to open.
	if len(os.Args) > 1 && os.Args[1] == config.UninstallFlag {
		os.Exit(runUninstallMode(os.Args[2:]))
	}

	app := NewApp()

	// One route for every request this process makes. A mode that is not one of
	// the three stops the start instead of quietly becoming direct: a typo in a
	// service file must be visible before a package is fetched over it.
	rule, err := netroute.FromEnv(os.Getenv)
	if err != nil {
		log.Fatalf("nebula installer: %v", err)
	}
	netroute.SetRule(rule)
	log.Printf("nebula installer: network route %s", rule.Mode())

	err = wails.Run(&options.App{
		Title:            config.ProductName,
		Width:            config.WindowWidth,
		Height:           config.WindowHeight,
		MinWidth:         config.WindowWidth,
		MinHeight:        config.WindowHeight,
		MaxWidth:         config.WindowWidth,
		MaxHeight:        config.WindowHeight,
		DisableResize:    true,
		Frameless:        true,
		// #0A0E16 — the site's background, so the frameless window edge matches
		// the page the webview paints.
		BackgroundColour: &options.RGBA{R: 10, G: 14, B: 22, A: 255},
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		OnStartup:  app.startup,
		OnShutdown: app.shutdown,
		Bind: []interface{}{
			app,
		},
	})
	if err != nil {
		log.Fatalf("nebula installer: %v", err)
	}
}
