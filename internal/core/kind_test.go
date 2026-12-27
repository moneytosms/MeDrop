package core

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestChoosingAServerStartsReceivingFromOwnDevices(t *testing.T) {
	d := &daemon{dir: t.TempDir(), jobCancels: map[string]context.CancelFunc{}}
	cleanupFixtureStore(t, d)
	set := func(body string) int {
		w := httptest.NewRecorder()
		d.controlSelfKind(w, httptest.NewRequest(http.MethodPost, "/v1/self/kind", strings.NewReader(body)))
		return w.Code
	}
	if code := set(`{"kind":"toaster"}`); code != http.StatusBadRequest {
		t.Fatalf("unknown kind: %d", code)
	}
	if code := set(`{"kind":""}`); code != http.StatusOK || !d.data.Config.SetupSkipped || d.data.Config.SelfKind != "" {
		t.Fatalf("skip: %d, %+v", code, d.data.Config)
	}
	if code := set(`{"kind":"laptop"}`); code != http.StatusOK || d.data.Config.Visibility != "" {
		t.Fatalf("laptop: %d, visibility %q", code, d.data.Config.Visibility)
	}
	if code := set(`{"kind":"server"}`); code != http.StatusOK || d.data.Config.Visibility != "mine" {
		t.Fatalf("server: %d, visibility %q", code, d.data.Config.Visibility)
	}
	d.data.Config.Visibility = "off"
	if set(`{"kind":"nas"}`); d.data.Config.Visibility != "off" {
		t.Fatal("overrode a choice already made")
	}
}
