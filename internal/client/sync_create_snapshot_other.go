//go:build !linux || android

package client

import "errors"

func FreezeReviewedCreateFile(_, _ string, _ int64) ([]byte, error) {
	return nil, errors.New("reviewed create is not available on this platform")
}

func FreezeReviewedCreateBatch(_ string, _ []string, _ []int64) ([][]byte, error) {
	return nil, errors.New("reviewed create is not available on this platform")
}
