#!/usr/bin/env sh
set -eu
# Pass the Maven Central com.google.zxing:core:3.5.4 JAR; Java 17+ is required.
jar="$(realpath "$1")"
echo "71de5d89341b5fcf5dd89da7f44e84d825d0e084cdf3ec77c9abe26b0f0ceb13  $jar" | sha256sum -c
cd "$(dirname "$0")/../.."
d=$(mktemp -d)
pid=
cleanup() {
    if [ -n "$pid" ]; then kill "$pid" 2>/dev/null || :; wait "$pid" 2>/dev/null || :; fi
    rm -rf "$d"
}
trap cleanup EXIT
go build -o "$d/shared" ./cmd/shared
go build -o "$d/share-pair" ./cmd/share-pair
"$d/shared" --state "$d/state" --listen 127.0.0.1:0 --name "QR fixture" >"$d/daemon.log" 2>&1 &
pid=$!
i=0
while ! "$d/share-pair" export --state "$d/state" --png "$d/card.png" >"$d/card.txt"; do
    i=$((i+1))
    if [ "$i" -ge 10 ] || ! kill -0 "$pid" 2>/dev/null; then cat "$d/daemon.log"; exit 1; fi
    sleep 1
done
javac --release 17 -cp "$jar" -d "$d" mobile/android/PairQrImageHostTest.java \
    mobile/android/app/src/main/java/dev/deviceshare/android/PairQrImage.java \
    mobile/android/app/src/main/java/dev/deviceshare/android/PairQrFrame.java
java -Djava.awt.headless=true -cp "$d:$jar" dev.deviceshare.android.PairQrImageHostTest "$d/card.png" "$d/card.txt"
# No private listener or trust state is used for the v3 decoder fixture.
go run ./mobile/android/testdata/privateqr "$d"
java -Djava.awt.headless=true -cp "$d:$jar" dev.deviceshare.android.PairQrImageHostTest "$d/private.png" "$d/private.txt"
# Fixed synthetic symbols previously failed even with TRY_HARDER on this
# exact ZXing version. Check the canonical URI through image and all Y strides.
go run ./mobile/android/testdata/qrregression "$d"
for image in "$d"/regression-*.png; do
    java -Djava.awt.headless=true -cp "$d:$jar" dev.deviceshare.android.PairQrImageHostTest "$image" "${image%.png}.txt"
done

# Check the exact presenter used to label verified Android inbox receipts.
javac --release 17 -d "$d" mobile/android/DisplayBytesHostTest.java \
    mobile/android/app/src/main/java/dev/deviceshare/android/DisplayBytes.java
java -cp "$d" dev.deviceshare.android.DisplayBytesHostTest
