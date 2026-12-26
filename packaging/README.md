# Packaging

Official releases are built and published by `.github/workflows/release.yml` when a tag matching `vX.Y.Z` is pushed on `main` (with release notes at `docs/releases/vX.Y.Z.md`). Release assets use unversioned filenames so `releases/latest/download/<name>` stays stable.

Scripts:
- `packaging/mac.sh VERSION arm64|intel OUTPUT_DIR`: builds `MeDrop.app` with `Contents/Helpers/{share,shared,share-lan,share-pair}`, re-signs ad hoc, and outputs `MeDrop-mac-<arch>.zip` and `MeDrop-mac-<arch>.dmg` (using `hdiutil`).
- `packaging/linux.sh VERSION x64|arm64 OUTPUT_DIR`: builds `MeDrop-linux-<arch>.AppImage` using system GTK 3 and WebKitGTK 4.1 (`AppRun` checks both and prints `apt`, `dnf`, and `pacman` package names if missing).
- `packaging/windows.ps1 -Version VERSION -OutputDir OUTPUT_DIR`: builds `MeDrop-windows-x64.zip` and the per-user NSIS installer `MeDrop-windows-x64-setup.exe` (`packaging/windows/installer.nsi`).
- `packaging/android.sh VERSION OUTPUT_DIR [--throwaway-key]`: builds, verifies, and checks the signing certificate for `MeDrop-android.apk`.

Legacy helpers `build-portable.py`, `linux/build-release.sh`, and `linux/user-service.py` are kept for CI and local tests.
