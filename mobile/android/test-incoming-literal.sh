#!/bin/sh
set -eu
cd "$(dirname "$0")"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
kotlinc app/src/main/java/dev/deviceshare/android/ReviewedDeviceLiteral.kt app/src/main/java/dev/deviceshare/android/PrivateNetworkEndpoints.kt IncomingLiteralHostTest.kt -include-runtime -d "$tmp/test.jar"
java -jar "$tmp/test.jar"
