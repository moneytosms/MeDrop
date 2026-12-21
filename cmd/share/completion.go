package main

import (
	"errors"
	"fmt"
	"strings"
)

const commands = "status devices peers peer-book discover inbox queue pair revoke send send-group text url clip stop tui share sync sync-grants watch scp rsync doctor version completion networks"

func complete(shell string) error {
	switch shell {
	case "bash":
		fmt.Printf("complete -o bashdefault -o default -W '%s --state --json --help' share\n", commands)
	case "zsh":
		fmt.Printf("#compdef share\n_arguments '1:command:(%s)' '*:file:_files'\n", commands)
	case "fish":
		for _, c := range strings.Fields(commands) {
			fmt.Printf("complete -c share -n '__fish_use_subcommand' -a %s\n", c)
		}
		fmt.Println("complete -c share -l state -r")
		fmt.Println("complete -c share -l json")
	default:
		return errors.New("unsupported shell: use bash, zsh, or fish")
	}
	return nil
}
