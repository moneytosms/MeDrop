package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

const commands = "visibility internet clipboard kind phone status devices peers trust peer-book transfers discover inbox receive queue pair revoke send send-group text url clip stop tui share sync sync-grants watch scp rsync doctor version completion networks config history daemon"

const nativeSyncFlags = "--review-create --apply-create --create-as --apply-create-batch --create-file --create-result --fingerprint --dry-run --peer --grant --include-hidden --ignore-file --exclude --gitignore --delete --preserve-times --preserve-permissions"
const watchActions = "list add pause resume remove"
const watchAddFlags = "--gitignore --delete --preserve-times --preserve-permissions"
const syncGrantFlags = "--allow-delete --allow-metadata --revision"
const clipboardAutoActions = "status pause resume clear select offer-source deliver-source receive-source"
const clipboardReceiveSourceActions = "status enable pause read clear"
const clipboardActions = "push offer offer-png offer-file-ref cancel pull request-file requests history auto"
const clipboardRequestActions = "list dismiss send"
const clipboardFormats = "text html url"
const privatePairingActions = "start redeem status cancel export-qr"
const browserShareFlags = "--text --url --listen --cert --key --qr --download-limit --upload-dir"

func complete(shell string) error {
	return writeCompletion(os.Stdout, shell)
}

func writeCompletion(out io.Writer, shell string) error {
	switch shell {
	case "bash":
		fmt.Fprintf(out, `_device_share_complete() {
  local current="${COMP_WORDS[COMP_CWORD]}" word options='%s --state --json --help'
  local skip_next= i j
  (( COMP_CWORD > 0 )) || return
  for ((i=1; i<COMP_CWORD; i++)); do
    word="${COMP_WORDS[i]}"
    if [[ -n "$skip_next" ]]; then skip_next=; continue; fi
    case "$word" in
      --state|-state) skip_next=1 ;;
      -*) ;;
      visibility) options='everyone mine off'; break ;;
      internet) options='on off'; break ;;
      clipboard) options='on off'; break ;;
      phone) options='open status close'; break ;;
      daemon)
        options='start stop status'
        if (( COMP_CWORD > i+1 )); then
          options=
          if [[ "${COMP_WORDS[i+1]}" == start ]]; then options='--state --listen --name --discovery-interface --peer-allow-cidrs --peer-block-cidrs --foreground'; fi
        fi
        break ;;
      discover) options='--managed'; break ;;
      networks) options='--discover --probe --device-info --fingerprint --tailscale --tailscale-grants --tailscale-share --tailscale-unshare --tailscale-from'; break ;;
      history) options='list delete clear'; break ;;
      clip)
        options='%s'
        if (( COMP_CWORD > i+1 )); then
          case "${COMP_WORDS[i+1]}" in
            auto)
              options='%s'
              if (( COMP_CWORD > i+2 )); then options=; (( COMP_CWORD == i+3 )) && [[ "${COMP_WORDS[i+2]}" == receive-source ]] && options='%s'; fi ;;
            history) options='list delete clear' ;;
            requests) options=; (( COMP_CWORD == i+2 )) && options='%s' ;;
            offer)
              options=
              if (( COMP_CWORD == i+3 )); then options='--format'
              elif (( COMP_CWORD == i+4 )) && [[ "${COMP_WORDS[i+3]}" == --format ]]; then options='%s'
              fi ;;
            pull) options=; (( COMP_CWORD == i+3 )) && options='--allow-file-ref --save-png' ;;
            *) options= ;;
          esac
        fi
        break ;;
      pair)
        options='remote inspect'
        if (( COMP_CWORD > i+1 )); then
          options=
          if [[ "${COMP_WORDS[i+1]}" == remote ]]; then
            if (( COMP_CWORD == i+2 )); then
              options='%s'
            elif [[ "${COMP_WORDS[i+2]}" == start || "${COMP_WORDS[i+2]}" == redeem ]]; then
              options='--allow-private'
            fi
          fi
        fi
        break ;;
      send) options='--include-hidden --snapshot --fingerprint'; break ;;
      share) options='%s'; break ;;
      inbox)
        options=
        if (( COMP_CWORD == i+1 )); then options='read save dismiss forward archived restore'
        elif [[ "${COMP_WORDS[i+1]}" == forward ]]; then
          if (( COMP_CWORD == i+3 )); then options='--digest'
          elif (( COMP_CWORD == i+5 )) && [[ "${COMP_WORDS[i+3]}" == --digest ]]; then options='--peer'
          elif (( COMP_CWORD == i+7 )) && [[ "${COMP_WORDS[i+5]}" == --peer ]]; then options='--fingerprint'
          elif (( COMP_CWORD == i+9 )) && [[ "${COMP_WORDS[i+7]}" == --fingerprint ]]; then options='--yes'
          fi
        elif [[ "${COMP_WORDS[i+1]}" == dismiss || "${COMP_WORDS[i+1]}" == restore ]]; then
          if (( COMP_CWORD == i+3 )); then options='--digest'
          elif (( COMP_CWORD == i+5 )) && [[ "${COMP_WORDS[i+3]}" == --digest ]]; then options='--yes'
          fi
        fi
        break ;;
      receive)
        options='inbox read save accept pending decline accept-pending incoming'
        if (( COMP_CWORD > i+1 )); then
          options=
          if (( COMP_CWORD == i+3 )) && [[ "${COMP_WORDS[i+1]}" == accept ]]; then
            options='--save-png --copy'
          elif (( COMP_CWORD == i+3 )) && [[ "${COMP_WORDS[i+1]}" == accept-pending ]]; then
            options='--copy'
          elif (( COMP_CWORD == i+2 )) && [[ "${COMP_WORDS[i+1]}" == incoming ]]; then
            options='list approve decline policy'
          fi
        fi
        break ;;
      transfers) options='list cancel retry pause resume discard prioritize expire --peer --status'; break ;;
      config)
        options=
        if (( COMP_CWORD == i+1 )); then options='show get set receive-folder'
        elif (( COMP_CWORD == i+3 )) && [[ "${COMP_WORDS[i+1]}" == receive-folder ]]; then options='--set --clear'
        fi
        break ;;
      watch)
        options='%s'
        if (( COMP_CWORD > i+1 )); then
          options=
          if [[ "${COMP_WORDS[i+1]}" == add ]]; then
            options='%s'
            for ((j=i+2; j<COMP_CWORD; j++)); do
              case "${COMP_WORDS[j]}" in
                --|-|[^-]*) options=; break ;;
              esac
            done
          fi
        fi
        break ;;
      sync) options='%s'; break ;;
      sync-grants) options='add revoke %s'; break ;;
      trust) options='%s'; break ;;
      *) return ;;
    esac
  done
  COMPREPLY=($(compgen -W "$options" -- "$current"))
}
complete -o bashdefault -o default -F _device_share_complete share
`, commands, clipboardActions, clipboardAutoActions, clipboardReceiveSourceActions, clipboardRequestActions, clipboardFormats, privatePairingActions, browserShareFlags, watchActions, watchAddFlags, nativeSyncFlags, syncGrantFlags, trustActions)
	case "zsh":
		fmt.Fprintf(out, "#compdef share\n_arguments '1:command:(%s)' '*::argument:->arguments'\n", commands)
		fmt.Fprintf(out, "if [[ $state == arguments ]]; then\n  case $words[1] in\n    visibility) compadd -- everyone mine off ;;\n    internet) compadd -- on off ;;\n    clipboard) compadd -- on off ;;\n    phone) compadd -- open status close ;;\n    daemon)\n      if (( CURRENT == 2 )); then compadd -- start stop status\n      elif [[ $words[2] == start ]]; then compadd -- --state --listen --name --discovery-interface --peer-allow-cidrs --peer-block-cidrs --foreground\n      fi ;;\n    discover) compadd -- --managed ;;\n    networks) compadd -- --discover --probe --device-info --fingerprint --tailscale --tailscale-grants --tailscale-share --tailscale-unshare --tailscale-from ;;\n    history) compadd -- list delete clear ;;\n    clip)\n      case $words[2] in\n        auto) if (( CURRENT == 3 )); then compadd -- %s; elif (( CURRENT == 4 )) && [[ $words[3] == receive-source ]]; then compadd -- %s; fi ;;\n        history) compadd -- list delete clear ;;\n        requests) (( CURRENT == 3 )) && compadd -- %s ;;\n        offer)\n          if (( CURRENT == 4 )); then compadd -- --format\n          elif (( CURRENT == 5 )) && [[ $words[4] == --format ]]; then compadd -- %s\n          fi ;;\n        pull) (( CURRENT == 4 )) && compadd -- --allow-file-ref --save-png ;;\n        *) (( CURRENT == 2 )) && compadd -- %s ;;\n      esac ;;\n    pair)\n      case $words[2]:$words[3] in\n        remote:) compadd -- %s ;;\n        remote:start|remote:redeem) compadd -- --allow-private ;;\n        :) compadd -- remote inspect ;;\n      esac ;;\n    send) compadd -- --include-hidden --snapshot --fingerprint; _files ;;\n    share) compadd -- %s; _files ;;\n    inbox)\n      if (( CURRENT == 2 )); then compadd -- read save dismiss forward archived restore\n      elif [[ $words[2] == forward ]]; then\n        if (( CURRENT == 4 )); then compadd -- --digest\n        elif (( CURRENT == 6 )) && [[ $words[4] == --digest ]]; then compadd -- --peer\n        elif (( CURRENT == 8 )) && [[ $words[6] == --peer ]]; then compadd -- --fingerprint\n        elif (( CURRENT == 10 )) && [[ $words[8] == --fingerprint ]]; then compadd -- --yes\n        fi\n      elif [[ $words[2] == dismiss || $words[2] == restore ]]; then\n        if (( CURRENT == 4 )); then compadd -- --digest\n        elif (( CURRENT == 6 )) && [[ $words[4] == --digest ]]; then compadd -- --yes\n        fi\n      fi ;;\n    receive)\n      if (( CURRENT == 2 )); then compadd -- inbox read save accept pending decline accept-pending incoming\n      elif (( CURRENT == 4 )) && [[ $words[2] == accept ]]; then compadd -- --save-png --copy\n      elif (( CURRENT == 4 )) && [[ $words[2] == accept-pending ]]; then compadd -- --copy\n      elif (( CURRENT == 3 )) && [[ $words[2] == incoming ]]; then compadd -- list approve decline policy\n      fi ;;\n    transfers) compadd -- list cancel retry pause resume discard prioritize expire --peer --status ;;\n    config) if (( CURRENT == 2 )); then compadd -- show get set receive-folder; elif (( CURRENT == 4 )) && [[ $words[2] == receive-folder ]]; then compadd -- --set --clear; elif (( CURRENT == 5 )) && [[ $words[4] == --set ]]; then _directories; fi ;;\n    watch)\n      if (( CURRENT == 2 )); then\n        compadd -- %s\n      elif [[ $words[2] == add ]]; then\n        local n\n        local -i watch_flags=1\n        for ((n=3; n<CURRENT; n++)); do\n          case $words[n] in\n            --|-|[^-]*) watch_flags=0; break ;;\n          esac\n        done\n        (( watch_flags )) && compadd -- %s\n        _files\n      fi ;;\n    sync) compadd -- %s; _files ;;\n    sync-grants) compadd -- add revoke %s; _files ;;\n    trust) compadd -- %s ;;\n    *) _files ;;\n  esac\nfi\n", clipboardAutoActions, clipboardReceiveSourceActions, clipboardRequestActions, clipboardFormats, clipboardActions, privatePairingActions, browserShareFlags, watchActions, watchAddFlags, nativeSyncFlags, syncGrantFlags, trustActions)
	case "fish":
		for _, c := range strings.Fields(commands) {
			fmt.Fprintf(out, "complete -c share -n '__fish_use_subcommand' -a %s\n", c)
		}
		fmt.Fprintln(out, "complete -c share -l state -r")
		fmt.Fprintln(out, "complete -c share -l json")
		fmt.Fprintln(out, "complete -c share -n '__fish_seen_subcommand_from visibility' -a 'everyone mine off'")
		fmt.Fprintln(out, "complete -c share -n '__fish_seen_subcommand_from internet' -a 'on off'")
		fmt.Fprintln(out, "complete -c share -n '__fish_seen_subcommand_from clipboard' -a 'on off'")
		fmt.Fprintln(out, "complete -c share -n '__fish_seen_subcommand_from phone' -a 'open status close'")
		fmt.Fprintln(out, "complete -c share -n '__fish_seen_subcommand_from daemon' -a 'start stop status'")
		fmt.Fprintln(out, "complete -c share -n '__fish_seen_subcommand_from send' -l snapshot")
		fmt.Fprintln(out, "complete -c share -n '__fish_seen_subcommand_from send' -l fingerprint -r")
		fmt.Fprintln(out, "complete -c share -n '__fish_seen_subcommand_from send' -l include-hidden")
		fmt.Fprintln(out, "complete -c share -n '__fish_seen_subcommand_from daemon; and __fish_seen_subcommand_from start' -l discovery-interface -r")
		fmt.Fprintln(out, "complete -c share -n '__fish_seen_subcommand_from daemon; and __fish_seen_subcommand_from start' -l peer-allow-cidrs -r -l peer-block-cidrs -r")
		fmt.Fprintln(out, "complete -c share -n '__fish_seen_subcommand_from discover' -l managed")
		fmt.Fprintln(out, "complete -c share -n '__fish_seen_subcommand_from networks' -l discover")
		fmt.Fprintln(out, "complete -c share -n '__fish_seen_subcommand_from networks' -l probe -r")
		fmt.Fprintln(out, "complete -c share -n '__fish_seen_subcommand_from networks' -l device-info -r")
		fmt.Fprintln(out, "complete -c share -n '__fish_seen_subcommand_from networks' -l fingerprint -r")
		for _, flag := range []string{"tailscale", "tailscale-grants", "tailscale-share", "tailscale-unshare", "tailscale-from"} {
			fmt.Fprintf(out, "complete -c share -n '__fish_seen_subcommand_from networks' -l %s\n", flag)
		}
		fmt.Fprintln(out, "complete -c share -n '__fish_seen_subcommand_from history' -a 'list delete clear'")
		fmt.Fprintln(out, `function __device_share_watch_stage
    set -l words (commandline -opc)
    if test (count $words) -eq 0
        return 1
    end
    set -e words[1]
    while test (count $words) -gt 0
        switch $words[1]
            case --state -state
                test (count $words) -ge 2; or return 1
                set -e words[1..2]
            case '--state=*' '-state=*' --json -json '--json=*' '-json=*'
                set -e words[1]
            case '*'
                break
        end
    end
    test (count $words) -gt 0; and test "$words[1]" = watch; or return 1
    set -e words[1]
    if test "$argv[1]" = actions
        test (count $words) -eq 0
        return $status
    end
    test (count $words) -gt 0; and test "$words[1]" = add; or return 1
    set -e words[1]
    for arg in $words
        if contains -- "$arg" -- -
            return 1
        end
        string match -q -- '-*' "$arg"; or return 1
    end
    return 0
end`)
		fmt.Fprintf(out, "complete -c share -n '__device_share_watch_stage actions' -a '%s'\n", watchActions)
		for _, flag := range strings.Fields(watchAddFlags) {
			fmt.Fprintf(out, "complete -c share -n '__device_share_watch_stage add' -l %s\n", strings.TrimPrefix(flag, "--"))
		}
		fmt.Fprintf(out, "complete -c share -n '__fish_seen_subcommand_from clip; and not __fish_seen_subcommand_from %s' -a '%s'\n", clipboardActions, clipboardActions)
		fmt.Fprintf(out, "complete -c share -n '__fish_seen_subcommand_from clip; and __fish_seen_subcommand_from requests; and not __fish_seen_subcommand_from %s' -a '%s'\n", clipboardRequestActions, clipboardRequestActions)
		fmt.Fprintf(out, "complete -c share -n '__fish_seen_subcommand_from clip; and __fish_seen_subcommand_from offer' -l format -r -a '%s'\n", clipboardFormats)
		fmt.Fprintln(out, "complete -c share -n '__fish_seen_subcommand_from clip; and __fish_seen_subcommand_from pull' -l allow-file-ref")
		fmt.Fprintln(out, "complete -c share -n '__fish_seen_subcommand_from clip; and __fish_seen_subcommand_from pull' -l save-png -r")
		fmt.Fprintf(out, "complete -c share -n '__fish_seen_subcommand_from clip; and __fish_seen_subcommand_from auto; and not __fish_seen_subcommand_from %s' -a '%s'\n", clipboardAutoActions, clipboardAutoActions)
		fmt.Fprintf(out, "complete -c share -n '__fish_seen_subcommand_from clip; and __fish_seen_subcommand_from auto; and __fish_seen_subcommand_from receive-source; and not __fish_seen_subcommand_from %s' -a '%s'\n", clipboardReceiveSourceActions, clipboardReceiveSourceActions)
		fmt.Fprintln(out, "complete -c share -n '__fish_seen_subcommand_from pair; and not __fish_seen_subcommand_from remote inspect' -a 'remote inspect'")
		fmt.Fprintf(out, "complete -c share -n '__fish_seen_subcommand_from pair; and __fish_seen_subcommand_from remote; and not __fish_seen_subcommand_from %s' -a '%s'\n", privatePairingActions, privatePairingActions)
		fmt.Fprintln(out, "complete -c share -n '__fish_seen_subcommand_from pair; and __fish_seen_subcommand_from remote; and __fish_seen_subcommand_from start redeem' -l allow-private")
		// The first share is the command name and is excluded by the helper.
		for _, flag := range strings.Fields(browserShareFlags) {
			fmt.Fprintf(out, "complete -c share -n '__fish_seen_subcommand_from share' -l %s -r\n", strings.TrimPrefix(flag, "--"))
		}
		fmt.Fprintln(out, "complete -c share -n '__fish_seen_subcommand_from inbox; and not __fish_seen_subcommand_from read save dismiss forward archived restore' -a 'read save dismiss forward archived restore'")
		fmt.Fprintln(out, "complete -c share -n '__fish_seen_subcommand_from inbox; and __fish_seen_subcommand_from dismiss forward restore' -l digest -r")
		fmt.Fprintln(out, "complete -c share -n '__fish_seen_subcommand_from inbox; and __fish_seen_subcommand_from dismiss forward restore' -l yes")
		fmt.Fprintln(out, "complete -c share -n '__fish_seen_subcommand_from inbox; and __fish_seen_subcommand_from forward' -l peer -r")
		fmt.Fprintln(out, "complete -c share -n '__fish_seen_subcommand_from inbox; and __fish_seen_subcommand_from forward' -l fingerprint -r")
		fmt.Fprintln(out, "complete -c share -n '__fish_seen_subcommand_from receive' -a 'inbox read save accept pending decline accept-pending incoming'")
		fmt.Fprintln(out, "complete -c share -n '__fish_seen_subcommand_from receive; and __fish_seen_subcommand_from incoming' -a 'list approve decline policy'")
		fmt.Fprintln(out, "complete -c share -n '__fish_seen_subcommand_from receive; and __fish_seen_subcommand_from accept accept-pending' -l copy")
		fmt.Fprintln(out, "complete -c share -n '__fish_seen_subcommand_from receive; and __fish_seen_subcommand_from accept' -l save-png -r")
		fmt.Fprintln(out, "complete -c share -n '__fish_seen_subcommand_from transfers' -a 'list cancel retry pause resume discard prioritize expire'")
		fmt.Fprintln(out, "complete -c share -n '__fish_seen_subcommand_from transfers' -l peer -r")
		fmt.Fprintln(out, "complete -c share -n '__fish_seen_subcommand_from transfers' -l status -r")
		fmt.Fprintln(out, "complete -c share -n '__fish_seen_subcommand_from config' -a 'show get set receive-folder'")
		fmt.Fprintln(out, "complete -c share -n '__fish_seen_subcommand_from config; and __fish_seen_subcommand_from receive-folder' -l set -r")
		fmt.Fprintln(out, "complete -c share -n '__fish_seen_subcommand_from config; and __fish_seen_subcommand_from receive-folder' -l clear")
		fmt.Fprintf(out, "complete -c share -n '__fish_seen_subcommand_from trust' -a '%s'\n", trustActions)
		for _, entry := range []struct{ command, flags string }{{"sync", nativeSyncFlags}, {"sync-grants", syncGrantFlags}} {
			for _, flag := range strings.Fields(entry.flags) {
				fmt.Fprintf(out, "complete -c share -n '__fish_seen_subcommand_from %s' -l %s\n", entry.command, strings.TrimPrefix(flag, "--"))
			}
		}
	default:
		return errors.New("unsupported shell: use bash, zsh, or fish")
	}
	return nil
}
