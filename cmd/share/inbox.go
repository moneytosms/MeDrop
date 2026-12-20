package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"deviceshare/internal/client"
)

func readInboxText(ctx context.Context, state, key string, machine bool, out io.Writer) error {
	raw, err := client.Call(ctx, state, "GET", "inbox", nil)
	if err != nil {
		return err
	}
	var entries []struct {
		Key  string `json:"transfer_key"`
		Kind string `json:"kind"`
		Path string `json:"path"`
	}
	if err := json.Unmarshal(raw, &entries); err != nil {
		return err
	}
	inbox, err := os.OpenRoot(filepath.Join(state, "inbox"))
	if err != nil {
		return err
	}
	defer inbox.Close()
	for _, item := range entries {
		if item.Key != key {
			continue
		}
		switch item.Kind {
		case "text", "url", "clipboard":
		default:
			return errors.New("inbox entry is not text; see inbox for its file path")
		}
		name, ok := strings.CutPrefix(item.Path, "inbox"+string(filepath.Separator))
		if !ok || !filepath.IsLocal(name) {
			return errors.New("invalid inbox path")
		}
		info, err := inbox.Lstat(name)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return errors.New("inbox entry is not a regular file")
		}
		file, err := inbox.Open(name)
		if err != nil {
			return err
		}
		defer file.Close()
		data, err := io.ReadAll(io.LimitReader(file, (1<<20)+1))
		if err != nil {
			return err
		}
		if len(data) > 1<<20 || !utf8.Valid(data) {
			return errors.New("inbox text exceeds 1 MiB or is not UTF-8")
		}
		if machine {
			return json.NewEncoder(out).Encode(map[string]string{"transfer_key": key, "kind": item.Kind, "text": string(data)})
		}
		_, err = out.Write(data)
		return err
	}
	return errors.New("no matching transfer key; run share inbox")
}
