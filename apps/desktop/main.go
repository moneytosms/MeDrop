package main

import (
	"context"
	"embed"
	"flag"
	"log"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	state := flag.String("state", defaultState(), "daemon state directory")
	quick := flag.Bool("quick-share", false, "open a compact window with the device filter focused")
	daemon := flag.String("daemon", "", "absolute path to an explicitly trusted standalone daemon; never auto-starts")
	flag.Parse()
	app := &App{state: *state, quick: *quick, daemon: *daemon}
	width, height := 980, 700
	if *quick {
		width, height = 650, 560
	}
	if err := wails.Run(&options.App{
		Title: "Device Share", Width: width, Height: height, MinWidth: 620, MinHeight: 490,
		AssetServer: &assetserver.Options{Assets: assets},
		OnStartup:   app.startup, OnShutdown: func(_ context.Context) { app.stopNativeQR() }, Bind: []interface{}{app},
		DragAndDrop: &options.DragAndDrop{EnableFileDrop: true, DisableWebViewDrop: true},
	}); err != nil {
		log.Fatal(err)
	}
}
