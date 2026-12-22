# Package-manager staging (CLI and daemon only)

The ZIP builder produces unsigned, offline-installable CLI/daemon archives.
Actual distribution must use trusted final artifacts; package-manager
definitions are generated only from the exact release ZIPs and SHA-256
sidecars. Nothing below publishes a release, installs an executable,
starts a daemon, or enables startup.

Build or collect the four ZIPs (macOS Intel/Apple Silicon and Windows
x86-64/ARM64) for the same version. Review the applicable signatures and
native smoke-test results before staging a public release. If signing changes
any archive's bytes, regenerate its checksums before generating definitions.

```sh
for target in darwin-amd64 darwin-arm64 windows-amd64 windows-arm64; do
  python3 packaging/build-portable.py 0.1.0 "$target" ./staged-archives
done
python3 packaging/stage-manager-manifests.py 0.1.0 v0.1.0 \
  ./staged-archives ./manager-definitions
python3 packaging/test-manager-manifests.py
```

The second argument is the exact intended GitHub release tag; it is not inferred
from a branch. The stager does not check network publication. It rejects
incorrect ZIP layouts, missing or bad checksum sidecars, unexpected paths and
wrong executable architectures. It stages only the actual local ZIP digests.
Header checks are not signature verification or a complete executable audit.

## Homebrew (macOS)

`device-share.rb` is a **review-only** Cask definition for the four portable
CLI commands. It selects the archive and SHA-256 by CPU architecture.
See the [official Cask Cookbook](https://docs.brew.sh/Cask-Cookbook) and
[checksum requirements](https://docs.brew.sh/Checksum-Requirements).

After a maintainer publishes the verified assets at the exact manifest URLs and
places the definition in a reviewed private or public tap, validate on the
target macOS using `brew audit --cask` and install from that tap with
`brew install --cask <tap>/device-share`. The binaries may require applicable
platform signing/notarization, and this is not permission to bypass macOS
security checks. This is not a desktop-app DMG or Homebrew submission.
Stop any manually configured daemon first, then uninstall with
`brew uninstall --cask <tap>/device-share`. No user data is selected for
deletion by the manifest.

## Scoop (Windows)

`device-share.json` is a review-only Scoop bucket manifest using the documented
[architecture-specific archive, hash, extraction and shim fields](https://github.com/ScoopInstaller/Scoop/wiki/App-Manifests).
It contains no install or uninstall scripts, startup tasks, firewall entries, or
service configuration. After publishing verified assets and placing the
manifest in a reviewed bucket, install through Scoop from that bucket and
run `share version`. Test native package install and removal for each CPU
architecture; stop any manually started daemon before using
`scoop uninstall device-share`. Keep user identity, queue and inbox data
separate from the package-manager installation directory.

The definitions deliberately lack automatic update rules: a future release
requires a newly verified set of archives and regenerated manifests. These
are not official Homebrew/Scoop acceptance and do not replace Authenticode,
Apple notarization, native installer or desktop application distribution
work. Winget, AppImage, Arch/AUR, Android signing and other platform packaging
remain separate release tasks.
