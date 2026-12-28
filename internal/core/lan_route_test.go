package core

import (
	"slices"
	"testing"
)

func TestLANFirst(t *testing.T) {
	const mesh, lan, stale = "100.126.103.70:49821", "172.16.193.148:49821", "192.168.1.9:49821"
	answers := func(who string) func([]string) string {
		return func([]string) string { return who }
	}
	for name, c := range map[string]struct {
		routes []string
		who    string
		want   []string
	}{
		"wifi answers":       {[]string{mesh, stale, lan}, lan, []string{lan, mesh, stale}},
		"wifi silent":        {[]string{mesh, lan}, "", []string{mesh, lan}},
		"no wifi address":    {[]string{mesh}, lan, []string{mesh}},
		"wifi already first": {[]string{lan, mesh}, stale, []string{lan, mesh}},
	} {
		if got := lanFirst(c.routes, answers(c.who)); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
	if got := lanOnly([]string{mesh, "8.8.8.8:1", "127.0.0.1:1", "host:1", "192.168.1.2:0", lan, lan}); !slices.Equal(got, []string{lan}) {
		t.Errorf("lanOnly kept %v", got)
	}
}
