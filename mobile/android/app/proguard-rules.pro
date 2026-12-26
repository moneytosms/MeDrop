# Keep source file and line numbers for readable crash traces without local paths.
-keepattributes SourceFile,LineNumberTable
-renamesourcefileattribute SourceFile

# gomobile / gobind runtime and generated JNI bridge classes.
# Go invokes these classes, fields and methods via JNI reflection.
-keep class go.** { *; }
-keep interface go.** { *; }
-keep class bindings.** { *; }
-keep interface bindings.** { *; }
-dontwarn go.**

# Keep ZXing QR decoder entry points and avoid warnings for optional AWT classes.
-dontwarn com.google.zxing.client.j2se.**
-keep class com.google.zxing.qrcode.QRCodeReader { public <init>(); public com.google.zxing.Result decode(...); }

# CameraX consumer rules cover most reflective lookups; keep lifecycle factory entry points.
-keep class androidx.camera.camera2.Camera2Config$DefaultProvider { public <init>(); }

# HostApduService instantiated by Android NFC framework.
-keep class dev.deviceshare.android.NfcTapService { *; }
