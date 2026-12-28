package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestDownloadUpdateKeepsOnlyWhatMatches(t *testing.T) {
	const asset = "MeDrop-android.apk"
	body := strings.Repeat("new version ", 5000)
	sum := sha256.Sum256([]byte(body))
	good := hex.EncodeToString(sum[:])
	sums := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.9.1/SHA256SUMS":
			_, _ = io.WriteString(w, sums)
		case "/v1.9.1/" + asset:
			_, _ = io.WriteString(w, body)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	old := releaseDownloadURL
	releaseDownloadURL = server.URL
	defer func() { releaseDownloadURL = old }()
	d := &daemon{dir: t.TempDir()}

	sums = strings.Repeat("0", 64) + "  other.zip\n" + good + "  " + asset + "\n"
	path, err := d.downloadUpdate(context.Background(), "1.9.1", asset)
	if err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(path); err != nil || string(raw) != body {
		t.Fatal("wrong content", err)
	}
	for name, list := range map[string]string{
		"wrong sum": strings.Repeat("0", 64) + "  " + asset + "\n",
		"not there": good + "  other.apk\n",
		"twice":     good + "  " + asset + "\n" + good + "  " + asset + "\n",
		"not a sum": "abc  " + asset + "\n",
	} {
		sums = list
		if _, err := d.downloadUpdate(context.Background(), "1.9.1", asset); err == nil {
			t.Fatal(name, "accepted")
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal(name, "left the file behind")
		}
	}
	sums = good + "  " + asset + "\n"
	if _, err := d.downloadUpdate(context.Background(), "9.9.9", asset); err == nil {
		t.Fatal("missing release accepted")
	}
}

func TestUpdateDownloadRefusesOddVersions(t *testing.T) {
	d := &daemon{dir: t.TempDir()}
	for _, body := range []string{`{"version":"../1"}`, `{"version":""}`, `{"version":"1.2.3","asset":"x"}`} {
		w := httptest.NewRecorder()
		d.controlUpdateDownload(w, httptest.NewRequest("POST", "/v1/update/download", strings.NewReader(body)))
		if w.Code != http.StatusBadRequest {
			t.Fatal(body, w.Code)
		}
	}
}
