//go:build !linux || android

package core

import "os"

const guardedCreateSupported = false

func openGuardedCreateDir(string) (*os.File, error)      { return nil, os.ErrInvalid }
func guardedCreateAbsent(*os.File, string) bool          { return false }
func stageGuardedCreate(*os.File) (*os.File, error)      { return nil, os.ErrInvalid }
func linkGuardedCreate(*os.File, *os.File, string) error { return os.ErrInvalid }
