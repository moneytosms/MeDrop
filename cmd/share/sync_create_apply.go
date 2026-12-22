package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"deviceshare/internal/client"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/term"
)

const syncCreateApplyUsage = "usage: sync --apply-create NAME [--create-as NEW_NAME] --peer ALIAS --fingerprint FULL_PIN --grant GRANT SOURCE_DIR"

func maybeSyncCreateApply(ctx context.Context, state string, machine bool, opts *flag.FlagSet, args []string,
	peer, grant, name, pin string, in, out *os.File) (bool, error) {
	var apply, mixed bool
	var createAs string
	var createAsSet bool
	opts.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "apply-create":
			apply = true
		case "create-as":
			createAs, createAsSet = f.Value.String(), true
		case "fingerprint", "peer", "grant":
		default:
			mixed = true
		}
	})
	if !apply {
		return false, nil
	}
	if mixed || len(args) != 1 || args[0] == "" || peer == "" || grant == "" || name == "" || pin == "" ||
		(createAsSet && (createAs == "" || createAs == name)) {
		return true, errors.New(syncCreateApplyUsage)
	}
	if machine || !term.IsTerminal(in.Fd()) || !term.IsTerminal(out.Fd()) {
		return true, errors.New("reviewed create requires an interactive terminal and does not accept --json")
	}
	if runtime.GOOS != "linux" {
		return true, errors.New("reviewed create is currently supported only between Linux devices")
	}
	dir, err := filepath.Abs(args[0])
	if err != nil {
		return true, errors.New(syncCreateApplyUsage)
	}
	selection := client.SyncCreateReviewRequest{Peer: peer, Pin: pin, Grant: grant, Source: dir, Name: name}
	if createAsSet {
		selection.Name, selection.SourceName = createAs, name
	}
	observation, err := client.ReviewSyncCreate(ctx, state, selection)
	if err != nil {
		return true, err
	}
	if *observation.Size > client.MaxReviewedCreateBytes {
		return true, errors.New("reviewed create accepts a file up to 16 MiB")
	}
	snapshot, err := client.FreezeReviewedCreateFile(dir, name, *observation.Size)
	if err != nil {
		return true, err
	}
	defer clear(snapshot)
	sum := sha256.Sum256(snapshot)
	q := client.ReviewedCreateRequest{Peer: peer, Pin: pin, Grant: grant, Revision: observation.Revision,
		Name: selection.Name, Size: int64(len(snapshot)), Digest: hex.EncodeToString(sum[:])}
	prepared, err := client.PrepareReviewedCreate(ctx, state, q)
	if err != nil {
		return true, err
	}
	filenameReview := "Filename: " + strconv.QuoteToASCII(q.Name)
	if createAsSet {
		filenameReview = "Local source filename: " + strconv.QuoteToASCII(name) + "\nNew destination filename: " + strconv.QuoteToASCII(q.Name)
	}
	prompt := fmt.Sprintf("Create one new file only\nRecipient: %s\nFingerprint: %s\nReceiving grant: %s\nGrant revision: %s\n%s\nBytes: %d\nSHA-256: %s\nExpires: %s\nNo existing file will be replaced.",
		strconv.QuoteToASCII(q.Peer), q.Pin, strconv.QuoteToASCII(q.Grant), q.Revision,
		filenameReview, q.Size, q.Digest, prepared.Expires().UTC().Format(time.RFC3339))
	if id := prepared.ResultID(); id != "" {
		prompt += "\nResult ID: " + id + "\nSave it to check an uncertain outcome with --create-result."
	}
	approval, stop := context.WithDeadline(ctx, prepared.Expires())
	defer stop()
	p := tea.NewProgram(syncCreateConfirmation{prompt: prompt}, tea.WithContext(approval), tea.WithInput(in), tea.WithOutput(out))
	final, err := p.Run()
	answer, accepted := final.(syncCreateConfirmation)
	if err != nil || !accepted || !answer.yes || approval.Err() != nil {
		_, err = fmt.Fprintln(out, "Canceled or expired. No file was sent.")
		return true, err
	}
	if err = prepared.Apply(ctx, snapshot); err != nil {
		return true, err
	}
	_, err = fmt.Fprintln(out, "The recipient confirmed creation. No existing file was replaced.")
	return true, err
}

type syncCreateConfirmation struct {
	prompt string
	action string
	width  int
	height int
	page   int
	yes    bool
}

func (m syncCreateConfirmation) Init() tea.Cmd { return nil }

func (m syncCreateConfirmation) pages() ([][]string, bool) {
	if m.width < 32 || m.height < 8 {
		return nil, false
	}
	width, rows := m.width-2, m.height-5
	var lines []string
	for _, line := range strings.Split(m.prompt, "\n") {
		for len(line) > width {
			lines = append(lines, line[:width])
			line = line[width:]
		}
		lines = append(lines, line)
	}
	var pages [][]string
	for len(lines) > 0 {
		n := min(rows, len(lines))
		pages = append(pages, lines[:n])
		lines = lines[n:]
	}
	return pages, m.page < len(pages)
}

func (m syncCreateConfirmation) View() string {
	pages, ok := m.pages()
	if !ok {
		return "Enlarge the terminal to review.\nEsc cancels.\n"
	}
	page := strings.Join(pages[m.page], "\n")
	if m.page < len(pages)-1 {
		return fmt.Sprintf("%s\n\n%d/%d  Right: next page  Esc: cancel\n", page, m.page+1, len(pages))
	}
	action := m.action
	if action == "" {
		action = "create this file"
	}
	return fmt.Sprintf("%s\n\n%d/%d  y: %s\nEnter, n, or Esc cancels.\n", page, m.page+1, len(pages), action)
}

func (m syncCreateConfirmation) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch v := msg.(type) {
	case tea.WindowSizeMsg:
		if v.Width != m.width || v.Height != m.height {
			m.width, m.height, m.page = v.Width, v.Height, 0
		}
	case tea.KeyMsg:
		if v.Paste {
			return m, nil
		}
		pages, ready := m.pages()
		switch v.Type {
		case tea.KeyRight, tea.KeyPgDown:
			if ready && m.page < len(pages)-1 {
				m.page++
			}
		case tea.KeyLeft, tea.KeyPgUp:
			if ready && m.page > 0 {
				m.page--
			}
		case tea.KeyRunes:
			if len(v.Runes) != 1 {
				break
			}
			switch v.Runes[0] {
			case 'y':
				if ready && m.page == len(pages)-1 {
					m.yes = true
					return m, tea.Quit
				}
			case 'n':
				return m, tea.Quit
			}
		case tea.KeyEnter, tea.KeyEsc, tea.KeyCtrlC:
			return m, tea.Quit
		}
	}
	return m, nil
}
