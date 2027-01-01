package bindings

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"deviceshare/internal/core"
	"deviceshare/internal/routepolicy"
)

const (
	homeLongPollTimeout  = 14 * time.Second
	homeReplyLimit       = 8 << 20
	localNetworksMaxJSON = 64 << 10
)

// SetLocalNetworks supplies host-observed private network addresses for
// ListenAuto on Android, where Go cannot reliably enumerate interfaces.
// Passing an empty string clears the override and restores system enumeration.
// The engine re-validates every candidate so mobile data, public addresses,
// virtual bridges and non-Tailscale VPNs are rejected.
func SetLocalNetworks(jsonList string) error {
	trimmed := strings.TrimSpace(jsonList)
	if trimmed == "" {
		core.SetMobileNetworks(nil)
		return nil
	}
	if len(trimmed) > localNetworksMaxJSON {
		return errors.New("network list too large")
	}
	var list []core.MobileNetwork
	dec := json.NewDecoder(strings.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&list); err != nil {
		return err
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return errors.New("invalid network list")
	}
	if list == nil {
		list = []core.MobileNetwork{}
	}
	core.SetMobileNetworks(list)
	core.NotifyLocalNetworksChanged()
	return nil
}

// BusyHost is told when transfers start and when the last one ends.
type BusyHost interface{ SetBusy(busy bool) }

// SetBusyHost registers the host, or removes it with nil.
func SetBusyHost(host BusyHost) {
	if host == nil {
		core.SetBusyReporter(nil)
		return
	}
	core.SetBusyReporter(host.SetBusy)
}

// NetworkPinner ties an open socket to the Wi-Fi or Ethernet network that the
// address belongs to. The descriptor stays owned by the engine.
type NetworkPinner interface {
	Pin(fd int64, address string)
}

// SetNetworkPinner registers the host, or removes it with nil.
func SetNetworkPinner(host NetworkPinner) {
	if host == nil {
		routepolicy.SetPin(nil)
		return
	}
	routepolicy.SetPin(func(fd uintptr, to netip.Addr) { host.Pin(int64(fd), to.String()) })
}

// SetMulticastAvailable tells the engine whether Android's
// WifiManager.MulticastLock is currently held. Call SetMulticastAvailable(true)
// after acquiring the lock and SetMulticastAvailable(false) before releasing it
// (or when acquiring it fails). The engine keeps working via subnet broadcast,
// unicast replies, and scan fallback when multicast is unavailable.
func SetMulticastAvailable(available bool) {
	core.SetMobileMulticastAvailable(available)
}

// Home returns the /v1/home snapshot as JSON. Passing the previous revision
// long-polls up to 10s until something changes, or until Stop() cancels s.ctx.
func (s *Session) Home(since string) (string, error) {
	return s.home(since, false)
}

// HomeQuiet long-polls /v1/home?background=1 without contacting any other
// device, for background notification watchers.
func (s *Session) HomeQuiet(since string) (string, error) {
	return s.home(since, true)
}

func (s *Session) home(since string, background bool) (string, error) {
	q := url.Values{}
	if background {
		q.Set("background", "1")
	}
	if since != "" {
		q.Set("since", since)
	}
	op := "home"
	if encoded := q.Encode(); encoded != "" {
		op = "home?" + encoded
	}
	data, err := s.callResponse(s.ctx, http.MethodGet, op, "", homeReplyLimit, homeLongPollTimeout)
	return string(data), err
}

// Ended reports whether the daemon goroutine has exited (stopped or failed).
func (s *Session) Ended() bool {
	select {
	case <-s.done:
		return true
	default:
		return false
	}
}

// SetListening toggles the single Receiving switch for ListenAuto.
func (s *Session) SetListening(on bool) (string, error) {
	payload, err := json.Marshal(struct {
		On bool `json:"on"`
	}{On: on})
	if err != nil {
		return "", err
	}
	data, err := s.callResponse(s.ctx, http.MethodPost, "listening", string(payload), homeReplyLimit, 8*time.Second)
	return string(data), err
}

// PairNearbyStart begins pairing with a nearby device address or pairing card.
func (s *Session) PairNearbyStart(name, address, card string) (string, error) {
	payload, err := json.Marshal(struct {
		Name    string `json:"name"`
		Address string `json:"address"`
		Card    string `json:"card"`
	}{Name: name, Address: address, Card: card})
	if err != nil {
		return "", err
	}
	data, err := s.callResponse(s.ctx, http.MethodPost, "pair/nearby/start", string(payload), homeReplyLimit, 8*time.Second)
	return string(data), err
}

// PairNearbyTap begins pairing with a tapped phone. others are the further
// addresses it gave in the same tap, separated by commas.
func (s *Session) PairNearbyTap(card, others string) (string, error) {
	payload, err := json.Marshal(struct {
		Card   string   `json:"card"`
		Others []string `json:"others"`
	}{Card: card, Others: strings.Split(others, ",")})
	if err != nil {
		return "", err
	}
	data, err := s.callResponse(s.ctx, http.MethodPost, "pair/nearby/start", string(payload), homeReplyLimit, 8*time.Second)
	return string(data), err
}

// PairNearbyConfirm records the user's explicit pairing confirmation.
// mode must be "automatic" (My device) or "manual" (Someone else's).
func (s *Session) PairNearbyConfirm(id, mode string) (string, error) {
	if mode != "automatic" && mode != "manual" {
		return "", errors.New("mode must be automatic or manual")
	}
	payload, err := json.Marshal(struct {
		ID   string `json:"id"`
		Mode string `json:"mode"`
	}{ID: id, Mode: mode})
	if err != nil {
		return "", err
	}
	data, err := s.callResponse(s.ctx, http.MethodPost, "pair/nearby/confirm", string(payload), homeReplyLimit, 8*time.Second)
	return string(data), err
}

// PairNearbyCancel cancels or dismisses the active pairing session.
func (s *Session) PairNearbyCancel(id string) (string, error) {
	payload, err := json.Marshal(struct {
		ID string `json:"id"`
	}{ID: id})
	if err != nil {
		return "", err
	}
	data, err := s.callResponse(s.ctx, http.MethodPost, "pair/nearby/cancel", string(payload), homeReplyLimit, 8*time.Second)
	return string(data), err
}

// PairNearbyCard returns the device's pairing card and base64 QR PNG.
func (s *Session) PairNearbyCard() (string, error) {
	data, err := s.callResponse(s.ctx, http.MethodPost, "pair/nearby/card", "{}", homeReplyLimit, 8*time.Second)
	return string(data), err
}

// PairNearbyCardDirect is PairNearbyCard for a phone that can open a direct
// link. wifi is the "name:password" of the one it has open, or empty.
func (s *Session) PairNearbyCardDirect(wifi string) (string, error) {
	payload, err := json.Marshal(struct {
		Direct bool   `json:"direct"`
		Wifi   string `json:"wifi"`
	}{true, wifi})
	if err != nil {
		return "", err
	}
	data, err := s.callResponse(s.ctx, http.MethodPost, "pair/nearby/card", string(payload), homeReplyLimit, 8*time.Second)
	return string(data), err
}

// PrepareNearbyCard returns the same card without letting anyone ask to pair.
func (s *Session) PrepareNearbyCard() (string, error) {
	data, err := s.callResponse(s.ctx, http.MethodPost, "pair/nearby/card", `{"prepare":true,"direct":true}`, homeReplyLimit, 8*time.Second)
	return string(data), err
}

// AnswerIncoming approves or declines an incoming transfer request by exact ID.
func (s *Session) AnswerIncoming(id string, accept bool) (string, error) {
	action := "decline"
	if accept {
		action = "approve"
	}
	payload, err := json.Marshal(struct {
		ID     string `json:"id"`
		Action string `json:"action"`
	}{ID: id, Action: action})
	if err != nil {
		return "", err
	}
	data, err := s.callResponse(s.ctx, http.MethodPost, "incoming/decision", string(payload), homeReplyLimit, 8*time.Second)
	return string(data), err
}

// SetDeviceMine sets whether a paired device saves automatically ("mine") or asks first.
func (s *Session) SetDeviceMine(peer, pin string, mine bool) error {
	raw, err := s.callResponse(s.ctx, http.MethodGet, "incoming/policy", "", homeReplyLimit, 8*time.Second)
	if err != nil {
		return err
	}
	var view struct {
		Revision string `json:"revision"`
		Peers    []struct {
			Peer        string `json:"peer"`
			Fingerprint string `json:"fingerprint"`
			Mode        string `json:"mode"`
		} `json:"peers"`
	}
	if err := json.Unmarshal(raw, &view); err != nil {
		return err
	}
	mode := "manual"
	if mine {
		mode = "automatic"
	}
	for _, p := range view.Peers {
		if p.Peer == peer && p.Fingerprint == pin {
			if p.Mode == mode {
				return nil
			}
			payload, err := json.Marshal(struct {
				Peer         string `json:"peer"`
				Fingerprint  string `json:"fingerprint"`
				Revision     string `json:"revision"`
				ExpectedMode string `json:"expected_mode"`
				Mode         string `json:"mode"`
			}{
				Peer:         peer,
				Fingerprint:  pin,
				Revision:     view.Revision,
				ExpectedMode: p.Mode,
				Mode:         mode,
			})
			if err != nil {
				return err
			}
			_, err = s.callResponse(s.ctx, http.MethodPost, "incoming/policy", string(payload), homeReplyLimit, 8*time.Second)
			return err
		}
	}
	return errors.New("that device is no longer here")
}
