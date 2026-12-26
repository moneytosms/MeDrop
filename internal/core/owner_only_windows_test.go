package core

import (
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// ownerOnly checks who may open a private file. Windows has no file modes:
// files take over the rules of the user's own folder they are in.
func ownerOnly(t *testing.T, path string) {
	t.Helper()
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	rules := sd.String()
	if !strings.Contains(rules, "(A;") {
		t.Fatalf("no rules: %s", rules)
	}
	for _, everyone := range []string{";WD)", ";BU)", ";AU)", ";BG)", ";AN)", ";IU)"} {
		if strings.Contains(rules, everyone) {
			t.Fatalf("others may open it: %s", rules)
		}
	}
}
