package main

import (
	"context"
	"deviceshare/internal/client"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path/filepath"
)

func sendGroup(ctx context.Context, state string, args []string, out io.Writer) error {
	if len(args) < 3 || args[0] != "--yes" || len(args) > 10002 {
		return errors.New("usage: send-group --yes GROUP FILE [FILE...] (paths only, 10000 maximum)")
	}
	paths := args[2:]
	for i, path := range paths {
		if path == "" || path == "-" {
			return errors.New("group sends require explicit paths, not stdin")
		}
		abs, err := filepath.Abs(path)
		if err != nil {
			return err
		}
		paths[i] = abs
	}
	raw, err := client.Call(ctx, state, "GET", "peer-book?resolve="+url.QueryEscape(args[1]), nil)
	if err != nil {
		return err
	}
	var members []struct {
		Name        string `json:"name"`
		Fingerprint string `json:"fingerprint"`
	}
	if err := json.Unmarshal(raw, &members); err != nil {
		return err
	}
	if len(members) == 0 || len(members) > 64 {
		return errors.New("invalid or empty group membership")
	}
	for _, peer := range members {
		if peer.Name == "" || len(peer.Fingerprint) != 64 {
			return errors.New("group member missing identity pin")
		}
	}
	type result struct {
		Peer   string `json:"peer"`
		Queued bool   `json:"queued"`
		JobID  string `json:"job_id,omitempty"`
		Error  string `json:"error,omitempty"`
	}
	results := make([]result, 0, len(members))
	queued := 0
	for _, peer := range members {
		item := result{Peer: peer.Name}
		raw, err := client.Call(ctx, state, "POST", "send", map[string]any{
			"peer": peer.Name, "target_fingerprint": peer.Fingerprint, "paths": paths,
		})
		var receipt struct {
			ID string `json:"id"`
		}
		switch {
		case err != nil:
			item.Error = err.Error()
		case json.Unmarshal(raw, &receipt) != nil || receipt.ID == "":
			item.Error = "invalid queue receipt"
		default:
			item.Queued, item.JobID = true, receipt.ID
			queued++
		}
		results = append(results, item)
	}
	if err := json.NewEncoder(out).Encode(struct {
		Group   string   `json:"group"`
		Queued  int      `json:"queued"`
		Total   int      `json:"total"`
		Results []result `json:"results"`
	}{args[1], queued, len(members), results}); err != nil {
		return err
	}
	if queued != len(members) {
		return fmt.Errorf("confirmed enqueue for %d of %d peers; inspect the queue before retrying", queued, len(members))
	}
	return nil
}
