# Unsigned CLI test-candidate staging

The manually dispatched **Unsigned CLI test artifacts** workflow builds from
its selected GitHub revision (`github.sha`, checked out by full commit SHA).
It can also be called by the explicit multi-platform preview release
workflow. This staging workflow never creates a release or tag, publishes
to package registries, or uses signing credentials. It has
read-only repository permissions. Its seven-day Actions artifacts contain only
one portable CLI/daemon archive, its exact SHA-256 sidecar and `SOURCE.json`
per target. Dispatch intentionally on a reviewed revision; a workflow from
an unreviewed branch builds that branch's code, not necessarily main.

The six targets cover Linux, macOS and Windows on amd64 and arm64. Each uses
the existing reproducible Linux tar builder or portable ZIP builder and the
pinned Go toolchain. The staging helper validates exact member names, ordinary
files (no links), bounded uncompressed member sizes, executable format and CPU
architecture, and sidecar digest. When the runner OS and CPU match the target
it extracts only the just-built `share` executable into a temporary directory
and runs `share version`. The explicitly named preview.2, preview.3, preview.4, preview.5, preview.6 and preview.7 forms additionally check that
the binary reports the exact release version. Windows ARM64 remains a
cross-build on a Windows x64 host, while the other five jobs use matching
native runners. For cross-builds `SOURCE.json` reports the native
version smoke as false; this is not a native execution failure or guarantee.
The source record includes full Git commit and tree, target, archive hash and
Go toolchain. It is provenance metadata, not a trusted signature, attestation
or complete SBOM; an unsigned artifact is for controlled testing only.

## Local equivalent

From a clean checked-out revision, with Go 1.26.12 and Python 3.12 (and GNU
packaging tools for Linux), use an existing parent directory outside the
checkout. Example on Linux:

```sh
commit=$(git rev-parse HEAD)
GOTELEMETRY=off GOTOOLCHAIN=local python3 -B packaging/build-rc-cli.py \
  "$commit" linux-amd64 /tmp/rc-cli-new
cd /tmp/rc-cli-new
sha256sum -c device-share-rc-*-linux-amd64.tar.gz.sha256
cat SOURCE.json
```

The output directory must not yet exist. A failed local staging attempt may
leave partial files there: discard only that known private stage or select a
new directory, and never distribute partial stages. The helper refuses a dirty
checkout, different commit, unexpected archive entries and checksum mismatch.
Use a fresh Git checkout rather than a working directory containing ignored
runtime artifacts. On successful verification, extract into a separate test
location and follow the normal two-device acceptance instructions. Do not
install/register a service as part of building. This workflow checks CLI
packaging only, not full application or OS installation behavior.

## Desktop and Android are separate deliverables

This CLI workflow does not stage a Wails desktop bundle or an installer. Use
the separate [native desktop test artifact staging](RC-DESKTOP.md) workflow
or local helper on the same exact commit. Native hosted build evidence,
installed WebView acceptance, DMG/MSI/AppImage or suitable installer are still
separate gates. Do not confuse a Windows cross-compiled executable with a
native installed application.

The existing manually dispatchable **Android build checks** workflow pins the
Go Mobile/NDK/Gradle/JDK prerequisites, assembles and verifies the debug APK
and optionally exercises native emulator launch. Follow
[`mobile/android/README.md`](../mobile/android/README.md) and the workflow
file at the **same commit** for the APK. APK SHA-256, architecture list,
16 KiB alignment, exact source, and real phone tests are separate evidence.
The CLI artifact workflow does not build or upload an APK. A debug APK is not
a maintainers' release-signed artifact.

After exact source CI passes, maintainers can use these unsigned CLI packages
alongside independently verified matching desktop/APK test builds. Signing,
notarization, final license and resolved dependency notices, native installation
and a public release are explicitly separate gates.
