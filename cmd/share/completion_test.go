package main

import (
	"os/exec"
	"strings"
	"testing"
)

func TestBashCompletionNestedActions(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not installed")
	}
	var script strings.Builder
	if err := writeCompletion(&script, "bash"); err != nil {
		t.Fatal(err)
	}
	script.WriteString(`
COMP_WORDS=(share --state "/tmp/device name" --json pair remote "")
COMP_CWORD=6
_device_share_complete
[[ "${COMPREPLY[*]}" == "start redeem status cancel" ]]
COMP_WORDS=(share clip auto "")
COMP_CWORD=3
_device_share_complete
[[ "${COMPREPLY[*]}" == "status pause resume clear select" ]]
COMP_WORDS=(share clip "re")
COMP_CWORD=2
_device_share_complete
[[ "${COMPREPLY[*]}" == "request-file requests" ]]
COMP_WORDS=(share clip requests "")
COMP_CWORD=3
_device_share_complete
[[ "${COMPREPLY[*]}" == "list dismiss send" ]]
COMP_WORDS=(share clip pull paired "--")
COMP_CWORD=4
_device_share_complete
[[ "${COMPREPLY[*]}" == "--allow-file-ref --save-png" ]]
COMP_WORDS=(share clip offer paired "--format" "h")
COMP_CWORD=5
_device_share_complete
[[ "${COMPREPLY[*]}" == "html" ]]
COMP_WORDS=(share pair remote redeem "--a")
COMP_CWORD=4
_device_share_complete
[[ "${COMPREPLY[*]}" == "--allow-private" ]]
COMP_WORDS=(share share "--u")
COMP_CWORD=2
_device_share_complete
[[ "${COMPREPLY[*]}" == "--url --upload-dir" ]]
`)
	cmd := exec.CommandContext(t.Context(), bash, "-e")
	cmd.Stdin = strings.NewReader(script.String())
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Bash completion: %v: %s", err, output)
	}
}

func TestOtherShellsAdvertiseNestedActions(t *testing.T) {
	for _, shell := range []string{"fish", "zsh"} {
		t.Run(shell, func(t *testing.T) {
			var script strings.Builder
			if err := writeCompletion(&script, shell); err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{clipboardAutoActions, clipboardActions, clipboardRequestActions, clipboardFormats, privatePairingActions, "allow-private", "upload-dir", "allow-file-ref", "save-png"} {
				if !strings.Contains(script.String(), want) {
					t.Fatalf("missing %q", want)
				}
			}
			if executable, err := exec.LookPath(shell); err == nil {
				cmd := exec.CommandContext(t.Context(), executable, "-n")
				cmd.Stdin = strings.NewReader(script.String())
				if output, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("%s syntax: %v: %s", shell, err, output)
				}
			}
		})
	}
}
