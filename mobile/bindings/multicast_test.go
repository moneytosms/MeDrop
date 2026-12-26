package bindings

import (
	"testing"
)

func TestSetMulticastAvailableToggle(t *testing.T) {
	t.Cleanup(func() { SetMulticastAvailable(true) })
	SetMulticastAvailable(false)
	SetMulticastAvailable(true)
	if err := SetLocalNetworks(""); err != nil {
		t.Fatalf("SetLocalNetworks clear: %v", err)
	}
}
