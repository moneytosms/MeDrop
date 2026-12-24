package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"deviceshare/internal/client"
	"deviceshare/internal/discovery"
)

type networkDiscovery struct {
	Candidates []discovery.Candidate `json:"unverified_candidates"`
	Warning    string                `json:"warning"`
	Error      string                `json:"error,omitempty"`
}

func networks(ctx context.Context, state string, machine bool, args []string) error {
	flags := flag.NewFlagSet("networks", flag.ContinueOnError)
	browse := flags.Bool("discover", false, "explicitly browse the LAN for unverified device hints")
	probe := flags.String("probe", "", "probe only this already paired device")
	deviceInfo := flags.String("device-info", "", "read self-reported protocol metadata for this already paired device")
	tailscale := flags.Bool("tailscale", false, "list local unverified Tailscale device suggestions")
	grants := flags.Bool("tailscale-grants", false, "show session-only disclosure grants")
	share := flags.String("tailscale-share", "", "permit this paired device to read local Tailscale names and addresses until daemon restart or revoke")
	unshare := flags.String("tailscale-unshare", "", "revoke a paired device suggestion disclosure grant")
	from := flags.String("tailscale-from", "", "read suggestions from this paired device that granted disclosure")
	pin := flags.String("fingerprint", "", "exact full fingerprint of the selected paired device")
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	selected := *probe != "" || *deviceInfo != "" || *share != "" || *unshare != "" || *from != ""
	count := 0
	for _, active := range []bool{*probe != "", *deviceInfo != "", *browse, *tailscale, *grants, *share != "", *unshare != "", *from != ""} {
		if active {
			count++
		}
	}
	if count > 1 {
		return errors.New("choose just one networks action")
	}

	if flags.NArg() != 0 || selected != (*pin != "") || *browse && selected || *probe != "" && *deviceInfo != "" {
		return errors.New("usage: networks [--discover|--tailscale|--tailscale-grants] | networks --probe/--device-info/--tailscale-share/--tailscale-unshare/--tailscale-from PEER --fingerprint FULL_PIN")
	}
	if *tailscale || *grants || *share != "" || *unshare != "" || *from != "" {
		method, route := "GET", "discovery/tailscale"
		var payload any
		switch {
		case *grants:
			route = "discovery/tailscale-grants"
		case *share != "" || *unshare != "":
			method, route = "POST", "discovery/tailscale-grants"
			name := *share
			if name == "" {
				name = *unshare
			}
			payload = map[string]any{"peer": name, "fingerprint": *pin, "enabled": *share != ""}
		case *from != "":
			method, route = "POST", "discovery/tailscale-from-peer"
			payload = map[string]string{"peer": *from, "target_fingerprint": *pin}
		}
		raw, err := client.Call(ctx, state, method, route, payload)
		if err != nil {
			return err
		}
		enc := json.NewEncoder(os.Stdout)
		if !machine {
			enc.SetIndent("", "  ")
			fmt.Fprintln(os.Stderr, "Unverified address suggestions; trust remains explicit. Disclosure grants end on daemon restart or revoke.")
		}
		return enc.Encode(raw)
	}
	if *deviceInfo != "" {
		info, err := client.ProbePeerDeviceInfo(ctx, state, *deviceInfo, *pin)
		if err != nil {
			return err
		}
		enc := json.NewEncoder(os.Stdout)
		if !machine {
			fmt.Fprintln(os.Stderr, "Self-reported protocol metadata from the exact paired device; not permission or trust.")
			enc.SetIndent("", "  ")
		}
		return enc.Encode(info)
	}
	if *probe != "" {
		observation, err := client.ProbePeerReachability(ctx, state, *probe, *pin)
		if err != nil {
			return err
		}
		if !machine {
			fmt.Fprintln(os.Stderr, "Point-in-time authenticated observation; not trust or delivery. Offline means no permitted endpoint reached by this probe.")
		}
		enc := json.NewEncoder(os.Stdout)
		if !machine {
			enc.SetIndent("", "  ")
		}
		return enc.Encode(observation)
	}
	out := struct {
		client.NetworkReport
		Discovery *networkDiscovery `json:"discovery,omitempty"`
	}{NetworkReport: client.InspectNetworks(ctx, state)}
	if *browse {
		lookup, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		hits, err := discovery.Browse(lookup)
		const warning = "Unverified discovery hints. Confirm the complete fingerprint independently before pairing."
		out.Discovery = &networkDiscovery{Candidates: append([]discovery.Candidate{}, hits...), Warning: warning}
		if err != nil {
			out.Discovery.Error = "LAN discovery unavailable."
		}
		if !machine {
			fmt.Fprintln(os.Stderr, warning)
		}
	}
	enc := json.NewEncoder(os.Stdout)
	if !machine {
		enc.SetIndent("", "  ")
	}
	return enc.Encode(out)
}
