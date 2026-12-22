package core

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestManagedDiscoveryDefaultDisabledAndReadOnly(t *testing.T) {
	a, _ := startDaemonPair(t)
	beforeCode, before := callControl(a, "GET", "/v1/peers", nil)
	code, raw := callControl(a, "GET", "/v1/discovery", nil)
	var status struct {
		Enabled, Advertising bool
		Candidates           []any
	}
	if beforeCode != 200 || code != 200 || json.Unmarshal(raw, &status) != nil || status.Enabled || status.Advertising || status.Candidates == nil || len(status.Candidates) != 0 {
		t.Fatalf("unexpected default managed discovery: %d %s", code, raw)
	}
	unauth := *a
	unauth.token = "invalid"
	if code, _ = callControl(&unauth, "GET", "/v1/discovery", nil); code != 403 {
		t.Fatal("unauthenticated cache readable")
	}
	if code, _ = callControl(a, "POST", "/v1/discovery", []byte(`{"interface":"*"}`)); code != 404 {
		t.Fatal("unexpected runtime activation")
	}
	if code, after := callControl(a, "GET", "/v1/peers", nil); code != 200 || !bytes.Equal(before, after) {
		t.Fatal("discovery changed paired peers")
	}
}

func TestManagedDiscoveryFailsClosedBeforeBinding(t *testing.T) {
	for _, endpoint := range []string{"127.0.0.1:47101", "0.0.0.0:47101", "8.8.8.8:47101", "[fd00::1]:47101", "192.168.1.10:0"} {
		if err := RunWithDiscovery(t.Context(), t.TempDir(), endpoint, "fixture", "missing-iface"); err == nil {
			t.Fatalf("unsafe listener accepted: %s", endpoint)
		}
	}
}
