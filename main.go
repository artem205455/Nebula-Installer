// Command NebulaInstaller is the Nebula Client installer: a small Wails
// application that verifies a signed release manifest, downloads the package,
// checks its SHA-256, unpacks it safely and puts a shortcut on the desktop.
package main

import (
	"embed"
	"log"

	"github.com/nebula-client/installer/internal/config"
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
	app := NewApp()

	err := wails.Run(&options.App{
		Title:            config.ProductName,
		Width:            config.WindowWidth,
		Height:           config.WindowHeight,
		MinWidth:         config.WindowWidth,
		MinHeight:        config.WindowHeight,
		MaxWidth:         config.WindowWidth,
		MaxHeight:        config.WindowHeight,
		DisableResize:    true,
		Frameless:        true,
		BackgroundColour: &options.RGBA{R: 11, G: 11, B: 16, A: 255},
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
