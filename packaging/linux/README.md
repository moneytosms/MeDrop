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

## Debian package (CLI and daemon)

Build an unsigned local package with Go 1.25+, dpkg/dpkg-deb with
rootless ownership and compression-thread support, xz and GNU coreutils:

```sh
./packaging/linux/build-deb.sh 0.1.0~dev amd64 /tmp/device-share-deb
cd /tmp/device-share-deb
sha256sum -c device-share_0.1.0~dev_amd64.deb.sha256
dpkg-deb --info device-share_0.1.0~dev_amd64.deb
dpkg-deb --contents device-share_0.1.0~dev_amd64.deb
```

Use `arm64` for a cross-built package. From the source root,
`./packaging/linux/check-deb.sh amd64` builds twice, compares the archives,
verifies the checksum and exact payload, and runs the extracted CLI only
when the architecture matches. The package contains the four command
line executables under `/usr/bin`, with MIT copyright notice, usage and
security documentation, and a Go toolchain/dependency inventory. It installs
no maintainer scripts, active service unit, GUI, firewall configuration or
user-state files. Packages of identical source and toolchain, with the same
dpkg/xz versions, can be compared by SHA-256. The checksum is not a signature;
the Go module inventory is not a full third-party SBOM/license audit.

On the destination Debian-based machine, inspect the downloaded package first
and verify its intended architecture and provenance. Installation is explicit:
`sudo dpkg -i ./device-share_0.1.0~dev_amd64.deb`. Run the CLI as a normal
user; daemon listeners remain loopback by default. For an opt-in per-user
service, the package includes a documentation-only example under
`/usr/share/doc/device-share/device-share.service.example`, or use the helper
with explicit `--daemon /usr/bin/shared`:

```sh
python3 /usr/share/doc/device-share/user-service.py render --daemon /usr/bin/shared
```

The helper requires Python and a systemd user manager only if chosen. Read
the installation instructions above before opting in. Stop/uninstall any
manually configured service before `sudo dpkg -r device-share`; package
removal does not delete identity, queue or received files in the user state
directory. Native install/remove and signing must still be tested on the
target OS before a public release.
