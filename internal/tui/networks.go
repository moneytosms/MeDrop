package tui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"deviceshare/internal/client"
	tea "github.com/charmbracelet/bubbletea"
)

const networkTitle = "Networks"

func (m screen) loadNetworks() (screen, tea.Cmd) {
	m.request++
	m.mode, m.choices = "", nil
	m.title, m.body, m.page = networkTitle, "Reading...", 0
	return m, func() tea.Msg {
		report := client.InspectNetworks(m.ctx, m.state)
		return reply{networkTitle, formatNetworkReport(report), m.request}
	}
}

// Unlike debug JSON, the network report is meant to be read in the terminal.
// Wrap it so addresses and full local fingerprints remain readable at narrow widths.
func (m screen) scrollLines() []string {
	lines := strings.Split(m.body, "\n")
	if m.title != networkTitle && m.title != syncReviewTitle && m.title != transferHistoryTitle && m.title != clipboardFileRequestsTitle {
		return lines
	}
	width := m.width
	if width <= 0 {
		width = 80
	}
	var wrapped []string
	for _, line := range lines {
		// All report labels and quoted values are ASCII, so each byte is one column.
		for len(line) > width {
			wrapped = append(wrapped, line[:width])
			line = line[width:]
		}
		wrapped = append(wrapped, line)
	}
	return wrapped
}

func formatNetworkReport(report client.NetworkReport) string {
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }

	if report.DaemonReachable {
		line("Daemon: reachable via local control")
	} else {
		line("Daemon: unavailable through local control")
	}
	if listener := report.Listener; listener != nil {
		line("Peer listener: %s (%s)", strconv.QuoteToASCII(listener.Address), strconv.QuoteToASCII(report.ListenScope))
		if listener.Fingerprint != "" {
			line("Local fingerprint: %s", strconv.QuoteToASCII(listener.Fingerprint))
		}
	}
	for _, warning := range report.Warnings {
		line("Warning: %s", strconv.QuoteToASCII(warning))
	}

	line("")
	line("Local interfaces")
	if len(report.Interfaces) == 0 {
		line("  No interface information.")
	}
	for _, iface := range report.Interfaces {
		status := "down"
		if iface.Up {
			status = "up"
		}
		if iface.Loopback {
			status += ", loopback"
		}
		line("  %s (%s)", strconv.QuoteToASCII(iface.Name), status)
		for _, address := range iface.Addresses {
			line("    %s", strconv.QuoteToASCII(address))
		}
		if iface.Warning != "" {
			line("    Warning: %s", strconv.QuoteToASCII(iface.Warning))
		}
	}

	line("")
	line("Configured peers only. Discovery and reachability not checked.")
	if len(report.Peers) == 0 {
		line("  No configured peers shown.")
	}
	for _, peer := range report.Peers {
		line("  %s (trusted configuration)", strconv.QuoteToASCII(peer.Name))
		if peer.Address != "" {
			line("    %s", strconv.QuoteToASCII(peer.Address))
		}
		for _, endpoint := range peer.Endpoints {
			if endpoint != peer.Address {
				line("    %s", strconv.QuoteToASCII(endpoint))
			}
		}
	}
	line("")
	line("Cached reachability observations (no probe run by this view)")
	shown := 0
	for _, observation := range report.Reachability {
		current := false
		for _, peer := range report.Peers {
			if observation.Peer == peer.Name && observation.Fingerprint == peer.Fingerprint {
				current = true
				break
			}
		}
		if !current {
			continue
		}
		shown++
		line("  %s", strconv.QuoteToASCII(observation.Peer))
		if observation.Stale {
			line("    Stale; current reachability unknown")
		} else {
			line("    Observed status: %s", strconv.QuoteToASCII(observation.Status))
		}
		line("    Observed at: %s", observation.ObservedAt.UTC().Format(time.RFC3339))
		if observation.LastSeen != nil {
			line("    Last authenticated seen: %s", observation.LastSeen.UTC().Format(time.RFC3339))
		}
		for _, route := range observation.Routes {
			line("    %s: observed %s", strconv.QuoteToASCII(route.Endpoint), strconv.QuoteToASCII(route.Status))
		}
	}
	if shown == 0 {
		line("  None for the current paired devices.")
	}
	line("  Use v to review a paired probe, then Enter for routes or i for device info.\n  CLI: share networks --probe PEER --fingerprint FULL_PIN.")
	return strings.TrimSuffix(b.String(), "\n")
}
