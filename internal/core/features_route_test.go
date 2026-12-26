package core

import (
	"net/http"
	"strings"
	"testing"
)

// Each route answers once: nothing may be added after its own reply.
func TestFeatureRoutesAnswerOnce(t *testing.T) {
	a, _ := startDaemonPair(t)
	for _, path := range []string{"/v1/listening", "/v1/visibility", "/v1/remote", "/v1/guest", "/v1/localsend/send"} {
		if _, body := callControl(a, http.MethodGet, path, nil); strings.Contains(string(body), "404 page not found") {
			t.Errorf("%s fell through to not found: %s", path, body)
		}
	}
}
