package main

import (
	"errors"
	"flag"
	"io"
	"path/filepath"
	"strconv"
)

const watchUsage = "usage: watch list | add [--gitignore] [--delete] [--preserve-times] [--preserve-permissions] PEER GRANT ROOT [INTERVAL_SECONDS] | pause|resume|remove ID"

func parseWatchAdd(args []string) (map[string]any, error) {
	flags := flag.NewFlagSet("watch add", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	gitignore := flags.Bool("gitignore", false, "respect .gitignore")
	deleteFiles := flags.Bool("delete", false, "request deletion under a receiver grant that permits it")
	preserveTimes := flags.Bool("preserve-times", false, "request timestamp preservation")
	preserveMode := flags.Bool("preserve-permissions", false, "request permission preservation")
	if err := flags.Parse(args); err != nil {
		return nil, err
	}
	values := flags.Args()
	if len(values) != 3 && len(values) != 4 || values[0] == "" || values[1] == "" || values[2] == "" {
		return nil, errors.New(watchUsage)
	}
	src, err := filepath.Abs(values[2])
	if err != nil {
		return nil, err
	}
	seconds := 60
	if len(values) == 4 {
		seconds, err = strconv.Atoi(values[3])
		if err != nil || seconds <= 0 {
			return nil, errors.New("interval must be positive seconds")
		}
	}
	payload := map[string]any{"action": "add", "peer": values[0], "grant": values[1], "source": src, "interval_seconds": seconds}
	for option, enabled := range map[string]bool{"gitignore": *gitignore, "delete": *deleteFiles, "preserve_times": *preserveTimes, "preserve_mode": *preserveMode} {
		if enabled {
			payload[option] = true
		}
	}
	return payload, nil
}
