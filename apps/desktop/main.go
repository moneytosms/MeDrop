package main

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/linux"
	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

//go:embed all:frontend/dist
var assets embed.FS

//go:embed build/appicon.png
var appIcon []byte

func main() {
	state := flag.String("state", defaultState(), "daemon state directory")
	quick := flag.Bool("quick-share", false, "open a compact window with the device filter focused")
	openInbox := flag.Bool("open-inbox", false, "open the desktop Inbox view")
	trayStatus := flag.Bool("tray-status", false, "return a minimal authenticated local tray status as JSON; no GUI")
	trayPause := flag.Bool("tray-pause", false, "pause the exact explicitly reviewed automatic target; no GUI")
	trayPin := flag.String("tray-pin", "", "exact target fingerprint from tray status")
	trayRevision := flag.String("tray-revision", "", "exact reviewed policy revision from tray status")
	selection := flag.Bool("share-selection", false, "open a local file/folder draft from positional paths after --; never sends automatically")
	daemon := flag.String("daemon", "", "absolute path to an explicitly trusted standalone daemon; never auto-starts")
	flag.Parse()
	if *trayStatus || *trayPause {
		if *trayStatus && *trayPause || *quick || *selection || *openInbox || *daemon != "" || len(flag.Args()) != 0 || !filepath.IsAbs(*state) {
			log.Fatal("invalid tray control invocation")
		}
		local := &App{state: *state}
		if *trayStatus {
			if *trayPin != "" || *trayRevision != "" {
				log.Fatal("status does not accept a target")
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := json.NewEncoder(os.Stdout).Encode(local.traySnapshot(ctx, time.Now())); err != nil {
				log.Fatal("could not return tray status")
			}
			return
		}
		receipt, err := local.pauseTrayTarget(*trayPin, *trayRevision)
		if err != nil || receipt.State != "paused" {
			log.Fatal("tray pause not confirmed; refresh and review again")
		}
		if err := json.NewEncoder(os.Stdout).Encode(receipt); err != nil {
			log.Fatal("could not return tray pause receipt")
		}
		return
	}
	if *trayPin != "" || *trayRevision != "" || *openInbox && (*quick || *selection) {
		log.Fatal("invalid desktop launch options")
	}
	paths, err := parseShareSelection(*selection, flag.Args())
	if err != nil {
		log.Fatal(err)
	}
	daemonPath := *daemon
	if daemonPath == "" {
		if self, err := os.Executable(); err == nil {
			daemonPath = bundledDaemonPath(self, runtime.GOOS)
		}
	}
	app := &App{state: *state, quick: *quick || *selection, daemon: daemonPath, startupPaths: paths, openInbox: *openInbox}
	width, height := 980, 700
	if app.quick {
		width, height = 650, 560
	}
	if err := wails.Run(&options.App{
		Title: "MeDrop", Width: width, Height: height, MinWidth: 620, MinHeight: 490,
		AssetServer: &assetserver.Options{Assets: assets},
		Linux:       &linux.Options{Icon: appIcon, WebviewGpuPolicy: linux.WebviewGpuPolicyNever},
		OnStartup:   app.startup, OnShutdown: func(_ context.Context) { app.stopNativeQR() }, Bind: []interface{}{app},
		SingleInstanceLock: &options.SingleInstanceLock{UniqueId: shareMenuInstanceID(*state), OnSecondInstanceLaunch: app.secondInstanceLaunch},
		DragAndDrop:        &options.DragAndDrop{EnableFileDrop: true, DisableWebViewDrop: true},
	}); err != nil {
		log.Fatal(err)
	}
}

func parseSecondInstanceSelection(args []string) ([]string, error) {
	fs := flag.NewFlagSet("medrop-second-instance", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	selection := fs.Bool("share-selection", false, "")
	state := fs.String("state", defaultState(), "")
	quick := fs.Bool("quick-share", false, "")
	inbox := fs.Bool("open-inbox", false, "")
	daemon := fs.String("daemon", "", "")
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	if *quick || *inbox || *daemon != "" || !filepath.IsAbs(*state) {
		return nil, errors.New("invalid second desktop launch options")
	}
	return parseShareSelection(*selection, fs.Args())
}

func (a *App) secondInstanceLaunch(data options.SecondInstanceData) {
	if a.ctx == nil {
		return
	}
	wailsruntime.WindowUnminimise(a.ctx)
	wailsruntime.Show(a.ctx)
	paths, err := parseSecondInstanceSelection(data.Args)
	if err != nil || len(paths) == 0 {
		return
	}
	wailsruntime.EventsEmit(a.ctx, "share-selection", paths)
}
