# Native desktop test-candidate staging (unsigned)

The optional **Unsigned desktop test artifacts** Actions workflow is manually
triggered manually or called by the explicitly gated preview workflow. It checks out the selected exact `github.sha` with read-only
repository permission, builds native macOS Intel/arm64 `.app`, Linux amd64/arm64, and Windows amd64
executables, and retains a ZIP, SHA-256 sidecar and `SOURCE.json` for seven days.
It does not create tags/releases, sign/notarize, install or launch an app, start
a daemon, register startup or publish to package managers. It uses no keys or
secrets. Each target must pass its actual hosted native build before the named preview
can be published; the workflow definition alone is not evidence.

The exact version pins are Go 1.26.12, Node 24.23.0 (bundled npm 11.21.3), Wails
v2.17.4 and Python 3.12 on hosted runners. Node's production install is
`npm ci` against the existing frontend lockfile, then `npm run build` (strict
TypeScript and Vite). The builder creates the pinned Wails CLI in a temporary
private directory and performs its native production build with frontend and
binding generation skipped (the app's existing typed bridge uses the runtime
API directly). Missing Windows WebView2 reports an error instead of implicitly
downloading a runtime on application launch. Source SHA, tree and exact native
toolchain outputs are captured. System toolchain and SDK revisions can still
vary; these desktop archives are not asserted byte-reproducible across hosts.
An unsigned developer test bundle can contain compiler-required ad-hoc platform
metadata; it is not a maintainer signature or notarization.

The native output is strictly constrained to the expected Wails v2.17.4 app
bundle layout, executable architecture, app icon/Info.plist and ad-hoc seal on macOS; Windows
and Linux use the single executable. Unexpected sibling output, cached data,
links/reparse points and unrelated bundle members fail. The final archive
preserves executable modes and contains only app output, desktop usage notes,
license and security docs. The manual commit-RC form does not include the
daemon/CLI. The explicitly named preview.2, preview.3, preview.4, preview.5, preview.6 and preview.7 forms also package their four matching
source-built CLI executables in `bin/`, verifies executable architecture and
runs `share version` natively. Start the daemon explicitly; no startup or
OS service is registered. Separate [CLI packages](RC-CLI.md) remain available.
Keep each stage's `SOURCE.json` with that stage; when constructing a combined
RC manifest, include the expected archive and sidecar files and preserve these
per-artifact records separately (their filenames repeat across stages).

## Native local staging

Use a clean, disposable worktree at the exact reviewed commit and the pinned
Go/Node/npm versions. Select the native architecture of your machine; no desktop
cross-build is represented as a native build. Existing `build/bin`, frontend
`node_modules`, `dist` or `wailsjs` causes the helper to refuse rather than
remove/overwrite it. Output must be a new directory outside the checkout.

```sh
commit=$(git rev-parse HEAD)
python3 -B packaging/build-rc-desktop.py "$commit" linux-amd64 /tmp/rc-desktop-new
```

The helper supports native `linux-amd64`, `linux-arm64`, `darwin-amd64`,
`darwin-arm64`, `windows-amd64` and `windows-arm64` layout contracts. Native
macOS requires Xcode/command line tooling (the helper records `xcodebuild
-version`); Linux requires GCC/GTK3 and WebKitGTK 4.1 development dependencies
(the helper checks pkg-config and uses `webkit2_41`); Windows requires an
appropriate WebView2 runtime for later execution. Prepare these prerequisites
explicitly following [Wails v2 installation](https://v2.wails.io/docs/gettingstarted/installation/)
and the [pinned project guide](../apps/desktop/README.md). The helper does not
install OS prerequisites. The reviewed Wails v2 flags are documented in
[CLI reference](https://v2.wails.io/docs/reference/cli/); the exact Node/npm
pin is listed in [Node v24.23.0 release notes](https://nodejs.org/en/blog/release/v24.23.0).
The Linux hosted build installs GTK3/WebKitGTK 4.1 development requirements
on its disposable runner. The portable ZIP still needs equivalent compatible
runtime libraries on the target OS. The release matrix has five native
desktop combinations and does not claim Windows ARM64 desktop support.

A failed build can leave partial files in the private stage or generated files
in the disposable checkout. Do not distribute failure output. Never reuse a
production state directory for tests. After successful job completion verify
its sidecar, extract separately, launch the matching daemon explicitly with a
fresh test state and manually test the GUI on the intended OS. macOS extraction
must preserve binary executable permissions, e.g. `unzip`. Actual native GUI
launch, camera/clipboard/tray/shortcuts, installed WebView, signing, notarization,
DMG/MSI/AppImage or appropriate clean installer and distribution acceptance
remain separate code/evidence gates. Android APK build and validation remain
in the existing Android workflow, not this one.
