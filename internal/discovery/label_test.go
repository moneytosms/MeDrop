package discovery

import (
	"strings"
	"testing"

	"github.com/miekg/dns"
)

// A name set by the owner arrives unchanged on the other device.
func TestDeviceNamesSurviveTheNetwork(t *testing.T) {
	for _, name := range []string{"Helios", "Asha's Galaxy Tab S9+", "Büro (2)", "小米平板 6", "Maya’s iPad", "हिन्दी टैबलेट", "Tom & Jo"} {
		if got := DisplayLabel(name); got != name {
			t.Errorf("DisplayLabel(%q) = %q", name, got)
		}
		msg := new(dns.Msg)
		msg.Answer = []dns.RR{&dns.TXT{Hdr: dns.RR_Header{Name: "x.local.", Rrtype: dns.TypeTXT, Class: dns.ClassINET, Ttl: 1}, Txt: []string{"label=" + name}}}
		raw, err := msg.Pack()
		if err != nil {
			t.Fatal(err)
		}
		var back dns.Msg
		if err := back.Unpack(raw); err != nil {
			t.Fatal(err)
		}
		label := unescapeTXT(strings.TrimPrefix(back.Answer[0].(*dns.TXT).Txt[0], "label="))
		if label != name || !cleanLabel(label) {
			t.Errorf("%q arrived as %q", name, label)
		}
	}
	for in, want := range map[string]string{"Mac.local": "Mac", "a\x1b[31m/b": "a 31m b", "<script>": "script", "  ": "Device", "‮evil": "evil"} {
		if got := DisplayLabel(in); got != want {
			t.Errorf("DisplayLabel(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{`a\`: `a\`, `\999`: "999", `\12`: "12", `\\`: `\`, `\195\188`: "ü"} {
		if got := unescapeTXT(in); got != want {
			t.Errorf("unescapeTXT(%q) = %q, want %q", in, got, want)
		}
	}
}
