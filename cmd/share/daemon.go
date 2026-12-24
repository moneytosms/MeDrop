package main

import (
	"context"
	"deviceshare/internal/routepolicy"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"deviceshare/internal/client"
)

const daemonUsage = "usage: daemon status | daemon stop | daemon start [--state DIR] [--listen auto|IP:PORT] [--name NAME] [--discovery-interface IFACE] [--peer-allow-cidrs CIDRS] [--peer-block-cidrs CIDRS] [--foreground]"

var daemonMesh = netip.MustParsePrefix("100.64.0.0/10")

func daemonListen(raw string) (string, error) {
	if raw == "auto" {
		return raw, nil // only networks the user has approved
	}
	host, port, err := net.SplitHostPort(raw)
	if err != nil {
		return "", errors.New("listen requires a literal loopback or private IP and port")
	}
	ip, err := netip.ParseAddr(host)
	if err != nil || ip.Zone() != "" {
		return "", errors.New("listen requires a literal IP without a zone")
	}
	ip = ip.Unmap()
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil || (!ip.IsLoopback() && !ip.IsPrivate() && !daemonMesh.Contains(ip)) {
		return "", errors.New("listen requires a loopback or private IP and numeric port")
	}
	return net.JoinHostPort(ip.String(), strconv.FormatUint(n, 10)), nil
}

func daemonSibling(self string) (string, error) {
	self, err := filepath.EvalSymlinks(self)
	if err != nil {
		return "", err
	}
	name := "shared"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	target := filepath.Join(filepath.Dir(self), name)
	f, err := os.Lstat(target)
	if err != nil || !f.Mode().IsRegular() || (runtime.GOOS != "windows" && f.Mode().Perm()&0111 == 0) {
		return "", errors.New("installed shared executable not found beside share; install both together")
	}
	return target, nil
}

func daemonProbe(ctx context.Context, state string) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, 400*time.Millisecond)
	defer cancel()
	return client.Call(ctx, state, "GET", "status", nil)
}

func runDaemon(ctx context.Context, state string, machine bool, args []string, out io.Writer) error {
	if len(args) == 0 || len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		_, err := fmt.Fprintln(out, daemonUsage)
		return err
	}
	switch args[0] {
	case "status":
		if len(args) != 1 {
			return errors.New(daemonUsage)
		}
		data, err := daemonProbe(ctx, state)
		if machine {
			report := map[string]any{"reachable": err == nil, "state_dir": state}
			if err == nil {
				report["status"] = data
			}
			return json.NewEncoder(out).Encode(report)
		}
		status := "unreachable"
		if err == nil {
			status = "reachable"
		}
		_, err = fmt.Fprintf(out, "Daemon %s (state %q).\n", status, state)
		return err
	case "stop":
		if len(args) != 1 {
			return errors.New(daemonUsage)
		}
		data, err := client.Call(ctx, state, "POST", "stop", map[string]string{})
		if err != nil {
			return err
		}
		if machine {
			_, err = fmt.Fprintln(out, string(data))
		} else {
			_, err = fmt.Fprintln(out, "Daemon stop requested.")
		}
		return err
	case "start":
		return startDaemonCommand(ctx, state, machine, args[1:], out)
	default:
		return errors.New(daemonUsage)
	}
}

func startDaemonCommand(ctx context.Context, state string, machine bool, args []string, out io.Writer) error {
	f := flag.NewFlagSet("daemon start", flag.ContinueOnError)
	f.SetOutput(out)
	f.Usage = func() { fmt.Fprintln(out, daemonUsage) }
	listen := f.String("listen", "auto", "peer listen address, or auto for approved networks")
	name, _ := os.Hostname()
	if name == "" {
		name = "Device"
	}
	label := f.String("name", name, "local device name")
	dir := f.String("state", state, "private state directory")
	fg := f.Bool("foreground", false, "keep the daemon in the current session")
	discoveryInterface := f.String("discovery-interface", "", "opt in to strict Linux or macOS IPv4 discovery on this exact private interface")
	allow := f.String("peer-allow-cidrs", "", "native outbound destination allowlist (comma-separated CIDRs)")
	block := f.String("peer-block-cidrs", "", "native outbound destination blocklist (comma-separated CIDRs)")
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if f.NArg() != 0 || strings.TrimSpace(*label) == "" || strings.TrimSpace(*dir) == "" {
		return errors.New(daemonUsage)
	}
	if _, err := routepolicy.Parse(*allow, *block); err != nil {
		return err
	}
	addr, err := daemonListen(*listen)
	if err != nil {
		return err
	}
	abs, err := filepath.Abs(*dir)
	if err != nil {
		return err
	}
	if _, err := daemonProbe(ctx, abs); err == nil {
		return errors.New("daemon already running for this state directory")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	bin, err := daemonSibling(self)
	if err != nil {
		return err
	}
	cmd := exec.Command(bin, "--state", abs, "--listen", addr, "--name", *label)
	if *discoveryInterface != "" {
		cmd.Args = append(cmd.Args, "--discovery-interface", *discoveryInterface)
	}
	if *allow != "" {
		cmd.Args = append(cmd.Args, "--peer-allow-cidrs", *allow)
	}
	if *block != "" {
		cmd.Args = append(cmd.Args, "--peer-block-cidrs", *block)
	}
	if *fg {
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, out, os.Stderr
		return cmd.Run()
	}
	if err := detachDaemon(cmd); err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	startup, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	tick := time.NewTicker(80 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case err := <-done:
			if err != nil {
				return fmt.Errorf("daemon exited during startup: %w (try --foreground for details)", err)
			}
			return errors.New("daemon exited before becoming reachable")
		case <-startup.Done():
			// This handle belongs only to the child created above, never a PID read
			// from an untrusted file or a process left over from another invocation.
			_ = cmd.Process.Kill()
			return fmt.Errorf("daemon did not become reachable: %w", startup.Err())
		case <-tick.C:
			data, err := daemonProbe(startup, abs)
			if err != nil {
				continue
			}
			select {
			case <-done:
				return errors.New("daemon exited during startup")
			default:
			}
			if machine {
				return json.NewEncoder(out).Encode(map[string]any{"reachable": true, "state_dir": abs, "status": data})
			}
			_, err = fmt.Fprintf(out, "Daemon reachable (state %q).\n", abs)
			return err
		}
	}
}
