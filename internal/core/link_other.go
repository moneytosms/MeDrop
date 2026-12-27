//go:build !unix

package core

import (
	"errors"
	"os"
)

func linkAcross(*os.Root, string, *os.Root, string) error { return errors.ErrUnsupported }
