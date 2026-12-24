package discovery

import "testing"

func TestDecodeSharedTailscaleBounds(t *testing.T) {
	for _, bad := range []string{
		`{"candidates":null}`,
		`{"candidates":[{"name":"Laptop","address":"8.8.8.8:49821"}]}`,
		`{"candidates":[{"name":"Laptop","address":"100.64.2.1:443"}]}`,
		`{"candidates":[{"name":"Laptop","address":"100.64.2.1:49821","key":"secret"}]}`,
		`{"candidates":[{"name":"Laptop\n","address":"100.64.2.1:49821"}]}`,
		`{"candidates":[{"name":"Laptop","address":"100.64.2.1:49821","alternate_addresses":["100.64.2.1:49821"]}]}`,
	} {
		if _, e := DecodeSharedTailscaleHints([]byte(bad)); e == nil {
			t.Fatal("accepted", bad)
		}
	}
	good := `{"candidates":[{"name":"Laptop","address":"100.64.2.1:49821","alternate_addresses":["[fd7a:115c:a1e0::2]:49821"]}]}`
	if v, e := DecodeSharedTailscaleHints([]byte(good)); e != nil || len(v.Candidates) != 1 {
		t.Fatal(v, e)
	}
}
