package client

import (
	"strings"
	"testing"
	"time"
)

func TestLocalSendNoticeNeedsNoIdentity(t *testing.T) {
	id := strings.Repeat("a", 64)
	n := IncomingNotice{ID: id, Peer: "Phone (LocalSend)", TransferKey: "localsend-" + id, Name: "a.txt", Kind: "file", ConflictPolicy: "rename", State: "pending", Expires: time.Now()}
	if !validIncomingNotice(n) {
		t.Fatal("LocalSend request refused")
	}
	n.TransferKey = "-" + id
	if validIncomingNotice(n) {
		t.Fatal("a request without identity must be marked as LocalSend")
	}
	n.TransferKey, n.Fingerprint = "localsend-"+id, id
	if validIncomingNotice(n) {
		t.Fatal("a LocalSend request must not carry an identity")
	}
}
