package tui

import (
	"context"
	"deviceshare/internal/browser"
	"encoding/hex"
	tea "github.com/charmbracelet/bubbletea"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type browserTLSPrepared struct {
	id       int
	identity *browser.TLSIdentity
}

// The returned capability must use exactly the reviewed address, explicit
// port (unless 0 requested an ephemeral port), and HTTPS, never another host.
func validReviewedBrowserCapability(raw, bind string) bool {
	if bind == "" {
		return validLoopbackCapability(raw)
	}
	u, e := url.Parse(raw)
	if e != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawPath != "" {
		return false
	}
	host, port, e := net.SplitHostPort(bind)
	if e != nil {
		return false
	}
	expected, e := netip.ParseAddr(host)
	if e != nil {
		return false
	}
	actual, e := netip.ParseAddr(u.Hostname())
	if e != nil || actual.Unmap() != expected.Unmap() {
		return false
	}
	n, e := strconv.Atoi(u.Port())
	if e != nil || n < 1 || n > 65535 || port != "0" && u.Port() != port {
		return false
	}
	if len(u.Path) != 49 || u.Path[0] != '/' || strings.ToLower(u.Path) != u.Path {
		return false
	}
	_, e = hex.DecodeString(u.Path[1:])
	return e == nil
}
func (d browserShareDraft) capabilityLive() bool {
	return d.shareCtx != nil && d.shareCtx.Err() == nil && time.Now().Before(d.expiry) && validReviewedBrowserCapability(d.link, d.secureAddr)
}
func bindIsLoopback(bind string) bool {
	if bind == "" {
		return true
	}
	host, _, e := net.SplitHostPort(bind)
	if e != nil {
		return false
	}
	ip, e := netip.ParseAddr(host)
	return e == nil && ip.Unmap().IsLoopback()
}
func (m screen) browserTLSKey(k tea.KeyMsg) (screen, tea.Cmd) {
	d := &m.browserShare
	switch k.Type {
	case tea.KeyCtrlU:
		if !k.Paste {
			d.tlsInput = ""
		}
	case tea.KeyBackspace:
		if !k.Paste && d.tlsInput != "" {
			_, n := utf8.DecodeLastRuneInString(d.tlsInput)
			d.tlsInput = d.tlsInput[:len(d.tlsInput)-n]
		}
	case tea.KeyRunes, tea.KeySpace:
		s := string(k.Runes)
		if k.Type == tea.KeySpace {
			s = " "
		}
		limit := 4096
		if d.phase == "tls-address" {
			limit = 100
		}
		if len(d.tlsInput)+len(s) <= limit && utf8.ValidString(s) && !strings.ContainsAny(s, "\x00\r\n") {
			d.tlsInput += s
			d.notice = ""
		} else {
			d.tlsInput = ""
			d.notice = "Invalid or oversized selection cleared."
		}
	case tea.KeyEnter:
		if k.Paste {
			return m, nil
		}
		switch d.phase {
		case "tls-address":
			canonical, e := browser.PrivateBindAddress(d.tlsInput)
			if e != nil {
				d.notice = "Choose an assigned private/loopback IP:port. Port 0 selects an ephemeral port."
				return m, nil
			}
			d.tlsAddr, d.tlsInput, d.notice, d.phase = canonical, "", "", "tls-cert"
		case "tls-cert":
			if d.tlsInput == "" {
				d.notice = "Choose the local certificate PEM file."
				return m, nil
			}
			d.certPath, d.tlsInput, d.notice, d.phase = d.tlsInput, "", "", "tls-key"
		case "tls-key":
			if d.tlsInput == "" {
				d.notice = "Choose the local private key PEM file."
				return m, nil
			}
			bind, cert, key := d.tlsAddr, d.certPath, d.tlsInput
			c, cancel := context.WithTimeout(m.ctx, 15*time.Second)
			m.request++
			id := m.request
			d.phase, d.cancel, d.certPath, d.tlsInput, d.notice = "tls-preparing", cancel, "", "", ""
			return m, func() tea.Msg {
				defer cancel()
				i, _ := browser.PrepareTLSIdentity(c, bind, cert, key)
				return browserTLSPrepared{id: id, identity: i}
			}
		}
	}
	return m, nil
}
func (m screen) onBrowserTLSPrepared(r browserTLSPrepared) screen {
	if m.mode != browserShareMode || m.request != r.id || m.browserShare.phase != "tls-preparing" {
		return m
	}
	d := &m.browserShare
	d.cancel = nil
	if r.identity == nil {
		d.phase, d.tlsAddr, d.notice = "tls-address", "", "Could not prepare a valid local TLS identity. Choose address, certificate and key again."
		return m
	}
	d.identity, d.phase, d.offset, d.notice = r.identity, "review", 0, ""
	return m
}
