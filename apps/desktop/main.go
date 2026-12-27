package main

import (
	"context"
	"embed"
	"encoding/json"
	"flag"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/linux"
	"github.com/wailsapp/wails/v2/pkg/options/mac"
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
	app.background = newRequestWatcher(app)
	app.fileOpens = newFileOpenCollector(fileOpenBatchDelay, app.deliverFileOpens)
	app.startSharedClipboard()
	width, height := 980, 700
	if app.quick {
		width, height = 650, 560
	}
	if err := wails.Run(&options.App{
		Title: "MeDrop", Width: width, Height: height, MinWidth: 620, MinHeight: 490,
		HideWindowOnClose: runtime.GOOS == "darwin",
		OnBeforeClose:     app.beforeClose,
		AssetServer:       &assetserver.Options{Assets: assets},
		Linux:             &linux.Options{Icon: appIcon, WebviewGpuPolicy: linux.WebviewGpuPolicyNever},
		Mac:               &mac.Options{OnFileOpen: app.handleFileOpen},
		OnStartup:         app.startup, OnShutdown: func(ctx context.Context) {
			app.fileOpens.stop()
			app.background.stop()
			if stopEngineOnExit(app.startedEngine.Load(), app.quitRequested.Load(), runtime.GOOS) {
				stop, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				_ = app.request(stop, http.MethodPost, "stop", map[string]string{}, nil)
				cancel()
			}
			app.stopNativeQR()
			wailsruntime.CleanupNotifications(ctx)
		}, Bind: []interface{}{app},
		SingleInstanceLock: &options.SingleInstanceLock{UniqueId: shareMenuInstanceID(*state), OnSecondInstanceLaunch: app.secondInstanceLaunch},
		DragAndDrop:        &options.DragAndDrop{EnableFileDrop: true, DisableWebViewDrop: true},
	}); err != nil {
		log.Fatal(err)
	}
}

func (a *App) beforeClose(ctx context.Context) bool {
	if runtime.GOOS == "darwin" || a.quitRequested.Load() {
		return false
	}
	var view backgroundHome
	raw, err := a.fetchHome(ctx, "", true)
	if err != nil || json.Unmarshal(raw, &view) != nil {
		return false
	}
	if !hideOnClose(false, true, view.canArrive()) {
		return false
	}
	a.closeWindow()
	wailsruntime.WindowHide(ctx)
	return true
}

func (a *App) Quit() {
	a.quitRequested.Store(true)
	wailsruntime.Quit(a.ctx)
}

func (a *App) CanQuit() bool { return runtime.GOOS == "windows" || runtime.GOOS == "linux" }

func (a *App) secondInstanceLaunch(data options.SecondInstanceData) {
	if a.ctx == nil {
		return
	}
	a.windowShown()
	wailsruntime.WindowUnminimise(a.ctx)
	wailsruntime.Show(a.ctx)
	paths, err := parseSecondInstanceSelection(data.Args)
	if err != nil || len(paths) == 0 {
		return
	}
	wailsruntime.EventsEmit(a.ctx, "share-selection", paths)
}

func (a *App) handleFileOpen(filePath string) {
	if a.fileOpens != nil {
		a.fileOpens.add(filePath)
	}
}

func (a *App) deliverFileOpens(ctx context.Context, paths []string) {
	a.fileOpenMu.Lock()
	if !a.initialSelectionRead {
		a.startupPaths = appendUniquePaths(a.startupPaths, paths)
		a.fileOpenMu.Unlock()
		return
	}
	a.fileOpenMu.Unlock()
	if ctx == nil {
		return
	}
	a.windowShown()
	wailsruntime.WindowUnminimise(ctx)
	wailsruntime.Show(ctx)
	wailsruntime.EventsEmit(ctx, "share-selection", paths)
}
