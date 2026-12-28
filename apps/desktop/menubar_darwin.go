//go:build darwin

package main

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Cocoa
#include <stdbool.h>
void installMenuBar(bool background);
void setMenuBarEnabled(bool on);
void revealFromMenuBar(void);
*/
import "C"

var menuBarApp *App

func (a *App) installMenuBar() {
	menuBarApp = a
	C.installMenuBar(C.bool(a.startHidden))
}

// SetMenuBar says whether closing the window leaves the Dock for the menu bar.
func (a *App) SetMenuBar(on bool) { C.setMenuBarEnabled(C.bool(on)) }

func (a *App) CanUseMenuBar() bool { return true }

func revealWindow() { C.revealFromMenuBar() }

// Both arrive on the main thread, which the window calls behind them need.

//export menuBarConcealed
func menuBarConcealed() {
	if a := menuBarApp; a != nil && a.background != nil {
		go a.closeWindow()
	}
}

//export menuBarRevealed
func menuBarRevealed() {
	if a := menuBarApp; a != nil && a.background != nil {
		go a.windowShown()
	}
}
