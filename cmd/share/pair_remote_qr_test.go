package main

import (
	"bytes"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"deviceshare/internal/paircard"
)

func TestRemotePairQRExportExactOffline(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("export must not contact the daemon")
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer s.Close()
	state := transferTestState(t, s)
	path := filepath.Join(t.TempDir(), "private.png")
	offer := fixtureRemotePairQR(time.Now().Add(time.Minute))
	card, err := paircard.EncodeRemoteOffer(offer)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := runRemotePairCLI(t.Context(), state, true, []string{"export-qr", path, "-"}, strings.NewReader(card+"\r\n"), &out); err != nil {
		t.Fatal(err)
	}
	if out.String() != "{\"saved\":true}\n" {
		t.Fatal("unexpected success output")
	}
	want, err := paircard.RemoteOfferPNG(offer)
	got, readErr := os.ReadFile(path)
	if err != nil || readErr != nil || !bytes.Equal(want, got) {
		t.Fatalf("different PNG from canonical card: render=%v read=%v", err, readErr)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(got))
	if err != nil || cfg.Width < 384 || cfg.Width != cfg.Height {
		t.Fatal("invalid stored PNG")
	}
	info, err := os.Stat(path)
	if err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatal("QR not created with private permissions")
	}
	if err := runRemotePairCLI(t.Context(), state, true, []string{"export-qr", path, "-"}, strings.NewReader(card), &out); err == nil {
		t.Fatal("allowed overwrite")
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, after) {
		t.Fatal("original QR changed")
	}
	dangling := filepath.Join(filepath.Dir(path), "dangling.png")
	target := filepath.Join(filepath.Dir(path), "not-created.png")
	if err := os.Symlink(target, dangling); err != nil {
		t.Skip("symlinks unavailable")
	}
	if err := runRemotePairCLI(t.Context(), state, false, []string{"export-qr", dangling, "-"}, strings.NewReader(card), &out); err == nil {
		t.Fatal("allowed replacing a final symlink")
	}
	if actual, err := os.Readlink(dangling); err != nil || actual != target {
		t.Fatal("final symlink changed")
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("symlink target created")
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 2 {
		t.Fatal("unexpected temporary QR or file")
	}
}

func TestRemotePairQRExportRejectsInertly(t *testing.T) {
	valid := fixtureRemotePairQR(time.Now().Add(time.Minute))
	card, _ := paircard.EncodeRemoteOffer(valid)
	v1, _ := paircard.Encode(valid.Identity)
	v2, _ := paircard.EncodeOffer(paircard.OfferCard{Identity: valid.Identity, Code: valid.Code, ExpiresAt: valid.ExpiresAt})
	expired, _ := paircard.EncodeRemoteOffer(fixtureRemotePairQR(time.Now().Add(-time.Minute)))
	for _, tc := range []struct{ name, raw string }{
		{"invalid", "deviceshare://pair?token=" + valid.Code},
		{"v1", v1}, {"v2", v2}, {"expired", expired},
		{"multiple", card + "\n" + card}, {"oversized", strings.Repeat("X", paircard.MaxCard+3)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			var out bytes.Buffer
			err := exportRemotePairQR(false, []string{filepath.Join(dir, "out"), "-"}, strings.NewReader(tc.raw), &out)
			if err == nil || strings.Contains(err.Error(), valid.Code) || out.Len() != 0 {
				t.Fatal("failure was not sanitized or rejected")
			}
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
				t.Fatal("invalid input wrote files")
			}
		})
	}
	var out bytes.Buffer
	if err := exportRemotePairQR(false, []string{"out", card}, strings.NewReader(""), &out); err == nil || strings.Contains(err.Error(), valid.Code) {
		t.Fatal("argv credential accepted or printed")
	}
}

func fixtureRemotePairQR(expiry time.Time) paircard.RemoteOfferCard {
	return paircard.RemoteOfferCard{
		Identity:     paircard.Card{Name: "Fixture", Address: "192.168.1.12:9876", Fingerprint: strings.Repeat("a", 64)},
		ClaimAddress: "192.168.1.12:9877", Code: "ABCDE-FG234", ExpiresAt: expiry,
	}
}

func TestRemotePairQRCompletion(t *testing.T) {
	for _, shell := range []string{"bash", "zsh", "fish"} {
		var buf bytes.Buffer
		if err := writeCompletion(&buf, shell); err != nil || !strings.Contains(buf.String(), "start redeem status cancel export-qr") {
			t.Errorf("private export action missing in %s completion", shell)
		}
	}
}
