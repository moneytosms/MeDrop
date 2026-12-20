# Linux CLI and daemon package

From the source root, with Go 1.25 and GNU tar, gzip, and coreutils:

```sh
./packaging/linux/build-release.sh 0.1.0-dev amd64 /tmp/device-share-release
cd /tmp/device-share-release
sha256sum -c device-share-0.1.0-dev-linux-amd64.tar.gz.sha256
tar -xzf device-share-0.1.0-dev-linux-amd64.tar.gz
```

This builds all four CLI executables and includes the user service template,
usage documentation and a Go dependency/version inventory. It neither
installs files in your home directory nor starts a service. The release
checksum detects accidental changes; it is not a signature or proof of origin.
The Go inventory is not a complete SBOM or third-party notice bundle. This
development package should not be treated as a signed or audited release.

Use the same Go toolchain, inputs and GNU packaging tools for exact byte
reproduction. The arm64 variant can be cross-built by replacing `amd64` with
`arm64`. An arm64 cross-build does not establish arm64 runtime compatibility.

For a manual user-service install, put `bin/shared` and `bin/share` in
`~/.local/bin` and review and copy the service to
`~/.config/systemd/user/device-share.service`. The sample binds to
loopback; reachability from another device requires explicitly selecting
an appropriate private interface. Use `systemctl --user daemon-reload`
then `systemctl --user start device-share.service` to test locally before
choosing whether to enable it on login. To remove the service,
`systemctl --user disable --now device-share.service`, delete the service
file, then `systemctl --user daemon-reload`. Uninstalling the service should
leave inbox and identity/state data intact.

Alternatively, from an extracted archive run `python3 user-service.py render`
to inspect the exact loopback-only unit. Run `python3 user-service.py install`
to write it and reload your user manager without starting or enabling it.
Use `--daemon /absolute/path/to/shared --state /absolute/path/to/state` to
use another private directory; keep the selected daemon path installed. Start
and enable it only when you choose. `python3 user-service.py uninstall`
removes only the helper's own unit after stopping it and leaves state alone.
The helper refuses sudo and will not overwrite an existing unit. Python 3.11+
and a functioning systemd user session are required.
