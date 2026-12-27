//go:build !linux && !darwin

package core

import "os"

func syncTogether(files []*os.File) error { return syncEach(files, (*os.File).Sync) }

func startFlush(*os.File, int64, int64) {}
