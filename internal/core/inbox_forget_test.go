package core

import (
	"testing"
	"time"
)

func TestHiddenRecordsExpireAndClear(t *testing.T) {
	now := time.Now()
	before := now.Add(-2 * time.Hour)
	d := &daemon{dir: canonicalTempDir(t), data: db{Inbox: []Item{
		{TransferKey: "a-expired-0", Dismissed: true, HiddenAt: now.Add(-hiddenKept - time.Hour).Unix(), Received: before},
		{TransferKey: "a-unstamped-0", Dismissed: true, Received: before},
		{TransferKey: "a-visible-0", Received: before},
		{TransferKey: "a-running-0", Dismissed: true, Received: before},
	}}, incomingGrants: nil}
	d.incomingApprovals = nil
	// Windows cannot remove the folder while the database is open.
	t.Cleanup(func() {
		if d.store != nil {
			_ = d.store.Close()
		}
	})
	n, err := d.forgetHiddenLocked(now, false)
	if err != nil || n != 1 || len(d.data.Inbox) != 3 || d.data.Inbox[0].HiddenAt != now.Unix() {
		t.Fatalf("expiry: forgot %d, %v, %v", n, d.data.Inbox, err)
	}
	n, err = d.forgetHiddenLocked(now, true)
	if err != nil || n != 2 || len(d.data.Inbox) != 1 || d.data.Inbox[0].TransferKey != "a-visible-0" {
		t.Fatalf("clear: forgot %d, %v, %v", n, d.data.Inbox, err)
	}
}
