//go:build linux

package main

import (
	"context"
	"strings"
	"testing"
)

func TestNativeQRLocalDisplayAndOutputBounds(t *testing.T) {
	for _, display := range []string{":0", "unix:1.0", ":100"} {
		if !nativeQRDisplay.MatchString(display) {
			t.Fatal("local display rejected")
		}
	}
	for _, display := range []string{"", "localhost:10.0", "other-host:0", "127.0.0.1:2", "unix:/tmp/fake", "/tmp/fake:0", ":0\n"} {
		if nativeQRDisplay.MatchString(display) {
			t.Fatal("nonlocal display accepted")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	out := &boundedNativeQROutput{cancel: cancel}
	if n, err := out.Write([]byte(strings.Repeat("a", 1024))); n != 1024 || err != nil {
		t.Fatal("bounded result rejected")
	}
	if n, err := out.Write([]byte("x")); n != 0 || err == nil || !out.overflow || ctx.Err() == nil || out.buffer.Len() != 1024 {
		t.Fatal("overflow failed to stop scanner")
	}
}
