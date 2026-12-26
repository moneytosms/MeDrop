package core

import (
	"testing"
)

func TestTabletIsItsOwnKind(t *testing.T) {
	SetTablet(true)
	defer SetTablet(false)
	if got := ownDevice(); got != "tablet" {
		t.Fatalf("own device = %q", got)
	}
	for in, want := range map[string]string{"phone": "phone", "tablet": "tablet", "computer": "computer", "toaster": "", "": ""} {
		if got := deviceKind(in); got != want {
			t.Fatalf("deviceKind(%q) = %q, want %q", in, got, want)
		}
	}
	for _, tc := range [][3]string{
		{"galaxy-tab-s9", "android", "tablet"},
		{"Lenovo Tab M10", "android", "tablet"},
		{"xiaomi-pad-6", "android", "tablet"},
		{"pixel-tablet", "android", "tablet"},
		{"pixel-9", "android", "phone"},
		{"stable-phone", "android", "phone"},
		{"tab-server", "linux", "computer"},
	} {
		if got := tailnetDeviceKind(tc[0], tc[1]); got != tc[2] {
			t.Fatalf("tailnetDeviceKind(%q, %q) = %q, want %q", tc[0], tc[1], got, tc[2])
		}
	}
}
