package main

import "errors"

const trustActions = "list groups revoke favorite unfavorite set-group remove-group blocked block unblock"

const trustUsage = `usage: share trust list | groups | revoke NAME | favorite NAME | unfavorite NAME |
       share trust set-group GROUP PEER... | remove-group GROUP
       share trust blocked | block NAME FULL_PIN | unblock FULL_PIN REVISION
Block and unblock require exact interactive review; unblock does not trust or resume work.
List shows paired devices, not whether they are online. Groups shows saved groups and favorites.
To pair a new device, verify its full fingerprint out of band, then run:
  share pair NAME HOST:PORT VERIFIED_FINGERPRINT
Repeat on the other device. Discovery and scanning a card do not grant trust.`

// trustCommand maps user actions to the existing explicit control commands.
// Dispatching those commands preserves their authorization, request shapes,
// output and error handling without creating another way to grant trust.
func trustCommand(args []string) ([]string, error) {
	if len(args) == 0 {
		return nil, errors.New(trustUsage)
	}
	switch args[0] {
	case "list":
		if len(args) == 1 {
			return []string{"peers"}, nil
		}
	case "groups":
		if len(args) == 1 {
			return []string{"peer-book"}, nil
		}
	case "revoke":
		if len(args) == 2 {
			return args, nil
		}
	case "favorite", "unfavorite", "remove-group":
		if len(args) == 2 {
			return append([]string{"peer-book"}, args...), nil
		}
	case "set-group":
		if len(args) >= 3 {
			return append([]string{"peer-book"}, args...), nil
		}
	}
	return nil, errors.New(trustUsage)
}
