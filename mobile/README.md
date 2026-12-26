# MeDrop for Android

To use MeDrop, read the [guide](../docs/USAGE.md). This page is for building and testing the Android app.

## What is here

- `bindings/`: the Go Mobile package. The app calls the same engine as the desktop app and the terminal.
- `android/`: the Kotlin and Compose app, its unit tests, and the emulator and phone scripts.
- `build-android.sh`: builds the Go binding (AAR) and then the APK.

## Tools

- JDK 17 or newer, Gradle 8.11.1, Android SDK platform 35, build tools 35.0.0, NDK 27.2.12479018 (the versions CI uses).
- Go 1.26.12, then gomobile and gobind at the revision CI pins:

```sh
go install golang.org/x/mobile/cmd/gomobile@v0.0.0-20261210021432-8278c22f72ca
go install golang.org/x/mobile/cmd/gobind@v0.0.0-20261210021432-8278c22f72ca
gomobile init
```

## Build

Set `ANDROID_HOME` to your SDK and run from the repository root:

```sh
./mobile/build-android.sh              # debug APK
./mobile/build-android.sh --aar-only   # only the Go binding
```

The debug APK is `mobile/android/app/build/outputs/apk/debug/app-debug.apk`.
The binding is built with 16 KiB ELF alignment, so it loads on devices that
use 16 KiB memory pages.

## Checks

```sh
go test ./mobile/bindings
python3 -m unittest discover -s mobile/android -p 'test_*.py'
gradle -p mobile/android --no-daemon :app:testDebugUnitTest
```

Two host tests need extra tools. `mobile/android/test-incoming-literal.sh`
needs `kotlinc`. `mobile/android/check-qr-host.sh JAR` needs Java 17 and the
ZXing core 3.5.4 jar, and checks its SHA-256 first.

## Emulator and phone

- `mobile/android/smoke-device.sh SERIAL DEBUG_APK` installs the debug APK on
  a test device and starts it. It asks before it installs and clears no data.
  It then prints a manual checklist for synthetic data.
- `mobile/android/smoke-emulator.py` is an interactive acceptance driver for a
  disposable AVD. It needs the APK, its SHA-256, and a `shared` daemon and `share`
  CLI built from this checkout. Run `--help` for the options.
- CI (`.github/workflows/android-check.yml`) runs the unit tests, then the
  native launch and paired smoke on fresh hosted emulators with
  `mobile/android/ci-native-launch.sh` and `ci-native-paired.sh`.

Do not run the CI scripts on a personal phone. They are written for disposable emulators.

## Release build

`packaging/android.sh` builds `MeDrop-android.apk` from the release build
type, verifies it, and checks the signing certificate:

```sh
ANDROID_HOME=/path/to/sdk \
ANDROID_KEYSTORE_FILE=/path/to/release.p12 \
ANDROID_KEYSTORE_PASSWORD=... \
packaging/android.sh 1.0.0 out/
```

Use `--throwaway-key` instead of the keystore variables for a check build. It
is signed with a temporary key, so it cannot update a release install.

To verify an APK without installing it:

```sh
ANDROID_HOME=/path/to/sdk mobile/android/verify-apk.sh path/to/app.apk
```

It checks the signature, 16 KiB alignment, the package name, the minimum SDK
(26) and the launcher. The release workflow in `.github/workflows/release.yml`
runs the same steps for tagged releases.
