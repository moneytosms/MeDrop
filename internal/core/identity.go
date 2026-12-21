package core

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zalando/go-keyring"
)

// Identity files:
//
//	identity.crt  public certificate record (0600), non-secret
//	identity.key  private key fallback (0600 on Unix, user-scoped DPAPI on Windows)
//	identity.pem  legacy combined cert+key file, migrated into the OS keychain
//
// The private key is stored in the OS keychain where available. The keychain
// service is fixed and the account is derived from the certificate SHA-256
// fingerprint, so a certificate can only ever be unlocked with its own key.
const (
	identityKeychainService = "device-share.identity"
	identityCertFile        = "identity.crt"
	identityKeyFile         = "identity.key"
	identityLegacyFile      = "identity.pem"
	identityBackendEnv      = "DEVICE_SHARE_IDENTITY_BACKEND"
)

var (
	errKeyNotFound          = errors.New("identity key not found in keychain")
	errKeychainUnavailable  = errors.New("OS keychain unavailable")
	errLegacyIdentityAbsent = errors.New("legacy identity absent")
)

// keychainBackend is injectable so unit tests never touch the real user
// keychain. The production implementation wraps github.com/zalando/go-keyring.
type keychainBackend interface {
	Get(service, account string) (string, error)
	Set(service, account, secret string) error
	Delete(service, account string) error
}

type osKeychain struct{}

func (osKeychain) Get(service, account string) (string, error) {
	value, err := keyring.Get(service, account)
	if err == nil {
		return value, nil
	}
	if errors.Is(err, keyring.ErrNotFound) {
		return "", errKeyNotFound
	}
	return "", fmt.Errorf("%w: %v", errKeychainUnavailable, err)
}

func (osKeychain) Set(service, account, secret string) error {
	if err := keyring.Set(service, account, secret); err != nil {
		return fmt.Errorf("%w: %v", errKeychainUnavailable, err)
	}
	return nil
}

func (osKeychain) Delete(service, account string) error {
	err := keyring.Delete(service, account)
	if err == nil {
		return nil
	}
	if errors.Is(err, keyring.ErrNotFound) {
		return errKeyNotFound
	}
	return fmt.Errorf("%w: %v", errKeychainUnavailable, err)
}

// defaultIdentityBackend returns nil for the documented protected file
// fallback. Setting DEVICE_SHARE_IDENTITY_BACKEND=file forces the fallback.
// Go test binaries also default to the fallback so tests never touch a real
// user keychain; package tests inject an in-memory backend where needed.
func defaultIdentityBackend() (keychainBackend, error) {
	switch strings.TrimSpace(os.Getenv(identityBackendEnv)) {
	case "", "auto":
		if testing.Testing() {
			return nil, nil
		}
		return osKeychain{}, nil
	case "file":
		return nil, nil
	default:
		return nil, fmt.Errorf("invalid %s value: use auto or file", identityBackendEnv)
	}
}

func identity(dir string) (tls.Certificate, error) {
	backend, err := defaultIdentityBackend()
	if err != nil {
		return tls.Certificate{}, err
	}
	return loadIdentity(dir, backend)
}

func keychainAccount(fp string) string { return "ed25519-" + fp }

func encodeKeySecret(keyPEM []byte) string {
	return base64.StdEncoding.EncodeToString(keyPEM)
}

func keychainSet(kc keychainBackend, fp string, keyPEM []byte) error {
	block, _ := pem.Decode(keyPEM)
	if block == nil || block.Type != "PRIVATE KEY" || len(keyPEM) > 16<<10 {
		return errors.New("invalid private key record")
	}
	return kc.Set(identityKeychainService, keychainAccount(fp), encodeKeySecret(keyPEM))
}

func keychainGet(kc keychainBackend, fp string) ([]byte, error) {
	secret, err := kc.Get(identityKeychainService, keychainAccount(fp))
	if err != nil {
		return nil, err
	}
	if len(secret) == 0 || len(secret) > 32<<10 {
		return nil, errors.New("stored identity key has invalid length")
	}
	raw, err := base64.StdEncoding.DecodeString(secret)
	if err != nil || len(raw) == 0 || len(raw) > 16<<10 {
		return nil, errors.New("stored identity key is corrupt")
	}
	return raw, nil
}

func parseIdentityPair(certPEM, keyPEM []byte) (tls.Certificate, error) {
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return tls.Certificate{}, err
	}
	if len(pair.Certificate) != 1 {
		return tls.Certificate{}, errors.New("exactly one identity certificate required")
	}
	priv, ok := pair.PrivateKey.(ed25519.PrivateKey)
	if !ok || len(priv) != ed25519.PrivateKeySize {
		return tls.Certificate{}, errors.New("identity key is not Ed25519")
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return tls.Certificate{}, err
	}
	pub, ok := leaf.PublicKey.(ed25519.PublicKey)
	if !ok || !bytes.Equal(pub, priv.Public().(ed25519.PublicKey)) {
		return tls.Certificate{}, errors.New("identity key does not match certificate")
	}
	return pair, nil
}

func readIdentityCert(dir string) (certPEM []byte, fp string, ok bool, err error) {
	raw, err := os.ReadFile(filepath.Join(dir, identityCertFile))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, "", false, nil
		}
		return nil, "", false, err
	}
	block, rest := pem.Decode(raw)
	if block == nil || block.Type != "CERTIFICATE" || len(bytes.TrimSpace(rest)) != 0 {
		return nil, "", false, errors.New("identity certificate record is invalid")
	}
	certPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: block.Bytes})
	return certPEM, fingerprint(block.Bytes), true, nil
}

func splitLegacyIdentity(raw []byte) (certPEM, keyPEM []byte, err error) {
	rest := raw
	for len(bytes.TrimSpace(rest)) > 0 {
		block, next := pem.Decode(rest)
		if block == nil {
			return nil, nil, errors.New("invalid PEM data")
		}
		switch block.Type {
		case "CERTIFICATE":
			if certPEM != nil {
				return nil, nil, errors.New("multiple certificates in identity file")
			}
			certPEM = pem.EncodeToMemory(block)
		case "PRIVATE KEY":
			if keyPEM != nil {
				return nil, nil, errors.New("multiple keys in identity file")
			}
			keyPEM = pem.EncodeToMemory(block)
		default:
			return nil, nil, errors.New("unexpected PEM block in identity file")
		}
		rest = next
	}
	if certPEM == nil || keyPEM == nil {
		return nil, nil, errors.New("identity file must contain one certificate and one key")
	}
	return certPEM, keyPEM, nil
}

func readLegacyIdentity(dir string) (certPEM, keyPEM []byte, ok bool, err error) {
	raw, err := os.ReadFile(filepath.Join(dir, identityLegacyFile))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil, false, nil
		}
		return nil, nil, false, err
	}
	certPEM, keyPEM, err = splitLegacyIdentity(raw)
	if err != nil {
		return nil, nil, false, fmt.Errorf("legacy identity.pem is invalid: %w", err)
	}
	// Validate the pair before considering it migratable.
	if _, err = parseIdentityPair(certPEM, keyPEM); err != nil {
		return nil, nil, false, fmt.Errorf("legacy identity.pem is invalid: %w", err)
	}
	return certPEM, keyPEM, true, nil
}

func writeIdentityFile(dir, name string, data []byte) error {
	path := filepath.Join(dir, name)
	if err := atomic(path, data); err != nil {
		return err
	}
	return os.Chmod(path, 0600)
}

// migrateLegacyKey tries to move keyPEM into the keychain for fp. It only
// removes the legacy secret after a verified keychain write and successful
// certificate record update. On any failure the legacy file is left intact.
func migrateLegacyKey(dir string, kc keychainBackend, fp string, certPEM, keyPEM []byte) bool {
	if kc == nil {
		return false
	}
	if err := keychainSet(kc, fp, keyPEM); err != nil {
		return false
	}
	got, err := keychainGet(kc, fp)
	if err != nil || !bytes.Equal(got, keyPEM) {
		_ = kc.Delete(identityKeychainService, keychainAccount(fp))
		return false
	}
	if !bytes.Equal(certPEM, mustReadIdentityCert(dir)) {
		if err := writeIdentityFile(dir, identityCertFile, certPEM); err != nil {
			_ = kc.Delete(identityKeychainService, keychainAccount(fp))
			return false
		}
	}
	if err := os.Remove(filepath.Join(dir, identityLegacyFile)); err != nil && !os.IsNotExist(err) {
		// The keychain is now authoritative; leaving the stale file is safe
		// because keychain lookup succeeds on the next run.
	}
	return true
}

func mustReadIdentityCert(dir string) []byte {
	certPEM, _, ok, err := readIdentityCert(dir)
	if err != nil || !ok {
		return nil
	}
	return certPEM
}

func loadIdentity(dir string, kc keychainBackend) (tls.Certificate, error) {
	certPEM, fp, hasCert, err := readIdentityCert(dir)
	if err != nil {
		return tls.Certificate{}, err
	}
	if hasCert {
		cert, err := loadExistingIdentityKey(dir, certPEM, fp, kc)
		if err != nil {
			return tls.Certificate{}, err
		}
		if legacyCert, _, legacy, _ := readLegacyIdentity(dir); legacy {
			if protectFallbackIdentity {
				block, _ := pem.Decode(legacyCert)
				// A completed DPAPI write may have been interrupted before
				// unlinking the matching legacy file.
				if block != nil && fingerprint(block.Bytes) == fp {
					if err := removeLegacyFallback(dir); err != nil {
						return tls.Certificate{}, err
					}
				}
			} else if kc != nil {
				if _, gerr := keychainGet(kc, fp); gerr == nil {
					_ = os.Remove(filepath.Join(dir, identityLegacyFile))
				}
			}
		}
		return cert, nil
	}
	legacyCert, legacyKey, hasLegacy, err := readLegacyIdentity(dir)
	if err != nil {
		return tls.Certificate{}, err
	}
	if hasLegacy {
		cert, err := parseIdentityPair(legacyCert, legacyKey)
		if err != nil {
			return tls.Certificate{}, fmt.Errorf("legacy identity.pem is invalid: %w", err)
		}
		legacyFP := fingerprint(cert.Certificate[0])
		if migrateLegacyKey(dir, kc, legacyFP, legacyCert, legacyKey) {
			return cert, nil
		}
		if protectFallbackIdentity {
			if err := migrateLegacyFallback(dir, legacyCert, legacyKey); err != nil {
				return tls.Certificate{}, err
			}
		}
		return cert, nil
	}
	return generateIdentity(dir, kc)
}

func loadExistingIdentityKey(dir string, certPEM []byte, fp string, kc keychainBackend) (tls.Certificate, error) {
	var keychainErr error
	if kc != nil {
		keyPEM, err := keychainGet(kc, fp)
		if err == nil {
			cert, perr := parseIdentityPair(certPEM, keyPEM)
			if perr != nil {
				return tls.Certificate{}, fmt.Errorf("stored identity key does not match certificate %s: %w", fp, perr)
			}
			return cert, nil
		}
		if !errors.Is(err, errKeyNotFound) {
			keychainErr = err
		}
	}
	// Headless fallback: platform-protected key file.
	if keyPEM, upgrade, err := readFallbackKey(dir); err == nil {
		cert, perr := parseIdentityPair(certPEM, keyPEM)
		if perr != nil {
			return tls.Certificate{}, fmt.Errorf("fallback identity key does not match certificate %s: %w", fp, perr)
		}
		if upgrade {
			if err := writeFallbackKey(dir, keyPEM); err != nil {
				return tls.Certificate{}, err
			}
		}
		if kc != nil {
			if err := keychainSet(kc, fp, keyPEM); err == nil {
				if got, gerr := keychainGet(kc, fp); gerr == nil && bytes.Equal(got, keyPEM) {
					// Best-effort cleanup after verified migration.
					_ = os.Remove(filepath.Join(dir, identityKeyFile))
				} else {
					_ = kc.Delete(identityKeychainService, keychainAccount(fp))
				}
			}
		}
		return cert, nil
	} else if !os.IsNotExist(err) {
		return tls.Certificate{}, err
	}
	// A migration may have been interrupted after writing identity.crt.
	legacyCert, legacyKey, hasLegacy, err := readLegacyIdentity(dir)
	if err != nil {
		return tls.Certificate{}, err
	}
	if hasLegacy {
		cert, perr := parseIdentityPair(legacyCert, legacyKey)
		if perr != nil {
			return tls.Certificate{}, fmt.Errorf("legacy identity.pem is invalid: %w", perr)
		}
		if fingerprint(cert.Certificate[0]) != fp {
			return tls.Certificate{}, errors.New("legacy identity.pem does not match certificate record")
		}
		if migrateLegacyKey(dir, kc, fp, certPEM, legacyKey) {
			return cert, nil
		}
		if protectFallbackIdentity {
			if err := migrateLegacyFallback(dir, certPEM, legacyKey); err != nil {
				return tls.Certificate{}, err
			}
		}
		return cert, nil
	}
	if keychainErr != nil {
		return tls.Certificate{}, fmt.Errorf("identity key unavailable: %w; existing certificate %s cannot be unlocked and will not be regenerated", keychainErr, fp)
	}
	return tls.Certificate{}, fmt.Errorf("identity key missing for existing certificate %s; refusing to generate a new identity", fp)
}

func generateIdentity(dir string, kc keychainBackend) (tls.Certificate, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return tls.Certificate{}, err
	}
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "Device Share Peer"},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.AddDate(10, 0, 0),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, pub, priv)
	if err != nil {
		return tls.Certificate{}, err
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return tls.Certificate{}, err
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8})
	cert, err := parseIdentityPair(certPEM, keyPEM)
	if err != nil {
		return tls.Certificate{}, err
	}
	fp := fingerprint(cert.Certificate[0])
	if kc != nil {
		if err := keychainSet(kc, fp, keyPEM); err == nil {
			if got, gerr := keychainGet(kc, fp); gerr == nil && bytes.Equal(got, keyPEM) {
				if err := writeIdentityFile(dir, identityCertFile, certPEM); err == nil {
					return cert, nil
				}
			}
			_ = kc.Delete(identityKeychainService, keychainAccount(fp))
		}
	}
	// Headless / keychain-unavailable fallback uses the platform policy.
	if err := writeFallbackKey(dir, keyPEM); err != nil {
		return tls.Certificate{}, err
	}
	if err := writeIdentityFile(dir, identityCertFile, certPEM); err != nil {
		_ = os.Remove(filepath.Join(dir, identityKeyFile))
		return tls.Certificate{}, err
	}
	return cert, nil
}
