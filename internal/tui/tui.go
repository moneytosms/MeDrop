package tui

import (
	"bufio"
	"bytes"
	"context"
	"deviceshare/internal/client"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"
)

const productDisplayName = "MeDrop"

func Run(ctx context.Context, state string, in io.Reader, out io.Writer) error {
	s := bufio.NewScanner(in)
	fmt.Fprintln(out, productDisplayName+"  |  p peers  i inbox  q queue  s status  n networks  H history  F file requests  J transfers  N incoming  x exit\n       send PEER PATH   text PEER MESSAGE")
	for {
		fmt.Fprint(out, "> ")
		if !s.Scan() {
			return s.Err()
		}
		var route string
		line := strings.TrimSpace(s.Text())
		parts := strings.SplitN(line, " ", 3)
		if len(parts) == 3 && (parts[0] == "send" || parts[0] == "text") {
			var payload any
			if parts[0] == "text" {
				payload = map[string]string{"peer": parts[1], "kind": "text", "text": parts[2]}
			} else {
				abs, e := filepath.Abs(parts[2])
				if e != nil {
					fmt.Fprintln(out, e)
					continue
				}
				payload = map[string]any{"peer": parts[1], "kind": "file", "paths": []string{abs}}
			}
			b, e := client.Call(ctx, state, "POST", "send", payload)
			printReply(out, b, e)
			continue
		}
		switch line {
		case "p":
			route = "peers"
		case "i":
			route = "inbox"
		case "q":
			route = "queue"
		case "s":
			route = "status"
		case "n":
			fmt.Fprintln(out, formatNetworkReport(client.InspectNetworks(ctx, state)))
			continue
		case "J":
			fmt.Fprintln(out, recentTransferHistory(ctx, state))
			continue
		case "H":
			fmt.Fprintln(out, describeClipboardHistory(ctx, state))
			continue
		case "N":
			rows, e := client.ListIncoming(ctx, state)
			if e != nil {
				fmt.Fprintln(out, "Incoming requests unavailable.")
			} else {
				for _, n := range rows {
					fmt.Fprintf(out, "%s %s %s %d bytes %s\n", n.ID, n.State, strconv.QuoteToASCII(n.Name), n.Size, strconv.QuoteToASCII(n.Peer))
				}
				if len(rows) == 0 {
					fmt.Fprintln(out, "No incoming requests.")
				}
			}
			fmt.Fprintln(out, "Use an interactive terminal to review a decision.")
			continue
		case "F":
			fmt.Fprintln(out, describeClipboardFileRequests(ctx, state))
			continue
		case "x":
			return nil
		default:
			continue
		}
		b, e := client.Call(ctx, state, "GET", route, nil)
		printReply(out, b, e)
	}
}

func printReply(out io.Writer, b []byte, e error) {
	if e != nil {
		fmt.Fprintf(out, "%q\n", e.Error())
		return
	}
	var w bytes.Buffer
	if json.Indent(&w, b, "", "  ") == nil {
		b = w.Bytes()
	}
	fmt.Fprintln(out, string(b))
}
