//go:build !darwin

package main

func (a *App) installMenuBar() {}

// SetMenuBar is for macOS. Elsewhere closing already leaves no window behind.
func (a *App) SetMenuBar(bool) {}

func (a *App) CanUseMenuBar() bool { return false }

func revealWindow() {}
