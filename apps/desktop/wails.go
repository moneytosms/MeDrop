package main

import (
	"context"
	"path/filepath"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

func (a *App) startup(ctx context.Context) { a.ctx = ctx }
func (a *App) ChooseFiles() ([]string, error) {
	return runtime.OpenMultipleFilesDialog(a.ctx, runtime.OpenDialogOptions{Title: "Choose files to share"})
}
func (a *App) ChooseFolder() (string, error) {
	return runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: "Choose a folder to share"})
}
func (a *App) PasteClipboard() (string, error) { return runtime.ClipboardGetText(a.ctx) }
func (a *App) CopyText(text string) error {
	a.clip.mu.Lock()
	defer a.clip.mu.Unlock()
	if err := runtime.ClipboardSetText(a.ctx, text); err != nil {
		return err
	}
	if a.clip.peer != "" {
		a.clip.remember(text)
	}
	return nil
}
func (a *App) StartClipboardForwarding(peer, pin string) error {
	baseline, err := a.PasteClipboard()
	if err != nil {
		return err
	}
	return a.clip.start(peer, pin, baseline)
}
func (a *App) PollClipboardForwarding() error {
	return a.forwardClipboard(a.PasteClipboard)
}

// SaveInbox opens a native destination chooser; an existing file is never replaced.
func (a *App) SaveInbox(path string) (bool, error) {
	item, err := a.exportRecord(path)
	if err != nil {
		return false, err
	}
	target, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{Title: "Save received file as", DefaultFilename: filepath.Base(item.Path)})
	if err != nil || target == "" {
		return false, err
	}
	if err := a.exportInbox(item, target); err != nil {
		return false, err
	}
	return true, nil
}
