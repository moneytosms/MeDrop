package main

import (
	"context"
	"deviceshare/internal/core"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
)

func main() {
	cfg, _ := os.UserConfigDir()
	name, _ := os.Hostname()
	state := flag.String("state", filepath.Join(cfg, "device-share"), "private state directory")
	listen := flag.String("listen", "127.0.0.1:0", "explicit peer TCP bind address")
	label := flag.String("name", name, "local display name")
	discoveryInterface := flag.String("discovery-interface", "", "opt in to strict Linux IPv4 discovery on this exact private interface")
	flag.Parse()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := core.RunWithDiscovery(ctx, *state, *listen, *label, *discoveryInterface); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
