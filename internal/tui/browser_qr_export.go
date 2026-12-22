package tui

import (
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"deviceshare/internal/client"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/skip2/go-qrcode"
)

type browserQRReply struct {
	id     int
	notice string
}

func validBrowserQRPath(path string) bool {
	return path != "" && len(path) <= 4096 && utf8.ValidString(path) && filepath.IsAbs(path) && filepath.Clean(path) == path && filepath.IsLocal(filepath.Base(path)) && strings.EqualFold(filepath.Ext(path), ".png") && !strings.ContainsAny(path, "\x00\r\n") && !(runtime.GOOS == "windows" && strings.HasPrefix(path, `\\`))
}
func (m screen) browserQRReviewRows() ([]string, bool) {
	d := m.browserShare
	if m.width < 42 || m.height < 10 || !validBrowserQRPath(d.qrPath) || !validReviewedBrowserCapability(d.link, d.secureAddr) || !time.Now().Before(d.expiry) || d.shareCtx == nil || d.shareCtx.Err() != nil {
		return nil, false
	}
	values := []string{
		"Export the current live browser preview link as a local QR image?",
		"Destination: " + strconv.QuoteToASCII(d.qrPath),
		"Loopback-only QR: usable only on this device, not by another phone or computer.",
		"This PNG is a private bearer credential. Do not distribute it.",
		"QR encodes the preview link only, never the upload capability.",
		"No overwrite. The QR file remains after share stop/expiry, but its link becomes inactive.",
		"Current share expires: " + d.expiry.UTC().Format(time.RFC3339),
	}
	if !bindIsLoopback(d.secureAddr) {
		values[2] = "Private HTTPS QR: recipient must reach this exact bind and already trust its certificate."
	}
	return browserWrapRows(values, m.width), true
}
func (m screen) saveBrowserQR() (screen, tea.Cmd) {
	d := m.browserShare
	// Do not bump the share request ID: the listener completion message must
	// still be delivered while this independent local file write is active.
	id := m.request
	m.browserShare.phase, m.browserShare.notice = "qr-saving", ""
	return m, func() tea.Msg {
		result := browserQRReply{id: id, notice: "QR not saved. Choose a fresh local PNG path and an active share."}
		if d.shareCtx == nil || d.shareCtx.Err() != nil || !time.Now().Before(d.expiry) || !validBrowserQRPath(d.qrPath) || !validReviewedBrowserCapability(d.link, d.secureAddr) {
			return result
		}
		image, e := qrcode.Encode(d.link, qrcode.Medium, 384)
		if e != nil || d.shareCtx.Err() != nil || !time.Now().Before(d.expiry) {
			return result
		}
		if e = client.SavePrivateQRPNG(d.qrPath, image); e != nil {
			return result
		}
		if bindIsLoopback(d.secureAddr) {
			result.notice = "QR saved without overwrite. This loopback QR works only on this device."
		} else {
			result.notice = "Private HTTPS QR saved without overwrite. Recipient must already trust certificate."
		}
		return result
	}
}
func (m screen) onBrowserQRReply(r browserQRReply) screen {
	d := &m.browserShare
	if m.mode != browserShareMode || m.request != r.id || d.phase != "qr-saving" {
		return m
	}
	d.phase, d.notice, d.qrPath, d.offset = "active", r.notice, "", 0
	return m
}
