package remote

// Checked on 2026-12-26: each accepts short-lived events from anyone, without
// an account, payment or sign-in, and each is run by someone else. Any three
// of the five overlap with any other three, so two devices always share one.
var defaultRelays = []string{
	"wss://relay.damus.io",
	"wss://nos.lol",
	"wss://relay.primal.net",
	"wss://offchain.pub",
	"wss://relay.nostr.net",
}

// These only answer the question "which address do you see".
var defaultSTUN = []string{"stun.cloudflare.com:3478", "stun.l.google.com:19302"}

const relaysAtOnce = 3
