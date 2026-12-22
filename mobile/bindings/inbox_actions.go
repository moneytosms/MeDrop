package bindings

import "deviceshare/internal/client"

// DismissInbox hides exactly the reviewed receipt, retaining its saved bytes
// and completed-transfer history. The shared client verifies the receipt.
func (s *Session) DismissInbox(key, digest string) (bool, error) {
	if err := client.DismissInbox(s.ctx, s.state, key, digest); err != nil {
		return false, err
	}
	return true, nil
}

// ForwardInbox queues a new verified managed-inbox snapshot against the exact
// selected recipient pin. The caller receives a durable queue ID, not a
// delivery receipt. No client-supplied filesystem path is accepted.
func (s *Session) ForwardInbox(key, digest, peer, pin string) (string, error) {
	return client.ForwardInbox(s.ctx, s.state, key, digest, peer, pin)
}
