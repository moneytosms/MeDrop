package discovery

import "testing"

func TestTailscaleCandidatesAreHints(t *testing.T) {
	candidates, err := parseTailscale([]byte(`{"BackendState":"Running","Peer":{
  "first":{"HostName":"Laptop","Online":true,"TailscaleIPs":["100.64.23.9","fd7a:115c:a1e0::9","8.8.8.8","127.0.0.1"]},
  "offline":{"HostName":"Other","Online":false,"TailscaleIPs":["100.65.0.23"]}}}`), 41999)
	if err != nil || len(candidates) != 2 || candidates[0].Address != "100.64.23.9:41999" || candidates[1].Address != "[fd7a:115c:a1e0::9]:41999" {
		t.Fatalf("candidates=%v err=%v", candidates, err)
	}
}
