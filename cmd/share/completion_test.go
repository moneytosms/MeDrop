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
COMP_WORDS=(share daemon start "--peer-")
COMP_CWORD=3
_device_share_complete
[[ "${COMPREPLY[*]}" == "--peer-allow-cidrs --peer-block-cidrs" ]]
COMP_WORDS=(share --state "/tmp/device name" --json pair remote "")
COMP_CWORD=6
_device_share_complete
[[ "${COMPREPLY[*]}" == "start redeem status cancel export-qr" ]]
COMP_WORDS=(share clip auto "")
COMP_CWORD=3
_device_share_complete
[[ "${COMPREPLY[*]}" == "status pause resume clear select offer-source deliver-source receive-source" ]]
COMP_WORDS=(share clip auto receive-source "")
COMP_CWORD=4
_device_share_complete
[[ "${COMPREPLY[*]}" == "status enable pause read clear" ]]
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
COMP_WORDS=(share receive accept desk "--c")
COMP_CWORD=4
_device_share_complete
[[ "${COMPREPLY[*]}" == "--copy" ]]
COMP_WORDS=(share receive read message "--c")
COMP_CWORD=4
_device_share_complete || :
[[ -z "${COMPREPLY[*]}" ]]

COMP_WORDS=(share --state "/tmp/device name" watch "")
COMP_CWORD=4
_device_share_complete
[[ "${COMPREPLY[*]}" == "list add pause resume remove" ]]
COMP_WORDS=(share watch add "--")
COMP_CWORD=3
_device_share_complete
[[ "${COMPREPLY[*]}" == "--gitignore --delete --preserve-times --preserve-permissions" ]]
COMP_WORDS=(share watch add --gitignore "--pre")
COMP_CWORD=4
_device_share_complete
[[ "${COMPREPLY[*]}" == "--preserve-times --preserve-permissions" ]]
COMP_WORDS=(share watch pause "--")
COMP_CWORD=3
_device_share_complete || :
[[ -z "${COMPREPLY[*]}" ]]
COMP_WORDS=(share watch add peer "--")
COMP_CWORD=4
_device_share_complete || :
[[ -z "${COMPREPLY[*]}" ]]
COMP_WORDS=(share watch add -- "--")
COMP_CWORD=4
_device_share_complete || :
[[ -z "${COMPREPLY[*]}" ]]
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
			for _, want := range []string{clipboardAutoActions, clipboardActions, clipboardRequestActions, clipboardFormats, privatePairingActions, "allow-private", "upload-dir", "allow-file-ref", "save-png", watchActions, "gitignore", "preserve-permissions", "peer-allow-cidrs", "peer-block-cidrs"} {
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
func TestZshWatchCompletionStage(t *testing.T) {
	zsh, err := exec.LookPath("zsh")
	if err != nil {
		t.Skip("zsh not installed")
	}
	var completion strings.Builder
	if err := writeCompletion(&completion, "zsh"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ words, current, want string }{
		{"watch ''", "2", "list add pause resume remove"},
		{"watch add --", "3", "--gitignore --delete --preserve-times --preserve-permissions"},
		{"watch add --gitignore --", "4", "--gitignore --delete --preserve-times --preserve-permissions"},
		{"watch add peer --", "4", ""},
		{"watch pause --", "3", ""},
	} {
		script := "_arguments() { :; }\n_files() { :; }\ncompadd() { shift; print -r -- \"$*\"; }\nstate=arguments\nwords=(" +
			tc.words + ")\nCURRENT=" + tc.current + "\n" + completion.String()
		cmd := exec.CommandContext(t.Context(), zsh, "-f")
		cmd.Stdin = strings.NewReader(script)
		out, err := cmd.CombinedOutput()
		if err != nil || strings.TrimSpace(string(out)) != tc.want {
			t.Fatalf("words %q: err=%v out=%q, want %q", tc.words, err, out, tc.want)
		}
	}
}

func TestFishWatchCompletionStage(t *testing.T) {
	fish, err := exec.LookPath("fish")
	if err != nil {
		t.Skip("fish not installed")
	}
	var completion strings.Builder
	if err := writeCompletion(&completion, "fish"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		command string
		want    []string
	}{
		{"share --state '/tmp/device name' watch ", strings.Fields(watchActions)},
		{"share watch add --", strings.Fields(watchAddFlags)},
		{"share watch add --gitignore --", []string{"--delete", "--preserve-times", "--preserve-permissions"}},
		{"share watch pause --", nil},
		{"share watch add peer --", nil},
	} {
		script := completion.String() + "\ncomplete -C \"" + tc.command + "\"\n"
		cmd := exec.CommandContext(t.Context(), fish, "--no-config")
		cmd.Stdin = strings.NewReader(script)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("fish completion for %q: %v, %s", tc.command, err, out)
		}
		got := make(map[string]bool)
		for _, line := range strings.Split(string(out), "\n") {
			candidate, _, _ := strings.Cut(line, "\t")
			got[candidate] = true
		}
		for _, word := range append(strings.Fields(watchActions), strings.Fields(watchAddFlags)...) {
			wanted := false
			for _, want := range tc.want {
				wanted = wanted || want == word
			}
			if got[word] != wanted && !(word == "--gitignore" && len(tc.want) == 3) {
				t.Fatalf("fish completion for %q: result %q, %q should be present=%v", tc.command, out, word, wanted)
			}
		}
	}
}
