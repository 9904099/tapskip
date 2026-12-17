package main

import (
	"embed"
	"io/fs"
	"log"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"tapskip.local/client/internal/lab"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	web, err := fs.Sub(assets, "frontend/dist")
	if err != nil {
		log.Fatal(err)
	}
	err = wails.Run(&options.App{
		Title: "TapSkip · 双向协助演练", Width: 1180, Height: 800, MinWidth: 740, MinHeight: 560,
		AssetServer:      &assetserver.Options{Assets: web},
		BackgroundColour: options.NewRGB(246, 248, 251),
		Bind:             []interface{}{lab.New()},
	})
	if err != nil {
		log.Fatal(err)
	}
}
