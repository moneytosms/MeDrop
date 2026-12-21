package core

import (
	"errors"
	"io"
	"os"
	"path/filepath"
)

const (
	maxFallbackPEM  = 16 << 10
	maxFallbackFile = 64 << 10
)

func readFallbackKey(dir string) ([]byte, bool, error) {
	f, err := os.Open(filepath.Join(dir, identityKeyFile))
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxFallbackFile+1))
	if err != nil {
		return nil, false, err
	}
	if len(raw) == 0 || len(raw) > maxFallbackFile {
		return nil, false, errors.New("invalid fallback identity record size")
	}
	return decodeFallbackKey(raw)
}

func writeFallbackKey(dir string, keyPEM []byte) error {
	raw, err := encodeFallbackKey(keyPEM)
	if err != nil {
		return err
	}
	return writeIdentityFile(dir, identityKeyFile, raw)
}

// On Windows, if the keychain cannot accept a legacy key, migrate it to the
// protected fallback. Write the certificate only after the protected key is
// durable, and remove the old PEM only after both records exist.
func migrateLegacyFallback(dir string, certPEM, keyPEM []byte) error {
	if err := writeFallbackKey(dir, keyPEM); err != nil {
		return err
	}
	if err := writeIdentityFile(dir, identityCertFile, certPEM); err != nil {
		return err
	}
	return removeLegacyFallback(dir)
}

func removeLegacyFallback(dir string) error {
	err := os.Remove(filepath.Join(dir, identityLegacyFile))
	if err != nil && !os.IsNotExist(err) {
		return errors.New("could not remove the migrated plaintext identity.pem")
	}
	return nil
}
