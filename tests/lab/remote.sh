#!/usr/bin/env bash
# Pontus side of the lab. Run by the Mac scripts, never by hand.
# No root, nothing outside ~/.cache/medrop-lab.
set -euo pipefail

LAB=${LAB:-$HOME/.cache/medrop-lab}
# 19.0: newer ones swap sdkmanager for a download that reports usage to Google.
CMDLINE_ZIP=commandlinetools-linux-13114758_latest.zip
CMDLINE_SHA1=5fdcc763663eefb86a5b8879697aa6088b041e70
# A PID namespace of its own: when its first process ends or is killed, the
# kernel kills everything started inside, including detached servers.
NAMESPACE=(unshare --user --map-current-user --pid --fork --mount-proc --kill-child)

say() { echo "lab: $*"; }
die() { echo "lab: $*" >&2; exit 1; }

mode=$1
shift

if [[ $mode == guard ]]; then
    name=$1 id=$2 op=$3
    caller=$LAB/callers/$name
    mkdir -p "$caller/pids"
    if [[ $op == agent ]]; then
        # The agent reads stdin itself and ends when it closes or goes quiet.
        "${NAMESPACE[@]}" env LAB="$LAB" bash "$0" agent "$name" "$id" <&0 &
        echo $! >"$caller/pids/$id"
        trap 'rm -f -- "$caller/pids/$id"' EXIT
        wait $!
        exit
    fi
    "${NAMESPACE[@]}" env LAB="$LAB" bash "$0" job "$name" "$id" "$op" </dev/null &
    job=$!
    echo "$job" >"$caller/pids/$id"
    cleanup() {
        kill -KILL "$job" 2>/dev/null || true
        rm -rf -- "$caller/incoming.$id"
        rm -f -- "$caller/pids/$id"
    }
    trap cleanup EXIT
    trap 'exit 130' HUP INT TERM PIPE
    exec 3<&0
    # The Mac sends a line every few seconds. Silence or a closed pipe ends the job.
    (while read -r -t 30 -u 3 _; do :; done; kill -KILL "$job" 2>/dev/null) &
    watch=$!
    status=0
    wait "$job" || status=$?
    kill "$watch" 2>/dev/null || true
    exit "$status"
fi

name=$1 id=$2 op=${3:-}
caller=$LAB/callers/$name
in=$caller/incoming.$id
src=$caller/src
out=$caller/out

# wait_lock <fd> <lock name> <what is being waited for>
wait_lock() {
    mkdir -p "$LAB/locks"
    eval "exec $1>>\"\$LAB/locks/$2\""
    flock -n "$1" && return
    say "waiting for $3"
    flock "$1"
}

environment() {
    REAL_HOME=${REAL_HOME:-$HOME}
    export REAL_HOME
    # Everything a tool writes "at home" lands in the lab.
    export HOME=$LAB/home
    export TMPDIR=$caller/tmp ANDROID_TMP=$caller/tmp # the emulator ignores TMPDIR
    export XDG_RUNTIME_DIR=$caller/run XDG_CONFIG_HOME=$HOME/.config XDG_CACHE_HOME=$HOME/.cache XDG_DATA_HOME=$HOME/.local/share
    export ANDROID_HOME=$LAB/sdk ANDROID_SDK_ROOT=$LAB/sdk ANDROID_USER_HOME=$HOME/.android
    export GRADLE_USER_HOME=$LAB/gradle-home
    export GOPATH=$LAB/go GOCACHE=$LAB/go-build GOTELEMETRY=off GOTOOLCHAIN=local
    export MISE_DATA_DIR=$LAB/mise/data MISE_CONFIG_DIR=$LAB/mise/config MISE_CACHE_DIR=$LAB/mise/cache MISE_STATE_DIR=$LAB/mise/state
    export JAVA_OPTS="-Duser.home=$HOME -Djava.io.tmpdir=$TMPDIR"
    export GRADLE_OPTS=$JAVA_OPTS
    mkdir -p "$HOME" "$TMPDIR" "$XDG_RUNTIME_DIR" "$ANDROID_USER_HOME" "$GRADLE_USER_HOME" "$MISE_CONFIG_DIR"
    chmod 700 "$XDG_RUNTIME_DIR"
}

check_disk() {
    local free
    free=$(df -BG --output=avail "$LAB" | tail -1 | tr -dc 0-9)
    [[ $free -ge 5 ]] || die "only ${free}G free on $(hostname), stopping"
}

# The versions the workflow of this source pins.
pin() {
    local value
    value=$(grep -oE "$1" "$src/.github/workflows/android-check.yml" | head -1 | sed -E "s/$1/\\1/")
    [[ -n $value ]] || die "the Android workflow no longer matches: $1"
    printf '%s' "$value"
}

take_source() {
    wait_lock 7 "caller-$name" "the other run that is using the folder '$name'"
    mkdir -p "$src"
    # Unchanged files keep their times, so Gradle and Go can reuse their work.
    rsync -a --checksum --delete --exclude=/mobile/android/app/libs/ --exclude=/mobile/android/.gradle/ \
        --exclude=build/ "$in/src/" "$src/"
    rm -rf -- "$out" "$caller/tmp"
    mkdir -p "$out" "$caller/tmp"
}

# download <url> <file> <sha1|sha256> <sum>
download() {
    say "downloading ${1##*/}"
    curl --fail --silent --show-error --location --retry 3 --output "$2" "$1"
    printf '%s  %s\n' "$4" "$2" | "$3sum" --check --quiet || die "checksum of ${1##*/} does not match"
}

install_android() {
    local gomobile_rev=$1 ndk=$2 gradle=$3 gradle_sum=$4 platform=$5 build_tools=$6
    wait_lock 6 setup "another run that is installing the tools"
    local manager=$ANDROID_HOME/cmdline-tools/latest/bin/sdkmanager
    if [[ ! -f $ANDROID_HOME/cmdline-tools/latest/$CMDLINE_ZIP.ok ]]; then
        download "https://dl.google.com/android/repository/$CMDLINE_ZIP" "$TMPDIR/cmdline.zip" sha1 "$CMDLINE_SHA1"
        unzip -q "$TMPDIR/cmdline.zip" -d "$TMPDIR/cmdline"
        mkdir -p "$ANDROID_HOME/cmdline-tools"
        rm -rf -- "$ANDROID_HOME/cmdline-tools/latest"
        mv "$TMPDIR/cmdline/cmdline-tools" "$ANDROID_HOME/cmdline-tools/latest"
        touch "$ANDROID_HOME/cmdline-tools/latest/$CMDLINE_ZIP.ok"
    fi
    local image='system-images;android-35;google_apis;x86_64'
    local packages=("$platform" "$build_tools" "ndk;$ndk" platform-tools emulator "$image") missing=false p
    for p in "${packages[@]}"; do
        [[ -f $ANDROID_HOME/${p//;//}/package.xml ]] || missing=true
    done
    if $missing; then
        # Reuse the licence already accepted on this machine; accept nothing new.
        mkdir -p "$ANDROID_HOME/licenses"
        cp "$REAL_HOME/Android/Sdk/licenses/android-sdk-license" "$ANDROID_HOME/licenses/" ||
            die "no accepted Android SDK licence found on this machine"
        say "installing SDK packages (first run only)"
        "$manager" --sdk_root="$ANDROID_HOME" --install "${packages[@]}" </dev/null >"$TMPDIR/sdkmanager.log" 2>&1 || {
            tail -20 "$TMPDIR/sdkmanager.log" >&2
            die "sdkmanager failed"
        }
    fi
    if [[ ! -x $LAB/gradle-$gradle/bin/gradle ]]; then
        download "https://downloads.gradle.org/distributions/gradle-$gradle-bin.zip" "$TMPDIR/gradle.zip" sha256 "$gradle_sum"
        unzip -q "$TMPDIR/gradle.zip" -d "$LAB"
    fi
    printf '%s\n' org.gradle.daemon=false org.gradle.caching=true kotlin.compiler.execution.strategy=in-process \
        >"$GRADLE_USER_HOME/gradle.properties"
    local bin=$LAB/gomobile-$gomobile_rev
    if [[ ! -x $bin/gomobile || ! -x $bin/gobind ]]; then
        say "installing gomobile $gomobile_rev"
        GOBIN=$bin go install "golang.org/x/mobile/cmd/gomobile@$gomobile_rev"
        GOBIN=$bin go install "golang.org/x/mobile/cmd/gobind@$gomobile_rev"
    fi
    exec 6>&-
}

# Two builds at a time: more would not fit in this laptop's memory.
build_slot() {
    mkdir -p "$LAB/locks"
    local said=false slot
    while true; do
        for slot in 1 2; do
            exec 5>>"$LAB/locks/build-$slot"
            flock -n 5 && return
        done
        $said || say "waiting for a build slot (two builds are running)"
        said=true
        sleep 2
    done
}

build_apk() {
    local ndk=$1 gradle=$3 rev=$2 start
    export ANDROID_NDK_HOME=$ANDROID_HOME/ndk/$ndk ANDROID_NDK_ROOT=$ANDROID_HOME/ndk/$ndk
    export PATH=$LAB/gomobile-$rev:$LAB/gradle-$gradle/bin:$PATH
    export ORG_GRADLE_PROJECT_deviceShareVersionCode=1 ORG_GRADLE_PROJECT_deviceShareVersionName=0.1-dev
    build_slot
    start=$SECONDS
    cd "$src"
    ./mobile/build-android.sh
    cp mobile/android/app/build/outputs/apk/debug/app-debug.apk "$out/"
    gradle -p mobile/android --no-daemon :app:testDebugUnitTest
    local abis=()
    # Newer sources check the published ABIs by default; a debug build has the emulator's too.
    if grep -q -- '--abis' mobile/android/verify-apk.sh; then abis=(--abis "arm64-v8a,armeabi-v7a,x86_64"); fi
    ./mobile/android/verify-apk.sh ${abis[@]+"${abis[@]}"} "$out/app-debug.apk"
    exec 5>&-
    say "build took $((SECONDS - start))s"
}

# The emulator checks of CI, with its own script.
smoke() {
    local apk=$out/app-debug.apk flags=()
    cd "$src"
    if grep -q 'packaging/android\.sh .*--abis x86_64' .github/workflows/android-check.yml; then # CI emulates a release build
        build_slot
        ./packaging/android.sh "$(pin 'android\.sh ([0-9]+\.[0-9]+\.[0-9]+)')" "$out/emu" --throwaway-key --abis x86_64
        exec 5>&-
        apk=$out/emu/MeDrop-android.apk
        flags=(--saf --outbound-file)
    fi
    wait_lock 4 emulator "the emulator, used by $(cat "$LAB/locks/emulator.holder" 2>/dev/null || echo someone)"
    echo "$name since $(date +%T)" >"$LAB/locks/emulator.holder"
    local start=$SECONDS
    # The script refuses to run outside a throwaway runner. This home, emulator
    # and network are exactly that.
    export RUNNER_ENVIRONMENT=github-hosted RUNNER_TEMP=$TMPDIR ADB_MDNS_AUTO_CONNECT=0
    export MEDROP_UI_SCREENSHOTS=$out/screenshots
    mkdir -p "$MEDROP_UI_SCREENSHOTS"
    # CI's script deletes the emulator's log when it ends; keep a copy.
    (while sleep 2; do cp "$TMPDIR"/device-share-avd.*/emulator.log "$out/" 2>/dev/null || true; done) &
    # Setup installed the packages already, and the step that asks again cannot
    # work without a network. It is the one line of CI's script left out.
    local script=$TMPDIR/ci-native-paired.sh
    sed 's/^"$sdk" --sdk_root="$ANDROID_HOME" --install .*/true/' mobile/android/ci-native-paired.sh >"$script"
    if cmp -s "$script" mobile/android/ci-native-paired.sh; then
        die "ci-native-paired.sh changed: its package install step was not found"
    fi
    go mod download # CI's script builds share and shared, with no network below
    local sha
    sha=$(sha256sum "$apk" | cut -d' ' -f1)
    # CI's driver insists on adb port 5037, where the owner's own server is. A
    # network of its own gives the lab a private 5037, 5554 and loopback.
    unshare --user --map-current-user --keep-caps --net bash -c 'ip link set lo up && exec bash "$@"' _ \
        "$script" "$apk" "$sha" "$out/paired-evidence.json" ${flags[@]+"${flags[@]}"}
    say "emulator checks took $((SECONDS - start))s"
}

case $mode in
job)
    environment
    check_disk
    take_source
    java_go="go@$(pin "go-version: '([0-9.]+)'")"
    case $op in
    build | smoke)
        # Android needs Java 17; mise provides it and Go without touching global settings.
        exec mise exec java@temurin-17 "$java_go" -- env LAB="$LAB" REAL_HOME="$REAL_HOME" bash "$0" android "$name" "$id" "$op"
        ;;
    gobuild)
        exec mise exec "$java_go" -- env LAB="$LAB" bash -c 'cd "$1" && start=$SECONDS &&
            go build -buildvcs=false -o "$2/" ./cmd/share ./cmd/shared &&
            mkdir -p "$3" && cp "$2"/share "$2"/shared "$3/" && cp "$4"/agent.py "$4"/remote.sh "$3/" &&
            echo "lab: build on $(hostname) took $((SECONDS - start))s"' _ "$src" "$out" "$caller/bin" "$in/lab"
        ;;
    *) die "unknown job: $op" ;;
    esac
    ;;
android)
    # Locks taken by the first stage stay held: their descriptors survive exec.
    environment
    gomobile_rev=$(pin 'GO_MOBILE_REV: (v[0-9A-Za-z.-]+)')
    ndk=$(pin 'NDK_REV: ([0-9.]+)')
    gradle=$(pin 'GRADLE_REV: ([0-9.]+)')
    install_android "$gomobile_rev" "$ndk" "$gradle" "$(pin 'GRADLE_SHA256: ([0-9a-f]{64})')" \
        "$(pin "'(platforms;android-[0-9]+)'")" "$(pin "'(build-tools;[0-9.]+)'")"
    build_apk "$ndk" "$gomobile_rev" "$gradle"
    if [[ $op == smoke ]]; then smoke; fi
    ;;
agent)
    # One two-machine run at a time: two would see each other and fight for the port.
    wait_lock 3 engines "another two-machine run" >&2
    exec python3 -I "$caller/bin/agent.py" --bin "$caller/bin" --root "$caller"
    ;;
*) die "unknown mode: $mode" ;;
esac
