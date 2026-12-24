//go:build (!linux || android) && !darwin

package discovery

import (
	"context"
	"errors"
)

func ValidateScopedDiscovery(string, string) error {
	return errors.New("strict daemon-managed discovery is currently supported only on Linux and macOS IPv4; use manual pairing on this platform")
}

func StartScopedDiscovery(context.Context, string, string, string) (*ScopedDiscovery, error) {
	return nil, errors.New("strict daemon-managed discovery is currently supported only on Linux and macOS IPv4; use manual pairing on this platform")
}
