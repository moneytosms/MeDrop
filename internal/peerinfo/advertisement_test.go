package peerinfo

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAdvertisementStrictEnumOnly(t *testing.T) {
	local := Local()
	raw, err := json.Marshal(local)
	got, decErr := Decode(raw)
	if err != nil || decErr != nil || !got.Valid() || got.Type != "generic" {
		t.Fatal("invalid local advertisement")
	}
	for _, bad := range []string{
		`{"protocol":"v1","os":"linux","device_type":"generic","capabilities":["device-info-v1"],"hostname":"secret"}`,
		`{"protocol":"v1","protocol":"v1","os":"linux","device_type":"generic","capabilities":["device-info-v1"]}`,
		`{"protocol":"v1","os":"/private/path","device_type":"generic","capabilities":["device-info-v1"]}`,
		`{"protocol":"v1","os":"linux","device_type":"personal-laptop","capabilities":["device-info-v1"]}`,
		`{"protocol":"v1","os":"linux","device_type":"generic","capabilities":["device-info-v1","private-string"]}`,
		`{"protocol":"v1","os":"linux","device_type":"generic","capabilities":["device-info-v1","device-info-v1"]}`,
		`{"protocol":"v1","os":"linux","device_type":"generic","capabilities":["native-file-v1"]}`,
		`{"protocol":"v1","os":"linux","device_type":"generic","capabilities":null}`,
		`{"protocol":"v2","os":"linux","device_type":"generic","capabilities":["device-info-v1"]}`,
		string(raw) + "{}",
		strings.Repeat(" ", MaxAdvertisementBytes) + string(raw),
	} {
		if _, err := Decode([]byte(bad)); err == nil {
			t.Fatal("invalid metadata accepted")
		}
	}
}
