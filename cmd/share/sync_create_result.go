package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"

	"deviceshare/internal/client"
)

const syncCreateResultUsage = "usage: sync --create-result RESULT_ID --peer ALIAS --fingerprint FULL_PIN"

func maybeSyncCreateResult(ctx context.Context, state string, machine bool, opts *flag.FlagSet, args []string,
	peer, pin, id string, out io.Writer) (bool, error) {
	var lookup, mixed bool
	opts.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "create-result":
			lookup = true
		case "peer", "fingerprint":
		default:
			mixed = true
		}
	})
	if !lookup {
		return false, nil
	}
	if mixed || len(args) != 0 || peer == "" || pin == "" || id == "" {
		return true, errors.New(syncCreateResultUsage)
	}
	result, err := client.LookupSyncCreateResult(ctx, state, peer, pin, id)
	if err != nil {
		return true, err
	}
	if machine {
		return true, json.NewEncoder(out).Encode(struct {
			State client.SyncCreateResultState `json:"state"`
		}{result})
	}
	if result == client.SyncCreateConfirmedCreated {
		_, err = fmt.Fprintln(out, "The recipient confirmed that the file was created. This does not confirm that it is still present.")
	} else {
		_, err = fmt.Fprintln(out, "Create result unknown. This does not mean the file was not created. Check the destination before trying again.")
	}
	return true, err
}
