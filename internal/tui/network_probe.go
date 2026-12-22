package tui

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"deviceshare/internal/client"
	"deviceshare/internal/peerinfo"
	tea "github.com/charmbracelet/bubbletea"
)

const networkProbeMode = "Probe paired routes"

type networkProbeDraft struct {
	phase, notice   string
	peers           []client.NetworkPeer
	index, offset   int
	result          *client.PeerObservation
	infoResult      *peerinfo.Observation
	info, cancelled bool
	cancel          context.CancelFunc
}
type networkProbeReply struct {
	id         int
	loading    bool
	peers      []client.NetworkPeer
	result     *client.PeerObservation
	infoResult *peerinfo.Observation
	notice     string
}

func probeEndpoints(p client.NetworkPeer) []string {
	endpoints := []string{}
	for _, v := range append([]string{p.Address}, p.Endpoints...) {
		if !slices.Contains(endpoints, v) {
			endpoints = append(endpoints, v)
		}
	}
	return endpoints
}

// Only authenticated local paired configuration; never discovery candidates.
func loadProbePeers(ctx context.Context, state string) ([]client.NetworkPeer, bool) {
	raw, e := client.Call(ctx, state, http.MethodGet, "peers", nil)
	var peers []client.NetworkPeer
	if e != nil || !utf8.Valid(raw) || json.Unmarshal(raw, &peers) != nil || peers == nil || len(peers) > 128 {
		return nil, false
	}
	seen := map[string]bool{}
	for _, p := range peers {
		if p.Name == "" || len(p.Name) > 100 || len(p.Fingerprint) != 64 || strings.ToLower(p.Fingerprint) != p.Fingerprint || seen[p.Name] || len(p.Endpoints) > 7 {
			return nil, false
		}
		if _, e := hex.DecodeString(p.Fingerprint); e != nil {
			return nil, false
		}
		for _, v := range probeEndpoints(p) {
			if v == "" || len(v) > 512 || !utf8.ValidString(v) {
				return nil, false
			}
		}
		seen[p.Name] = true
	}
	slices.SortFunc(peers, func(a, b client.NetworkPeer) int { return strings.Compare(a.Name, b.Name) })
	return peers, true
}
func (m screen) openNetworkProbe() (screen, tea.Cmd) {
	m.request++
	m.mode, m.title, m.choices = networkProbeMode, networkProbeMode, nil
	m.networkProbe = networkProbeDraft{phase: "loading"}
	id, ctx, state := m.request, m.ctx, m.state
	return m, func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		peers, ok := loadProbePeers(c, state)
		if !ok || len(peers) == 0 {
			return networkProbeReply{id: id, loading: true, notice: "No eligible paired routes confirmed. No probe attempted."}
		}
		return networkProbeReply{id: id, loading: true, peers: peers}
	}
}
func (m screen) onNetworkProbe(r networkProbeReply) screen {
	if m.mode != networkProbeMode || m.request != r.id {
		return m
	}
	d := &m.networkProbe
	if d.phase == "loading" && r.loading {
		d.phase, d.peers, d.notice = "select", r.peers, r.notice
		if r.notice != "" {
			d.phase = "result"
		}
	} else if d.phase == "working" && !r.loading {
		d.phase, d.result, d.notice, d.cancel, d.offset = "result", r.result, r.notice, nil, 0
		d.infoResult = r.infoResult
		if d.info && d.cancelled {
			d.infoResult = nil
			d.notice = "Device info probe cancelled. No result shown; no automatic retry."
		}
	}
	return m
}
func (m screen) networkProbeReviewRows() ([]string, bool) {
	d := m.networkProbe
	if m.width < 42 || m.height < 10 || d.index < 0 || d.index >= len(d.peers) {
		return nil, false
	}
	p := d.peers[d.index]
	values := []string{"Paired device: " + strconv.QuoteToASCII(p.Name), "Fingerprint: " + p.Fingerprint, "Current configured route hints (reviewed before starting):"}
	for _, v := range probeEndpoints(p) {
		values = append(values, "  "+strconv.QuoteToASCII(v))
	}
	if d.info {
		values = append(values, "Read only self-reported OS, device type and protocol capabilities from the exact pinned peer.", "This is not hardware verification, permission or trust.", "Only permitted configured numeric endpoints; no discovery, payload transfer, cache or automatic retry.")
	} else {
		values = append(values, "One bounded authenticated probe of this pinned peer's configured routes.", "Routes may change concurrently; the daemon checks the live peer during the probe.", "No discovery, trust changes, payload transfers or automatic retry.")
	}
	return groupWrapRows(values, m.width), true
}
func (m screen) startNetworkProbe() (screen, tea.Cmd) {
	d := m.networkProbe
	p := d.peers[d.index]
	m.request++
	id, state := m.request, m.state
	ctx, cancel := context.WithTimeout(m.ctx, 16*time.Second)
	m.networkProbe.phase, m.networkProbe.cancel, m.networkProbe.notice = "working", cancel, ""
	return m, func() tea.Msg {
		defer cancel()
		peers, ok := loadProbePeers(ctx, state)
		if !ok {
			return networkProbeReply{id: id, notice: "Paired configuration unavailable. No probe attempted."}
		}
		matched := false
		reviewed := probeEndpoints(p)
		for _, cur := range peers {
			if cur.Name == p.Name && cur.Fingerprint == p.Fingerprint && slices.Equal(probeEndpoints(cur), reviewed) {
				matched = true
				break
			}
		}
		if !matched || ctx.Err() != nil {
			return networkProbeReply{id: id, notice: "Paired identity or routes changed. No probe attempted."}
		}
		if d.info {
			v, e := client.ProbePeerDeviceInfo(ctx, state, p.Name, p.Fingerprint)
			if e != nil || ctx.Err() != nil {
				return networkProbeReply{id: id, notice: "Device info not confirmed. Refresh paired devices; no automatic retry."}
			}
			// The core already binds the live selection for the entire request.
			// Recheck the earlier reviewed routes after the result too before
			// displaying it in case an edit happened before the probe began.
			after, ok := loadProbePeers(ctx, state)
			if !ok || ctx.Err() != nil {
				return networkProbeReply{id: id, notice: "Device info not current. Refresh before retrying."}
			}
			for _, cur := range after {
				if cur.Name == p.Name && cur.Fingerprint == p.Fingerprint && slices.Equal(probeEndpoints(cur), reviewed) {
					return networkProbeReply{id: id, infoResult: &v, notice: "Self-reported device info. Capabilities are not permission or trust."}
				}
			}
			return networkProbeReply{id: id, notice: "Paired identity or routes changed. Device info not shown."}
		}
		v, e := client.ProbePeerReachability(ctx, state, p.Name, p.Fingerprint)
		if e != nil {
			return networkProbeReply{id: id, notice: "Probe not confirmed. Refresh network diagnostics; no automatic retry."}
		}
		observed := []string{}
		for _, r := range v.Routes {
			observed = append(observed, r.Endpoint)
		}
		if !slices.Equal(observed, reviewed) {
			return networkProbeReply{id: id, notice: "Configured routes changed during probe. Result not shown; refresh before trying again."}
		}
		return networkProbeReply{id: id, result: &v, notice: "Probe completed. Observations are point-in-time, not guarantees of current reachability."}
	}
}
func (m screen) networkProbeResultRows() []string {
	d := m.networkProbe
	values := []string{d.notice}
	if v := d.infoResult; v != nil {
		values = append(values, "Paired device: "+strconv.QuoteToASCII(v.Peer), "Fingerprint: "+v.Fingerprint, "Observed at: "+v.ObservedAt.UTC().Format(time.RFC3339), "Self-reported operating system: "+strconv.QuoteToASCII(v.Info.OS), "Device type: "+strconv.QuoteToASCII(v.Info.Type), "Protocol: "+strconv.QuoteToASCII(v.Info.Protocol), "Advertised protocol capabilities:")
		for _, cap := range v.Info.Features {
			values = append(values, "  "+strconv.QuoteToASCII(cap))
		}
		values = append(values, "No trust, permission, route or transfer changes. No cache or polling.")
	}
	if v := d.result; v != nil {
		values = append(values, "Paired device: "+strconv.QuoteToASCII(v.Peer), "Fingerprint: "+v.Fingerprint, "Observed status: "+strconv.QuoteToASCII(v.Status), "Observed at: "+v.ObservedAt.UTC().Format(time.RFC3339))
		if v.LastSeen != nil {
			values = append(values, "Last authenticated seen: "+v.LastSeen.UTC().Format(time.RFC3339))
		}
		for _, r := range v.Routes {
			values = append(values, "Route: "+strconv.QuoteToASCII(r.Endpoint), "  Status: "+strconv.QuoteToASCII(r.Status), "  Observed at: "+r.ObservedAt.UTC().Format(time.RFC3339))
			if r.LatencyMS != nil {
				values = append(values, fmt.Sprintf("  Latency: %d ms (authenticated probe)", *r.LatencyMS))
			}
		}
		values = append(values, "Return to Networks for the daemon's cached observations; no polling occurs.")
	}
	return groupWrapRows(values, m.width)
}
func (m screen) networkProbeKey(k tea.KeyMsg) (screen, tea.Cmd) {
	d := &m.networkProbe
	if k.Alt || k.Paste {
		return m, nil
	}
	switch k.String() {
	case "esc", "ctrl+c":
		if d.phase == "working" {
			if d.cancel != nil {
				d.cancel()
				if d.info {
					d.cancelled = true
				}
				d.notice = "Stopping the probe; packets already sent cannot be recalled."
			}
			if k.String() == "ctrl+c" {
				return m, tea.Quit
			}
			return m, nil
		}
		m.networkProbe = networkProbeDraft{}
		if k.String() == "ctrl+c" {
			return m, tea.Quit
		}
		return m.loadNetworks()
	}
	if m.width < 42 || m.height < 10 {
		return m, nil
	}
	switch d.phase {
	case "select":
		if len(d.peers) == 0 {
			return m, nil
		}
		switch k.String() {
		case "j", "down":
			d.index = min(d.index+1, len(d.peers)-1)
		case "k", "up":
			d.index = max(0, d.index-1)
		case "enter":
			d.info = false
			d.phase, d.offset = "review", 0
		case "i":
			d.info = true
			d.phase, d.offset = "review", 0
		}
	case "review", "result":
		var rows []string
		if d.phase == "review" {
			var ok bool
			rows, ok = m.networkProbeReviewRows()
			if !ok {
				return m, nil
			}
		} else {
			rows = m.networkProbeResultRows()
		}
		h := m.groupSendHeight()
		last := max(0, len(rows)-h)
		switch k.String() {
		case "j", "down":
			d.offset = min(last, d.offset+1)
		case "k", "up":
			d.offset = max(0, d.offset-1)
		case "pgdown":
			d.offset = min(last, d.offset+h)
		case "pgup":
			d.offset = max(0, d.offset-h)
		case "n", "enter":
			if d.phase == "review" {
				d.phase, d.offset = "select", 0
			} else {
				return m.loadNetworks()
			}
		case "y":
			if d.phase == "review" && d.offset == last && k.Type == tea.KeyRunes && len(k.Runes) == 1 {
				return m.startNetworkProbe()
			}
		case "r":
			if d.phase == "result" {
				return m.openNetworkProbe()
			}
		}
	}
	return m, nil
}
func (m screen) networkProbeView() string {
	d := m.networkProbe
	var b strings.Builder
	line := func(s string) { fmt.Fprintln(&b, m.fit(s)) }
	line(networkProbeMode)
	switch d.phase {
	case "loading":
		line("Reading paired configuration only...")
	case "working":
		line("One authenticated bounded probe running...")
		if d.notice != "" {
			line(d.notice)
		}
		line("Esc Stop waiting/attempt")
		return b.String()
	case "select":
		if m.width < 42 || m.height < 10 {
			line("Enlarge terminal to choose a paired device.")
			break
		}
		if d.index >= 0 && d.index < len(d.peers) {
			p := d.peers[d.index]
			line(fmt.Sprintf("Paired device %d/%d", d.index+1, len(d.peers)))
			for _, r := range groupWrapRows([]string{strconv.QuoteToASCII(p.Name), "Fingerprint: " + p.Fingerprint}, m.width) {
				line(r)
			}
			line("j/k Choose  Enter Review routes")
			line("i Review self-reported device info")
		}
	case "review", "result":
		if m.width < 42 || m.height < 10 {
			line("Enlarge terminal to review complete information.")
			break
		}
		var rows []string
		if d.phase == "review" {
			var ok bool
			rows, ok = m.networkProbeReviewRows()
			if !ok {
				line("Paired selection unavailable.")
				break
			}
		} else {
			rows = m.networkProbeResultRows()
		}
		h := m.groupSendHeight()
		start := min(d.offset, max(0, len(rows)-h))
		end := min(len(rows), start+h)
		for _, r := range rows[start:end] {
			line(r)
		}
		if d.phase == "review" {
			if end == len(rows) {
				if d.info {
					line("y Read device info  n Back (default No)")
				} else {
					line("y Probe pinned routes  n Back (default No)")
				}
			} else {
				if d.info {
					line("Scroll through the device info review")
				} else {
					line("Scroll through the complete route review")
				}
			}
		} else {
			line("n Networks cache  r Review another probe")
		}
		if len(rows) > h {
			line("j/k Scroll  PgUp/PgDn Page")
		}
	}
	line("Esc Networks")
	return b.String()
}
