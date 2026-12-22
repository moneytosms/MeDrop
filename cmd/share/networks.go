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
	pin := flags.String("fingerprint", "", "exact full fingerprint of the selected paired device")
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 || (*probe == "") != (*pin == "") || *browse && *probe != "" {
		return errors.New("usage: networks [--discover] | networks --probe PEER --fingerprint FULL_PIN")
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
