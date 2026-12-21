//go:build !windows

package core

const protectFallbackIdentity = false

func encodeFallbackKey(raw []byte) ([]byte, error)       { return raw, nil }
func decodeFallbackKey(raw []byte) ([]byte, bool, error) { return raw, false, nil }
