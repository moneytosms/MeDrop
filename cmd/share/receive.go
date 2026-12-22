package main

import "errors"

const receiveUsage = `usage: receive [inbox] | receive read TRANSFER_KEY | receive save TRANSFER_KEY DESTINATION
       receive accept PEER [--save-png DESTINATION | --copy]
       receive pending PEER | receive decline PEER | receive accept-pending PEER [--copy]
       receive incoming [list | approve ID | decline ID]
       receive incoming policy [list | set PEER inherit|manual|automatic]
Native incoming requests are metadata-only until an exact item is approved. Decisions are interactive.
Pending checks only; decline and accept-pending require interactive confirmation.
Accept-pending shows escaped literal text unless --copy is chosen and confirmed.
Confirmed --copy replaces the local clipboard with literal plain text without printing the payload.
Shows the inbox or explicitly pulls a clipboard offer. Only --copy writes the system clipboard.
Copy requires an active local graphical session (Wayland wl-copy, local X11 xclip, macOS or Windows console). It writes literal plain text only; no SSH or headless fallback.
Saving uses a new file only. Reading an inbox message prints text to stdout.`

// Delegate to the existing authenticated inbox and clipboard handlers so the
// same confinement, verification, no-overwrite and one-time offer rules apply.
func receiveCommand(args []string) ([]string, error) {
	switch {
	case len(args) == 0 || len(args) == 1 && args[0] == "inbox":
		return []string{"inbox"}, nil
	case len(args) == 2 && (args[0] == "read" || args[0] == "accept"):
		if args[0] == "read" {
			return []string{"inbox", "read", args[1]}, nil
		}
		return []string{"clip", "pull", args[1]}, nil
	case len(args) == 3 && args[0] == "save":
		return []string{"inbox", "save", args[1], args[2]}, nil
	case len(args) == 4 && args[0] == "accept" && args[2] == "--save-png":
		return []string{"clip", "pull", args[1], args[2], args[3]}, nil
	}
	return nil, errors.New(receiveUsage)
}
