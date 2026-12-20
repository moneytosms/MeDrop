Owns the foreground Android interface and the Go Mobile bindings. Keep Android
transfer behavior on the shared core. All SAF paths are granted by explicit
user actions; never request device-wide storage or accessibility access.
Use ./mobile/build-android.sh for the APK and go test ./mobile/bindings for
the host-testable bridge. Report real-device evidence separately.
