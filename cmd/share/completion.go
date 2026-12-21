package main

import (
	"errors"
	"fmt"
	"strings"
)

const commands = "status devices peers trust peer-book transfers discover inbox receive queue pair revoke send send-group text url clip stop tui share sync sync-grants watch scp rsync doctor version completion networks config history daemon"

const nativeSyncFlags = "--dry-run --peer --grant --include-hidden --ignore-file --exclude --gitignore --delete --preserve-times --preserve-permissions"
const syncGrantFlags = "--allow-delete --allow-metadata"

func complete(shell string) error {
	switch shell {
	case "bash":
		fmt.Printf(`_device_share_complete() {
  local current="${COMP_WORDS[COMP_CWORD]}" word options='%s --state --json --help'
  local skip_next=
  (( COMP_CWORD > 0 )) || return
  for word in "${COMP_WORDS[@]:1:COMP_CWORD-1}"; do
    if [[ -n "$skip_next" ]]; then skip_next=; continue; fi
    case "$word" in
      --state|-state) skip_next=1 ;;
      -*) ;;
      daemon) options='start stop status'; break ;;
      history) options='list delete clear'; break ;;
      clip) options='push offer offer-png cancel pull history auto'; break ;;
      receive) options='inbox read save accept'; break ;;
      transfers) options='list cancel retry pause resume discard prioritize expire --peer --status'; break ;;
      config) options='show get set'; break ;;
      sync) options='%s'; break ;;
      sync-grants) options='add revoke %s'; break ;;
      trust) options='%s'; break ;;
      *) return ;;
    esac
  done
  COMPREPLY=($(compgen -W "$options" -- "$current"))
}
complete -o bashdefault -o default -F _device_share_complete share
`, commands, nativeSyncFlags, syncGrantFlags, trustActions)
	case "zsh":
		fmt.Printf("#compdef share\n_arguments '1:command:(%s)' '*::argument:->arguments'\n", commands)
		fmt.Printf("if [[ $state == arguments ]]; then\n  case $words[1] in\n    daemon) compadd -- start stop status ;;\n    history) compadd -- list delete clear ;;\n    clip) compadd -- push offer offer-png cancel pull history auto ;;\n    receive) compadd -- inbox read save accept ;;\n    transfers) compadd -- list cancel retry pause resume discard prioritize expire --peer --status ;;\n    config) compadd -- show get set ;;\n    sync) compadd -- %s; _files ;;\n    sync-grants) compadd -- add revoke %s; _files ;;\n    trust) compadd -- %s ;;\n    *) _files ;;\n  esac\nfi\n", nativeSyncFlags, syncGrantFlags, trustActions)
	case "fish":
		for _, c := range strings.Fields(commands) {
			fmt.Printf("complete -c share -n '__fish_use_subcommand' -a %s\n", c)
		}
		fmt.Println("complete -c share -l state -r")
		fmt.Println("complete -c share -l json")
		fmt.Println("complete -c share -n '__fish_seen_subcommand_from daemon' -a 'start stop status'")
		fmt.Println("complete -c share -n '__fish_seen_subcommand_from history' -a 'list delete clear'")
		fmt.Println("complete -c share -n '__fish_seen_subcommand_from clip' -a 'push offer offer-png cancel pull history auto'")
		fmt.Println("complete -c share -n '__fish_seen_subcommand_from receive' -a 'inbox read save accept'")
		fmt.Println("complete -c share -n '__fish_seen_subcommand_from transfers' -a 'list cancel retry pause resume discard prioritize expire'")
		fmt.Println("complete -c share -n '__fish_seen_subcommand_from transfers' -l peer -r")
		fmt.Println("complete -c share -n '__fish_seen_subcommand_from transfers' -l status -r")
		fmt.Println("complete -c share -n '__fish_seen_subcommand_from config' -a 'show get set'")
		fmt.Printf("complete -c share -n '__fish_seen_subcommand_from trust' -a '%s'\n", trustActions)
		for _, entry := range []struct{ command, flags string }{{"sync", nativeSyncFlags}, {"sync-grants", syncGrantFlags}} {
			for _, flag := range strings.Fields(entry.flags) {
				fmt.Printf("complete -c share -n '__fish_seen_subcommand_from %s' -l %s\n", entry.command, strings.TrimPrefix(flag, "--"))
			}
		}
	default:
		return errors.New("unsupported shell: use bash, zsh, or fish")
	}
	return nil
}
