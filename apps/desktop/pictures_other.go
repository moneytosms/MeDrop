//go:build !darwin && !windows && !linux

package main

func init() {
	platformWallpaperPath = func() string { return "" }
}
