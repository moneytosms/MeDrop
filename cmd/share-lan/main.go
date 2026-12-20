package main

import (
	"context"
	"deviceshare/internal/discovery"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	action := "list"
	args := os.Args[1:]
	if len(args) > 0 && (args[0] == "announce" || args[0] == "list" || args[0] == "tailscale") {
		action = args[0]
		args = args[1:]
	}
	f := flag.NewFlagSet("share-lan "+action, flag.ExitOnError)
	meshPort := f.Int("peer-port", 49821, "remote peer port for optional Tailscale candidate lookup")
	nic := f.String("interface", "", "multicast interface (required when announcing)")
	addr := f.String("address", "", "explicit private peer-listener IP:port (link-local IPv6: [fe80::address%interface]:port)")
	label := f.String("name", "", "short label visible on the local network")
	f.Parse(args)
	if f.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "unexpected arguments")
		os.Exit(2)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	var err error
	if action == "announce" {
		var stop func() error
		stop, err = discovery.Announce(*label, *addr, *nic)
		if err == nil {
			fmt.Fprintln(os.Stderr, "Advertising on the selected LAN; peers still require verified fingerprints.")
			<-ctx.Done()
			err = stop()
		}
	} else {
		var ds []discovery.Candidate
		if action == "tailscale" {
			ds, err = discovery.Tailscale(ctx, *meshPort)
		} else {
			ds, err = discovery.BrowseOn(ctx, *nic)
		}
		if err == nil {
			err = json.NewEncoder(os.Stdout).Encode(ds)
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
