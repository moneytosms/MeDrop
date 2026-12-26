package devicename

import "testing"

func TestPrettyHostname(t *testing.T) {
	for in, want := range map[string]string{
		"": "",
		"CHASSIS=laptop\nPRETTY_HOSTNAME=\"Asha's Laptop\"\n": "Asha's Laptop",
		"PRETTY_HOSTNAME=pontus":                              "pontus",
		"PRETTY_HOSTNAME='Living room'":                       "Living room",
		"PRETTY_HOSTNAME=\"broken":                            "broken",
		"PRETTY_HOSTNAME=":                                    "",
	} {
		if got := prettyHostname(in); got != want {
			t.Errorf("prettyHostname(%q) = %q, want %q", in, got, want)
		}
	}
	if Name() == "" {
		t.Error("no name for this computer")
	}
}
