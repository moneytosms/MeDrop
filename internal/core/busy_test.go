package core

import (
	"slices"
	"testing"
)

func TestBusyReporterSeesFirstStartAndLastEnd(t *testing.T) {
	var seen []bool
	SetBusyReporter(func(b bool) { seen = append(seen, b) })
	defer SetBusyReporter(nil)
	first, second := transferRunning(), transferRunning()
	first()
	second()
	if !slices.Equal(seen, []bool{false, true, false}) {
		t.Fatalf("reports: %v", seen)
	}
}
