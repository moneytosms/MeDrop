//go:build !unix

package core

import "errors"

func systemFreeSpace(string) (uint64, error) {
	return 0, errors.New("free space check unavailable")
}
