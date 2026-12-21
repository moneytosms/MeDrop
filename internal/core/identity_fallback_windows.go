//go:build windows

package core

import (
	"bytes"
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

const protectFallbackIdentity = true
const fallbackWindowsPrefix = "DEVICE-SHARE DPAPI 1\n"

func encodeFallbackKey(raw []byte) ([]byte, error) {
	if len(raw) == 0 || len(raw) > maxFallbackPEM {
		return nil, errors.New("invalid identity key size")
	}
	in := windows.DataBlob{Size: uint32(len(raw)), Data: &raw[0]}
	var out windows.DataBlob
	if err := windows.CryptProtectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return nil, errors.New("Windows could not protect the fallback identity; key was not written")
	}
	if out.Data != nil {
		defer windows.LocalFree(windows.Handle(uintptr(unsafe.Pointer(out.Data))))
	}
	if out.Data == nil || out.Size == 0 || out.Size > maxFallbackFile-uint32(len(fallbackWindowsPrefix)) {
		return nil, errors.New("invalid Windows protected identity size")
	}
	return append([]byte(fallbackWindowsPrefix), unsafe.Slice(out.Data, int(out.Size))...), nil
}

func decodeFallbackKey(raw []byte) ([]byte, bool, error) {
	payload, protected := bytes.CutPrefix(raw, []byte(fallbackWindowsPrefix))
	if !protected {
		// Existing PEM is only migrated after confirming it matches the certificate.
		return raw, true, nil
	}
	if len(payload) == 0 || len(raw) > maxFallbackFile {
		return nil, false, errors.New("invalid Windows protected identity size")
	}
	in := windows.DataBlob{Size: uint32(len(payload)), Data: &payload[0]}
	var out windows.DataBlob
	if err := windows.CryptUnprotectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return nil, false, errors.New("Windows could not unlock the existing fallback identity for this user")
	}
	if out.Data != nil {
		defer windows.LocalFree(windows.Handle(uintptr(unsafe.Pointer(out.Data))))
	}
	if out.Data == nil || out.Size == 0 || out.Size > maxFallbackPEM {
		return nil, false, errors.New("invalid Windows unprotected identity size")
	}
	plain := unsafe.Slice(out.Data, int(out.Size))
	defer clear(plain)
	return bytes.Clone(plain), false, nil
}
