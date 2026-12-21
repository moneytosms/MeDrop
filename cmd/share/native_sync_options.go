package main

import (
	"errors"
	"flag"
	"fmt"
	"path/filepath"
)

type nativeSyncOptions struct {
	gitignore, delete, times, permissions bool
}

func (o *nativeSyncOptions) addFlags(f *flag.FlagSet) {
	f.BoolVar(&o.gitignore, "gitignore", false, "respect source .gitignore rules (native sync)")
	f.BoolVar(&o.delete, "delete", false, "remove previously synced files missing from source; receiver must allow deletion (native sync)")
	f.BoolVar(&o.times, "preserve-times", false, "preserve source timestamps when allowed by the receiver (native sync)")
	f.BoolVar(&o.permissions, "preserve-permissions", false, "preserve safe source mode bits when allowed by the receiver (native sync)")
}

func (o nativeSyncOptions) apply(request map[string]any) {
	for key, enabled := range map[string]bool{
		"gitignore": o.gitignore, "delete": o.delete,
		"preserve_times": o.times, "preserve_mode": o.permissions,
	} {
		if enabled {
			request[key] = true
		}
	}
}

func parseSyncGrant(args []string) (map[string]any, error) {
	const usage = "usage: sync-grants add [--allow-delete] [--allow-metadata] NAME PEER LOCAL_ROOT"
	flags := flag.NewFlagSet("sync-grants add", flag.ContinueOnError)
	del := flags.Bool("allow-delete", false, "allow explicit deletion of previously synced files")
	metadata := flags.Bool("allow-metadata", false, "allow sender-requested timestamp and safe mode preservation")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), usage)
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return nil, nil
		}
		return nil, err
	}
	if flags.NArg() != 3 {
		return nil, errors.New(usage)
	}
	root, err := filepath.Abs(flags.Arg(2))
	if err != nil {
		return nil, err
	}
	request := map[string]any{"name": flags.Arg(0), "peer": flags.Arg(1), "root": root}
	if *del {
		request["allow_delete"] = true
	}
	if *metadata {
		request["allow_metadata"] = true
	}
	return request, nil
}
