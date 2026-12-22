# Local release staging

Run `python3 packaging/build-portable.py VERSION TARGET OUTPUT` for the
unsigned CLI/daemon ZIP (`darwin-amd64`, `darwin-arm64`, `windows-amd64`,
`windows-arm64`). These are portable archives, not installers. Use Python
3.11+ and the Go version in the root module. Linux has its own
[reproducible tar and Debian builders](linux/README.md). These commands do not install,
start, or publish anything.

Build with one pinned source revision and toolchain, verify the SHA-256
sidecar, extract into a fresh directory, and run `share version` natively.
On macOS preserve executable bits when extracting (for example, use
`unzip`). Re-run the two-daemon acceptance checks on the target operating
system and record the artifact hash and architecture.

Before public release, maintainers must separately sign/notarize applicable
macOS artifacts, Authenticode-sign Windows executables/installers, and sign the
Android release with the intended key. Validate trusted signatures and clean
install/uninstall on each supported platform. None of the scripts require or
read signing credentials; an unsigned portable ZIP is not proof of signing,
native GUI behavior, or OS service installation.

Use the [release-candidate manifest and signing checklist](RC-MANIFEST.md)
to inventory a final, flat local asset stage and independently verify its
checksums and source metadata. It is not a full resolved SBOM or signature.

Windows portable archives include an [explicit current-user startup helper](windows/README.md).
Startup remains disabled until the user installs its managed shortcut; no
service or administrator action is performed by the archive builder.
For manually dispatched, revision-pinned unsigned CLI test artifacts and
separate desktop/Android delivery boundaries, see [RC-CLI.md](RC-CLI.md).
