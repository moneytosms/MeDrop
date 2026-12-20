// Package compat invokes optional system tools without constructing shell commands.
package compat

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

var identity = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`)
var remotePath = regexp.MustCompile(`^/[A-Za-z0-9_./-]*$`)

func endpoint(raw string) (string, string, string, error) {
	u, e := url.Parse(raw)
	if e != nil || u.Scheme != "ssh" || u.User == nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" || !identity.MatchString(u.User.Username()) || !identity.MatchString(u.Hostname()) || u.Port() != "" || !remotePath.MatchString(u.Path) {
		return "", "", "", fmt.Errorf("use ssh://username@hostname/absolute/path (SSH config controls port)")
	}
	if _, set := u.User.Password(); set {
		return "", "", "", fmt.Errorf("inline credentials are not permitted")
	}
	for _, part := range strings.Split(u.Path, "/") {
		if part == ".." || part == "." {
			return "", "", "", fmt.Errorf("relative path segments not permitted")
		}
	}
	return u.User.Username(), u.Hostname(), u.Path, nil
}

func run(ctx context.Context, stdout, stderr io.Writer, bin string, args []string) error {
	c := exec.CommandContext(ctx, bin, args...)
	c.Stdout = stdout
	c.Stderr = stderr
	return c.Run()
}

// SCP uses modern OpenSSH scp's default SFTP transport (OpenSSH >=9.0).
func SCP(ctx context.Context, src, dst string, stdout, stderr io.Writer) error {
	user, host, path, e := endpoint(dst)
	if e != nil {
		return e
	}
	local, e := filepath.Abs(src)
	if e != nil {
		return e
	}
	return run(ctx, stdout, stderr, "scp", []string{"-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=yes", "--", local, user + "@" + host + ":" + path})
}

// Rsync updates one authorized explicit destination; it never passes --delete.
func Rsync(ctx context.Context, src, dst string, dryRun bool, stdout, stderr io.Writer) error {
	user, host, path, e := endpoint(dst)
	if e != nil {
		return e
	}
	local, e := filepath.Abs(src)
	if e != nil {
		return e
	}
	args := []string{"-rt", "--protect-args", "--itemize-changes", "-e", "ssh -oBatchMode=yes -oStrictHostKeyChecking=yes"}
	if dryRun {
		args = append(args, "--dry-run")
	}
	args = append(args, "--", local+string(filepath.Separator), user+"@"+host+":"+path)
	return run(ctx, stdout, stderr, "rsync", args)
}
