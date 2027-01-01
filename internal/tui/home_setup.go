package tui

import (
	"context"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"deviceshare/internal/client"

	"github.com/aymanbagabas/go-osc52/v2"
	tea "github.com/charmbracelet/bubbletea"
)

// First run asks what to call this device and what it is. Who can send to it is
// the question that follows (showingFirstRun).

var setupKinds = []struct{ kind, label string }{
	{"server", "Server"}, {"nas", "NAS"}, {"pi", "Raspberry Pi"}, {"desktop", "Desktop"}, {"laptop", "Laptop"}, {"phone", "Phone"}, {"tablet", "Tablet"},
}

func (m homeModel) showingSetup() bool { return m.hasView && m.view.Self.Setup && !m.setupDone }

// Both answers are saved at the end: saving either one ends first run.
func (m homeModel) saveSetup(kind string) tea.Cmd {
	var saves []tea.Cmd
	if m.setupName != "" {
		saves = append(saves, m.postSetup("self/name", map[string]string{"name": m.setupName}))
	}
	// An empty kind records that the questions were skipped.
	saves = append(saves, m.postSetup("self/kind", map[string]string{"kind": kind}))
	return tea.Batch(saves...)
}

func (m homeModel) handleSetupKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch key := k.String(); {
	case key == "esc":
		m.setupDone = true
		return m, m.saveSetup("")
	case m.setupStep == 0 && key == "enter":
		m.setupName = strings.TrimSpace(m.input)
		m.setupStep, m.input = 1, ""
	case m.setupStep == 0 && key == "backspace":
		_, n := utf8.DecodeLastRuneInString(m.input)
		m.input = m.input[:len(m.input)-n]
	case m.setupStep == 0 && (k.Type == tea.KeyRunes || k.Type == tea.KeySpace):
		if text := cleanText(string(k.Runes)); len(m.input)+len(text) <= 63 {
			m.input += text
		}
	case m.setupStep == 1:
		if n, err := strconv.Atoi(key); err == nil && n >= 1 && n <= len(setupKinds) {
			m.setupDone = true
			return m, m.saveSetup(setupKinds[n-1].kind)
		}
	}
	return m, nil
}

// postSetup saves one answer. The home poll shows the result, so a failure only
// means the question comes back next time.
func (m homeModel) postSetup(route string, body map[string]string) tea.Cmd {
	ctx, state := m.ctx, m.state
	return func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		_, _ = client.Call(c, state, "POST", route, body)
		return nil
	}
}

func (m homeModel) renderSetupBody(width int) ([]string, string) {
	if m.setupStep == 0 {
		return []string{
			truncateWidth("What should this device be called?", width), "",
			inputLine(m.input, width), "",
			truncateWidth("Leave empty to keep "+cleanText(m.view.Self.Name), width),
		}, "Enter Next  Esc Skip"
	}
	body := []string{truncateWidth("What is this device?", width), ""}
	for i, k := range setupKinds {
		body = append(body, truncateWidth(strconv.Itoa(i+1)+"  "+k.label, width))
	}
	body = append(body, "")
	return append(body, wrapWidth("A server, NAS or Pi also starts receiving from your own devices.", width)...), "1-7 Choose  Esc Skip"
}

// Copies from the person's other devices go into the clipboard of the computer
// they are sitting at, over SSH too, by the terminal's OSC 52 sequence.

type sharedCopyMsg struct {
	copy  client.SharedCopy
	after int64
	err   error
}

type sharedRetryMsg struct{}

// Terminals drop longer sequences, some silently.
const osc52Limit = 74 << 10

func (m homeModel) waitSharedCopy(after int64) tea.Cmd {
	ctx, state := m.ctx, m.state
	return func() tea.Msg {
		c, err := client.NextSharedClipboard(ctx, state, after)
		return sharedCopyMsg{copy: c, after: after, err: err}
	}
}

func (m homeModel) onSharedCopy(x sharedCopyMsg) (tea.Model, tea.Cmd) {
	if x.err != nil || !x.copy.On {
		return m, tea.Tick(5*time.Second, func(time.Time) tea.Msg { return sharedRetryMsg{} })
	}
	text := x.copy.Text
	if m.termOut != nil && x.after >= 0 && x.copy.N > x.after && text != "" && len(text) <= osc52Limit {
		seq := osc52.New(text)
		if os.Getenv("TMUX") != "" {
			seq = seq.Tmux()
		}
		_, _ = seq.WriteTo(m.termOut)
	}
	return m, m.waitSharedCopy(x.copy.N)
}
