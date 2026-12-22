//go:build (!linux && !darwin) || android || ios

package core

import "os"

const guardedCreateSupported = false

func openGuardedCreateDir(string) (*os.File, error)      { return nil, os.ErrInvalid }
func guardedCreateAbsent(*os.File, string) bool          { return false }
func stageGuardedCreate(*os.File) (*os.File, error)      { return nil, os.ErrInvalid }
func linkGuardedCreate(*os.File, *os.File, string) error { return os.ErrInvalid }

func (d *daemon) validateGuardedCreateRoot(*os.File) error          { return os.ErrInvalid }
func (d *daemon) stageGuardedCreate(dir *os.File) (*os.File, error) { return stageGuardedCreate(dir) }
