//go:build !linux

package main

import (
	"context"
	"errors"
)

func nativeQRAvailable() bool { return false }
func runNativeCamera(context.Context) (string, error) {
	return "", errors.New("native scanner unavailable")
}
