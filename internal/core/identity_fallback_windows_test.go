package core

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func assertProtectedFallbackFile(t *testing.T, dir string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, identityKeyFile))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(raw, []byte(fallbackWindowsPrefix)) || bytes.Contains(raw, []byte("-----BEGIN PRIVATE KEY-----")) {
		t.Fatal("fallback key is not protected at rest")
	}
}

func TestWindowsFallbackProtectsNewAndLegacySplitKeys(t *testing.T) {
	dir := t.TempDir()
	first, err := loadIdentity(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	pin := fingerprint(first.Certificate[0])
	assertProtectedFallbackFile(t, dir)

	plain, upgrade, err := readFallbackKey(dir)
	if err != nil || upgrade {
		t.Fatalf("could not read protected fallback: %v", err)
	}
	defer clear(plain)
	// Simulate a pre-DPAPI split file in this disposable fixture.
	if err := writeIdentityFile(dir, identityKeyFile, plain); err != nil {
		t.Fatal(err)
	}
	got, err := loadIdentity(dir, nil)
	if err != nil || fingerprint(got.Certificate[0]) != pin {
		t.Fatalf("plaintext key upgrade changed the identity: %v", err)
	}
	assertProtectedFallbackFile(t, dir)

	if err := writeIdentityFile(dir, identityKeyFile, []byte(fallbackWindowsPrefix+"invalid")); err != nil {
		t.Fatal(err)
	}
	if _, err := loadIdentity(dir, nil); err == nil {
		t.Fatal("corrupt protected key was accepted or replaced")
	}
	raw, err := os.ReadFile(filepath.Join(dir, identityKeyFile))
	if err != nil || string(raw) != fallbackWindowsPrefix+"invalid" {
		t.Fatal("corrupt key was unexpectedly overwritten")
	}
}

func TestWindowsCombinedLegacyFallbackMigration(t *testing.T) {
	dir := t.TempDir()
	source := t.TempDir()
	first, err := loadIdentity(source, nil)
	if err != nil {
		t.Fatal(err)
	}
	plain, _, err := readFallbackKey(source)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(plain)
	cert, err := os.ReadFile(filepath.Join(source, identityCertFile))
	if err != nil {
		t.Fatal(err)
	}
	if err := writeIdentityFile(dir, identityLegacyFile, append(bytes.Clone(cert), plain...)); err != nil {
		t.Fatal(err)
	}
	got, err := loadIdentity(dir, nil)
	if err != nil || fingerprint(got.Certificate[0]) != fingerprint(first.Certificate[0]) {
		t.Fatalf("combined file migration changed the identity: %v", err)
	}
	assertProtectedFallbackFile(t, dir)
	if _, err := os.Stat(filepath.Join(dir, identityLegacyFile)); !os.IsNotExist(err) {
		t.Fatalf("matching legacy plaintext was not removed: %v", err)
	}
}
