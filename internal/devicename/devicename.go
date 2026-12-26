// Package devicename reads the name the owner gave this computer.
package devicename

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Name is the name from the system settings, else the network host name.
func Name() string {
	name := ""
	switch runtime.GOOS {
	case "darwin":
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		out, _ := exec.CommandContext(ctx, "/usr/sbin/scutil", "--get", "ComputerName").Output()
		name = string(out)
	case "linux":
		raw, _ := os.ReadFile("/etc/machine-info")
		name = prettyHostname(string(raw))
	}
	if name = strings.TrimSpace(name); name == "" {
		name, _ = os.Hostname()
	}
	if name == "" {
		name = "Device"
	}
	return name
}

// prettyHostname reads PRETTY_HOSTNAME, which hostnamectl and GNOME write.
func prettyHostname(info string) string {
	for _, line := range strings.Split(info, "\n") {
		value, ok := strings.CutPrefix(strings.TrimSpace(line), "PRETTY_HOSTNAME=")
		if !ok {
			continue
		}
		if quoted, err := strconv.Unquote(value); err == nil && value[0] == '"' {
			return quoted
		}
		return strings.Trim(value, `'"`)
	}
	return ""
}
