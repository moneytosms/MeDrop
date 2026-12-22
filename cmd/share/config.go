package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"

	"deviceshare/internal/client"
)

const configUsage = `usage: config show | get SECTION[.KEY] | set SECTION.KEY=VALUE... | set --peer NAME receiving_dir=PATH
  config receive-folder PEER (--set ABSOLUTE_DIR | --clear) reviews the exact paired device before saving.
  Example: config set receiving.conflict_policy=rename receiving.preserve_times=true
  Use an empty value to reset a receiving directory. Paths must be absolute.
  clipboard.excluded_apps accepts a JSON array of app labels.
  receiving.require_approval=true requires review by default for each native incoming item.
  Per-device overrides can change the effective policy (receive incoming policy).
  Turning the default off restores automatic acceptance for inheriting trusted senders.
  Clipboard settings configure local policy; they do not start a watcher.`

func runConfig(ctx context.Context, state string, machine bool, args []string, out io.Writer) error {
	if len(args) == 0 || (len(args) == 1 && (args[0] == "--help" || args[0] == "-h")) {
		_, err := fmt.Fprintln(out, configUsage)
		return err
	}
	method := "GET"
	var patch map[string]any
	switch args[0] {
	case "show":
		if len(args) != 1 {
			return errors.New(configUsage)
		}
	case "get":
		if len(args) != 2 || args[1] == "" {
			return errors.New(configUsage)
		}
	case "set":
		method = "POST"
		var err error
		patch, err = parseConfigPatch(args[1:])
		if err != nil {
			return err
		}
	default:
		return errors.New(configUsage)
	}

	var payload any
	if method == "POST" {
		payload = patch
	}
	raw, err := client.Call(ctx, state, method, "config", payload)
	if err != nil {
		return err
	}
	if args[0] == "get" {
		for _, part := range strings.Split(args[1], ".") {
			var object map[string]json.RawMessage
			if err := json.Unmarshal(raw, &object); err != nil || len(object[part]) == 0 {
				return fmt.Errorf("unknown config path %q", args[1])
			}
			raw = object[part]
		}
	}
	var formatted bytes.Buffer
	if machine {
		err = json.Compact(&formatted, raw)
	} else {
		err = json.Indent(&formatted, raw, "", "  ")
	}
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, formatted.String())
	return err
}

func parseConfigPatch(args []string) (map[string]any, error) {
	if len(args) == 0 {
		return nil, errors.New(configUsage)
	}
	if args[0] == "--peer" {
		if len(args) != 3 || strings.TrimSpace(args[1]) == "" {
			return nil, errors.New(configUsage)
		}
		path, ok := strings.CutPrefix(args[2], "receiving_dir=")
		if !ok {
			return nil, errors.New(configUsage)
		}
		if err := validateConfigPath(path); err != nil {
			return nil, err
		}
		return map[string]any{"per_peer": map[string]any{args[1]: map[string]string{"receiving_dir": path}}}, nil
	}
	sections := map[string]map[string]any{}
	for _, assignment := range args {
		key, value, ok := strings.Cut(assignment, "=")
		section, field, nested := strings.Cut(key, ".")
		if !ok || !nested {
			return nil, errors.New(configUsage)
		}
		if _, duplicate := sections[section][field]; duplicate {
			return nil, fmt.Errorf("duplicate config field %q", key)
		}
		v, err := configValue(key, value)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		if sections[section] == nil {
			sections[section] = map[string]any{}
		}
		sections[section][field] = v
	}
	patch := map[string]any{}
	for section, fields := range sections {
		patch[section] = fields
	}
	return patch, nil
}

func validateConfigPath(path string) error {
	if path != "" && (!filepath.IsAbs(path) || strings.ContainsRune(path, 0)) {
		return errors.New("expected an absolute receiving directory or an empty value to reset")
	}
	return nil
}

func configValue(key, value string) (any, error) {
	switch key {
	case "receiving.conflict_policy":
		switch value {
		case "reject", "rename", "skip", "replace", "compare":
			return value, nil
		default:
			return nil, errors.New("expected reject, rename, skip, replace, or compare")
		}
	case "receiving.default_dir":
		return value, validateConfigPath(value)
	case "receiving.require_approval", "receiving.preserve_times", "receiving.preserve_permissions", "clipboard.auto_sync",
		"clipboard.sync_images", "clipboard.sync_html", "clipboard.sync_file_refs",
		"clipboard.history_enabled", "clipboard.paused":
		switch value {
		case "true":
			return true, nil
		case "false":
			return false, nil
		default:
			return nil, errors.New("expected true or false")
		}
	case "clipboard.max_payload_bytes", "clipboard.history_limit", "clipboard.history_ttl_seconds":
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 {
			return nil, errors.New("expected a positive integer")
		}
		return n, nil
	case "clipboard.excluded_apps":
		var labels []string
		if err := json.Unmarshal([]byte(value), &labels); err != nil || labels == nil {
			return nil, errors.New("expected a JSON array of app labels")
		}
		return labels, nil
	default:
		return nil, errors.New("unknown config field")
	}
}
