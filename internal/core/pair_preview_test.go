package core

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPairCardPreviewDoesNotChangeTrust(t *testing.T) {
	d := &daemon{}
	card := "deviceshare://pair?v=1&name=Preview&addr=127.0.0.1%3A40212&sha256=" + strings.Repeat("A", 64)
	for i, row := range []struct {
		value string
		code  int
	}{
		{card, http.StatusOK},
		{card + "&v=1", http.StatusBadRequest},
		{strings.Repeat("a", 1025), http.StatusBadRequest},
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/v1/pair-card/preview", strings.NewReader(`{"card":"`+row.value+`"}`))
		d.control(w, r, Peer{})
		if w.Code != row.code || len(d.data.Peers) != 0 || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("case %d: code = %d, peers = %d", i, w.Code, len(d.data.Peers))
		}
		if i == 0 && !strings.Contains(w.Body.String(), strings.Repeat("a", 64)) {
			t.Fatal("expected canonical preview response")
		}
	}
}
