package core

import (
	"strings"
	"testing"
)

func TestLocalCreateResultConfirmationRequiresOneExactState(t *testing.T) {
	for _, body := range []string{
		`{"state":"unknown","state":"confirmed_created"}`,
		`{"state":"confirmed_created","state":"unknown"}`,
		`{"State":"confirmed_created"}`, `{"state":"confirmed_created"}{}`,
		`{"state":"confirmed_created","extra":"ignored"}`, `{}`,
	} {
		var state string
		if exactCreateResultFields(strings.NewReader(body), map[string]*string{"state": &state}) {
			t.Fatalf("accepted malformed confirmation %s", body)
		}
	}
	var state string
	if !exactCreateResultFields(strings.NewReader(`{"state":"confirmed_created"}`), map[string]*string{"state": &state}) ||
		state != "confirmed_created" {
		t.Fatal("rejected an exact positive receipt")
	}
}
