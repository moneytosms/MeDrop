package main

import (
	"context"
	"deviceshare/internal/core"
	"deviceshare/internal/devicename"
	"deviceshare/internal/routepolicy"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
)

func main() {
	cfg, _ := os.UserConfigDir()
	state := flag.String("state", filepath.Join(cfg, "device-share"), "private state directory")
	listen := flag.String("listen", "127.0.0.1:0", "peer TCP bind address, or auto for the networks approved in the app")
	label := flag.String("name", devicename.Name(), "local display name")
	discoveryInterface := flag.String("discovery-interface", "", "opt in to strict Linux or macOS IPv4 discovery on this exact private interface")
	allow := flag.String("peer-allow-cidrs", "", "native outbound destination allowlist (comma-separated CIDRs; empty means unrestricted)")
	block := flag.String("peer-block-cidrs", "", "native outbound destination blocklist (comma-separated CIDRs; wins over allow)")
	flag.Parse()
	policy, err := routepolicy.Parse(*allow, *block)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := core.RunWithNetworkPolicy(ctx, *state, *listen, *label, *discoveryInterface, policy); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
