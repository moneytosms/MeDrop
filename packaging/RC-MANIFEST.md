# Release-candidate asset inventory and verification

This local staging helper creates canonical `RC-MANIFEST.json` and
`SHA256SUMS`. It does **not** build artifacts, sign packages, install anything,
enable services, upload releases, fetch dependencies, or certify a complete
SBOM. Use it on the exact candidate files you are preparing. The source
inventory covers committed metadata, not an inferred artifact dependency
graph.

## Stage the candidate

Use a fresh flat directory outside the source checkout. Only the selected
versioned release artifacts (and their exact optional `.sha256` sidecars)
belong there. Stage names are intentionally strict; they identify the
maintainer's intended target and do not independently prove executable
architecture or an APK signing variant.

For version `0.1.0-rc.1`, examples:

| Kind | Approved name examples |
| --- | --- |
| CLI Linux tar | `device-share-0.1.0-rc.1-linux-amd64.tar.gz` |
| CLI portable macOS/Windows | `device-share-0.1.0-rc.1-darwin-arm64.zip`, `device-share-0.1.0-rc.1-windows-amd64.zip` |
| CLI Debian | `device-share_0.1.0~rc.1_amd64.deb` (or the exact version spelling) |
| Desktop | `device-share-desktop-0.1.0-rc.1-darwin-arm64.zip`, `device-share-desktop-0.1.0-rc.1-windows-amd64.exe`, `device-share-desktop-0.1.0-rc.1-linux-amd64.AppImage` |
| Android | `device-share-android-0.1.0-rc.1-debug.apk`, `device-share-android-0.1.0-rc.1-unsigned.apk`, `device-share-android-0.1.0-rc.1-release.apk` |

CLI and desktop names support amd64 and arm64 as applicable. Desktop
containers also allow Linux ZIP/tar.gz, macOS DMG/pkg, and Windows ZIP/msi.
These accepted names are a staging contract, not evidence that all of those
package types already have a builder or native acceptance. Do not label a
debug or unsigned APK as a release APK. Existing portable builders use the
CLI archive names above. If an asset is renamed, regenerate its sidecar to
match that exact filename; malformed/stale sidecars are rejected. The
central SHA-256 list is generated even if individual sidecars are absent.

For the revision-pinned CLI and desktop test artifact workflows, use the exact
`rc-<40-character commit SHA>` version already embedded in their archive names.
The helper requires that this revision match the source inventory's commit,
including on verification. Keep each artifact's `SOURCE.json` record outside
the flat manifest stage, since those basenames repeat. Native binary format
validation still belongs to the individual artifact builders. Windows ZIPs
require the merged startup-helper script and documentation exactly; macOS ZIPs
must not contain those Windows-only entries.

With Python 3.11+, Git and a matching Go toolchain already available:

```sh
python3 packaging/rc-manifest.py create 0.1.0-rc.1 /tmp/device-share-rc --source .
python3 packaging/rc-manifest.py verify 0.1.0-rc.1 /tmp/device-share-rc --source .
python3 packaging/test-rc-manifest.py
```

The source checkout must be clean (including untracked nonignored source).
The helper reads exact Git commit blobs, uses Go's offline `go mod edit -json`
parser without dependency resolution, and records the commit/tree and SHA-256
of committed Go module/sum, npm manifest/lock, declared Android/Gradle,
workflow/toolchain and license/notice metadata. No registry authentication
URLs are exported. Npm locked entries include optional/dev packages, not just
ones shipped in a specific desktop binary. Go requirements/replacements are
declared metadata, and `go.sum` may include previously used module versions.
The Android inventory includes only literal declared Kotlin/Gradle plugin
and library coordinates, BOM and generated binding references, and CI
toolchain pins; tracked Gradle lockfiles, if present, are hashed but the
actual resolved Android dependency graph is not produced by this helper.

Verification with `--source` independently recomputes the source inventory
from that exact clean checkout. Without `--source`, it only verifies staged
assets and manifest/checksum consistency. The output is deterministic on
identical source and assets, with no local absolute paths or generation
timestamps. Creation refuses existing manifest outputs. Keep the stage
immutable while inspecting; this is a point-in-time local integrity check,
not a defense against later mutation of an artifact. Verify again on the
final staged files immediately before any separately authorized publication.

## Payload safety scan and limitations

The helper refuses unexpected top-level payloads, directories, symlinks,
case-conflicting names, and checksum sidecars that do not correspond to the
versioned assets. It scans ZIP, tar.gz and APK member names without extracting
the archive, with bounded asset sizes, expanded-size declarations and entry
counts. It rejects suspicious cache/credential filenames, unsafe member
paths, duplicates, conflicting parent file paths, links and special files.
CLI portable archives additionally require the exact known member layout
and record hashes of their embedded Go build inventory documents. APKs
must contain basic Android application entries. Desktop archives have a
safe-name/type scan, not a definitive per-bundle payload allowlist.

DMG, pkg, AppImage, EXE, MSI and Debian packages remain opaque to this tool
beyond a basic container header check and whole-file SHA-256. Inspect their
actual contents with native tools (for example, inspect a Debian package
with `dpkg-deb --contents`) before release. The scan does not recursively
inspect nested archives, decrypt content, identify secret bytes embedded
within otherwise legitimate files, establish package architecture, or prove
these archives are malware-free. Keep private state, signing keys and build
caches outside the release stage; manually review the final asset payloads.

`SHA256SUMS` covers every selected asset, any individual checksum sidecar
and the canonical RC manifest. It is not a signature or proof of provenance.
A modified artifact and jointly replaced manifest/checksums could still
pass internal consistency verification; use trusted, independently obtained
signatures/checksums and verify release identity.

## Separate release acceptance/signing checklist

Record the following against the exact final source commit and artifact
hashes before distribution. The helper deliberately does not run or claim
any of these checks merely because a file has a matching name or hash.

- Record build host OS/architecture, Go toolchain and module build settings;
  preserve the actual `go version -m` inventory for the shipped Go
  executables. Capture actual npm installed dependency metadata, Gradle
  resolved runtime/build/plugin dependencies and the final Go Mobile binding
  graph/toolchain, including exact SDK/NDK/JDK/Gradle and Go Mobile versions.
  A source-declared module list or lockfile is not proof of actual build
  content.
- Generate a full dependency inventory or SPDX/CycloneDX SBOM from the
  actual built assets/resolved graphs using an independently trusted tool.
  Review complete third-party licenses/notices and current dependency
  advisories. The source notice hashes/declared hints here are not legal
  clearance, a scanner result, or a substitute for the full SBOM.
- Verify final native package contents, executable architecture and
  installation/removal on applicable OS versions; confirm no unintended
  startup, network exposure, or state deletion. For Android use the existing
  [artifact checker](../mobile/android/verify-apk.sh) and native acceptance
  checklist; capture expected application ID, supported ABIs, alignment,
  and signature identity.
- Separately apply the intended release key/notarization/Authenticode or
  other platform-appropriate signatures where required. Verify signatures
  and intended publisher identity with official platform tools; do not store
  signing keys or private certification material in the stage. Debug APK
  signatures do not establish release signing.
- Signing or repackaging changes artifact bytes. Re-stage the **final**
  verified files into a fresh directory, regenerate their checksum sidecars
  and this inventory, and verify again. Never reuse a pre-signing manifest
  for a signed artifact. Publish only after maintainer authorization and
  artifact-specific acceptance.
