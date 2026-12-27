#!/bin/sh
# MeDrop installer for macOS and Linux (Intel or Apple silicon, x64 or arm64).
#   curl -fsSL https://moneytosms.github.io/MeDrop/install.sh | sh
#   curl -fsSL https://moneytosms.github.io/MeDrop/install.sh | sh -s -- --cli
#   sh install.sh --uninstall
# MEDROP_VERSION=1.0.0 installs one release; the default is the latest.
# Every download is checked against SHA256SUMS before anything is unpacked.
# No sudo, no telemetry, no shell profile edits. The whole script is in main,
# which is called on the last line, so a cut-off download runs nothing.
set -eu
export LC_ALL=C

die() { printf 'MeDrop: %s\n' "$*" >&2; exit 1; }
say() { printf '%s\n' "$*"; }

usage() {
    cat <<'EOF'
Usage: install.sh [--cli | --uninstall]
  (no option)  install MeDrop: the Mac app, the Linux desktop app, or the terminal tools
  --cli        install only the terminal tools: share, shared, share-lan, share-pair
  --uninstall  remove what this installer installed; settings and received files stay
MEDROP_VERSION=1.0.0 installs one release instead of the latest.
EOF
}

need() { command -v "$1" >/dev/null 2>&1 || die "$1 is needed to install MeDrop"; }

sha256_of() {
    if command -v sha256sum >/dev/null 2>&1; then
        sha256sum "$1" </dev/null | awk '{print $1}'
    else
        shasum -a 256 "$1" </dev/null | awk '{print $1}'
    fi
}

# Prints the version when $1 is a MeDrop share program; prints nothing and fails otherwise.
medrop_version() {
    out=$("$1" --json version </dev/null 2>/dev/null) || return 1
    case $out in '{"version":"'*'"}') ;; *) return 1 ;; esac
    v=${out#'{"version":"'}
    v=${v%'"}'}
    case $v in ''|*[!0-9A-Za-z.+-]*) return 1 ;; esac
    printf '%s\n' "$v"
}

# True for a path this installer wrote before, or a MeDrop share program.
recorded() { [ -f "$RECORD" ] && grep -Fxq -- "$1" "$RECORD"; }

is_ours() {
    recorded "$1" && return 0
    case $(readlink "$1" 2>/dev/null || true) in *MeDrop.app/Contents/Helpers/share) return 0 ;; esac
    [ -f "$1" ] && [ -x "$1" ] && medrop_version "$1" >/dev/null
}

# Picks where the share program goes. Another program's share is kept; MeDrop uses medrop.
share_slot() {
    SHARE_DEST=$BIN/share
    if [ -e "$SHARE_DEST" ] || [ -L "$SHARE_DEST" ]; then
        if ! is_ours "$SHARE_DEST"; then
            SHARE_DEST=$BIN/medrop
            if [ -e "$SHARE_DEST" ] || [ -L "$SHARE_DEST" ]; then
                is_ours "$SHARE_DEST" || die "$BIN/share and $BIN/medrop are both other programs; move one aside"
            fi
            say "Kept $BIN/share: another program. MeDrop is installed as medrop."
        fi
    fi
    SHARE_NAME=$(basename "$SHARE_DEST")
}

# Puts NEW at DEST. An old DEST moves aside into the stage and comes back if the move fails.
swap_in() {
    old=$STAGE/old-$(basename "$2")
    if [ -e "$2" ] || [ -L "$2" ]; then
        mv "$2" "$old" || die "cannot move the old $2 aside; nothing was changed"
    fi
    if ! mv "$1" "$2"; then
        if [ -e "$old" ] || [ -L "$old" ]; then
            if ! mv "$old" "$2"; then
                KEEP=yes
                die "could not put $2 back; the old copy is kept in $old"
            fi
        fi
        die "could not put $2 in place; the previous version is back"
    fi
    printf '%s\n' "$2" >> "$RECORD"
}

fetch() {  # release file name, local path
    proto=https
    [ -z "${MEDROP_BASE_URL:-}" ] || proto=http
    if curl -q --fail --silent --show-error --location --proto "=$proto" --proto-redir "=$proto" \
        --tlsv1.2 --retry 3 --connect-timeout 20 --output "$2" "$RELEASE/$1" </dev/null; then
        return 0
    fi
    case $RELEASE in
        https://github.com/*)
            for ip in 185.199.108.133 185.199.109.133 185.199.110.133 185.199.111.133; do
                curl -q --fail --silent --show-error --location --proto "=$proto" --proto-redir "=$proto" \
                    --tlsv1.2 --retry 3 --connect-timeout 20 \
                    --resolve "release-assets.githubusercontent.com:443:$ip" \
                    --output "$2" "$RELEASE/$1" </dev/null && return 0
            done ;;
    esac
    die "cannot download $1 from the MeDrop release; nothing was installed"
}

get() {  # release file name: download into scratch and check it against SHA256SUMS
    fetch "$1" "$SCRATCH/$1"
    want=$(awk -v f="$1" '
        $2 == f || $2 == "*" f { n++; ok = length($1) == 64 && $1 ~ /^[0-9A-Fa-f]+$/; h = tolower($1) }
        END { if (n == 1 && ok) print h; else exit 1 }' "$SCRATCH/SHA256SUMS") \
        || die "SHA256SUMS has no single valid line for $1; nothing was installed"
    [ "$want" = "$(sha256_of "$SCRATCH/$1")" ] || die "SHA-256 mismatch for $1; nothing was installed"
}

install_tools() {  # $1: verified terminal tools archive
    mkdir -p "$BIN"
    STAGE=$(mktemp -d "$BIN/.medrop-stage.XXXXXX")
    tar -xzf "$1" -C "$STAGE" </dev/null || die "cannot unpack the terminal tools; nothing was installed"
    for c in $TOOLS; do
        [ -f "$STAGE/$c" ] && [ ! -L "$STAGE/$c" ] || die "the terminal tools archive has no $c; nothing was installed"
        chmod 755 "$STAGE/$c"
    done
    medrop_version "$STAGE/share" >/dev/null || die "the downloaded share does not run; nothing was installed"
    for c in $TOOLS; do
        if [ "$c" = share ]; then
            dest=$SHARE_DEST
        else
            dest=$BIN/$c
            if { [ -e "$dest" ] || [ -L "$dest" ]; } && ! recorded "$dest"; then
                say "Kept $dest: not installed by MeDrop"
                continue
            fi
        fi
        swap_in "$STAGE/$c" "$dest"
    done
    rm -rf "$STAGE"
    STAGE=
}

install_mac_app() {  # $1: verified MeDrop.app zip
    if [ -w "$APPLICATIONS" ]; then app_root=$APPLICATIONS; else app_root=$HOME/Applications; fi
    mkdir -p "$app_root" "$BIN"
    STAGE=$(mktemp -d "$app_root/.medrop-stage.XXXXXX")
    ditto -x -k "$1" "$STAGE" </dev/null || die "cannot unpack MeDrop; nothing was installed"
    [ -d "$STAGE/MeDrop.app" ] || die "the download has no MeDrop.app; nothing was installed"
    medrop_version "$STAGE/MeDrop.app/Contents/Helpers/share" >/dev/null \
        || die "the downloaded MeDrop does not run; nothing was installed"
    was=no
    if [ -e "$app_root/MeDrop.app" ]; then was=yes; fi
    swap_in "$STAGE/MeDrop.app" "$app_root/MeDrop.app"
    ln -s "$app_root/MeDrop.app/Contents/Helpers/share" "$STAGE/share"
    swap_in "$STAGE/share" "$SHARE_DEST"
    rm -rf "$STAGE"
    STAGE=
    say_if_running "$was"
}

install_linux_app() {  # $1: verified AppImage
    mkdir -p "$DATA" "$HOME/.local/share/applications"
    STAGE=$(mktemp -d "$DATA/.medrop-stage.XXXXXX")
    cp "$1" "$STAGE/MeDrop.AppImage"
    chmod 755 "$STAGE/MeDrop.AppImage"
    # The AppImage's own extract mode, run from scratch: unpacks files and opens no window.
    mkdir "$SCRATCH/extract"
    (cd "$SCRATCH/extract" && "$STAGE/MeDrop.AppImage" --appimage-extract </dev/null >/dev/null 2>&1) \
        || die "MeDrop.AppImage does not run; nothing was installed"
    icon=
    if [ -f "$SCRATCH/extract/squashfs-root/.DirIcon" ]; then
        cp -L "$SCRATCH/extract/squashfs-root/.DirIcon" "$STAGE/MeDrop.png"
        icon=$DATA/MeDrop.png
    fi
    was=no
    if [ -e "$DATA/MeDrop.AppImage" ]; then was=yes; fi
    swap_in "$STAGE/MeDrop.AppImage" "$DATA/MeDrop.AppImage"
    if [ -n "$icon" ]; then swap_in "$STAGE/MeDrop.png" "$icon"; fi
    {
        printf '[Desktop Entry]\nType=Application\nName=MeDrop\nExec="%s"\n' "$DATA/MeDrop.AppImage"
        if [ -n "$icon" ]; then printf 'Icon=%s\n' "$icon"; fi
        printf 'Terminal=false\nCategories=Utility;Network;\n'
    } > "$STAGE/medrop.desktop"
    swap_in "$STAGE/medrop.desktop" "$HOME/.local/share/applications/medrop.desktop"
    rm -rf "$STAGE"
    STAGE=
    say_if_running "$was"
}

webkit_present() {
    pkg-config --exists webkit2gtk-4.1 </dev/null >/dev/null 2>&1 && return 0
    "$(command -v ldconfig || echo /sbin/ldconfig)" -p </dev/null 2>/dev/null | grep -q 'libwebkit2gtk-4\.1\.so'
}

webkit_hint() {
    if command -v apt-get >/dev/null 2>&1; then echo "sudo apt-get install libwebkit2gtk-4.1-0"
    elif command -v dnf >/dev/null 2>&1; then echo "sudo dnf install webkit2gtk4.1"
    elif command -v pacman >/dev/null 2>&1; then echo "sudo pacman -S webkit2gtk-4.1"
    elif command -v zypper >/dev/null 2>&1; then echo "sudo zypper install libwebkit2gtk-4_1-0"
    else echo "install the webkit2gtk-4.1 package with your package manager"
    fi
}

# Notes after an update: a running MeDrop keeps the old version until it restarts. Never stopped here.
say_if_running() {  # $1: yes when an older MeDrop was replaced
    [ "$1" = yes ] || return 0
    command -v pgrep >/dev/null 2>&1 || return 0
    if pgrep -x MeDrop >/dev/null 2>&1 </dev/null; then
        say "MeDrop is open. Quit it and open it again to finish updating"
    fi
}

# True for a regular file (not a link) that contains the marker text $2.
marked() { [ -f "$1" ] && [ ! -L "$1" ] && grep -Fq -- "$2" "$1"; }

remove_entry() {  # one path to delete
    rm -rf "$1"
    say "Removed $1"
    removed=$((removed + 1))
}

uninstall() {
    removed=0
    AUTOSTART_MARK="Device Share desktop opt-in autostart"
    SHAREMENU_MARK="MeDrop user share menu v1"
    if [ -f "$RECORD" ]; then
        while IFS= read -r item; do
            if [ -n "$item" ] && { [ -e "$item" ] || [ -L "$item" ]; }; then remove_entry "$item"; fi
        done < "$RECORD"
    fi
    rm -f "$RECORD"
    if [ "$os" = Darwin ]; then
        for plist in "$HOME/Library/LaunchAgents/dev.deviceshare.desktop.plist" \
                     "$HOME/Library/LaunchAgents/deviceshare.desktop.plist"; do
            if marked "$plist" "$AUTOSTART_MARK"; then remove_entry "$plist"; fi
        done
        workflow=$HOME/Library/Services/MeDrop.workflow
        if [ -d "$workflow" ] && [ ! -L "$workflow" ] && marked "$workflow/Contents/Info.plist" "$SHAREMENU_MARK"; then
            remove_entry "$workflow"
        fi
    else
        for desk in "$HOME/.config/autostart/medrop.desktop" "$HOME/.config/autostart/device-share-desktop.desktop"; do
            if marked "$desk" "$AUTOSTART_MARK"; then remove_entry "$desk"; fi
        done
        share_base=${XDG_DATA_HOME:-}
        case $share_base in /*) ;; *) share_base=$HOME/.local/share ;; esac
        for menu in "$share_base/nautilus/scripts/Send with MeDrop" \
                    "$share_base/kio/servicemenus/medrop-share.desktop" \
                    "$share_base/applications/medrop-share.desktop"; do
            if marked "$menu" "$SHAREMENU_MARK"; then remove_entry "$menu"; fi
        done
    fi
    rmdir "$DATA" 2>/dev/null || :
    if [ "$removed" -eq 0 ]; then
        say "Nothing to remove: no MeDrop install record in $DATA and no MeDrop login or file-manager entries"
        return 0
    fi
    if [ "$os" = Darwin ]; then
        state="$HOME/Library/Application Support/device-share"
    else
        state="${XDG_CONFIG_HOME:-$HOME/.config}/device-share"
    fi
    say "Kept: your settings in $state. Received files stay where they were saved (Downloads by default)."
}

cleanup() {
    status=$?
    trap - EXIT HUP INT TERM
    if [ -n "$STAGE" ] && [ "$KEEP" != yes ]; then rm -rf "$STAGE"; fi
    if [ -n "$SCRATCH" ]; then rm -rf "$SCRATCH"; fi
    exit "$status"
}

main() {
    # Installed programs keep 0755/0644 whatever the caller's umask; temp folders are mktemp's 0700.
    umask 022
    action=install
    cli=no
    for arg in "$@"; do
        case $arg in
            --cli) cli=yes ;;
            --uninstall) action=uninstall ;;
            -h|--help) usage; return 0 ;;
            *) die "unknown option: $arg (see --help)" ;;
        esac
    done
    # Root is fine (servers, containers). Only sudo from a normal user is refused: HOME would be root's.
    if [ "$(id -u)" -eq 0 ] && [ -n "${SUDO_USER:-}" ] && [ "$SUDO_USER" != root ]; then
        die "run it without sudo"
    fi
    [ -n "${HOME:-}" ] || die "HOME is not set"

    DATA=$HOME/.local/share/medrop
    BIN=$HOME/.local/bin
    RECORD=$DATA/installed
    TOOLS="share shared share-lan share-pair"
    ORIGIN=https://github.com
    APPLICATIONS=/Applications
    KEEP=no
    SCRATCH=
    STAGE=
    if [ -n "${MEDROP_BASE_URL:-}" ]; then
        # Tests only: a local release server, and a fake Applications folder.
        case $MEDROP_BASE_URL in http://127.0.0.1:*) ;; *) die "MEDROP_BASE_URL is only accepted as http://127.0.0.1:<port>" ;; esac
        port=${MEDROP_BASE_URL#http://127.0.0.1:}
        case $port in ''|*[!0-9]*) die "MEDROP_BASE_URL is only accepted as http://127.0.0.1:<port>" ;; esac
        ORIGIN=$MEDROP_BASE_URL
        APPLICATIONS=${MEDROP_APP_DIR:-/Applications}
    fi

    os=$(uname -s)
    machine=$(uname -m)
    desktop=no
    case $os in
        Darwin)
            case $(sysctl -n hw.optional.arm64 2>/dev/null || true):$machine in
                1:*|*:arm64) app_asset=MeDrop-mac-arm64.zip; cli_asset=medrop-cli-mac-arm64.tar.gz ;;
                *) app_asset=MeDrop-mac-intel.zip; cli_asset=medrop-cli-mac-x64.tar.gz ;;
            esac ;;
        Linux)
            case $machine in
                x86_64|amd64) arch=x64 ;;
                aarch64|arm64) arch=arm64 ;;
                *) die "unsupported CPU: $machine (MeDrop needs x86_64 or arm64)" ;;
            esac
            app_asset=MeDrop-linux-$arch.AppImage
            cli_asset=medrop-cli-linux-$arch.tar.gz
            if [ -n "${XDG_CURRENT_DESKTOP:-}${DISPLAY:-}${WAYLAND_DISPLAY:-}" ]; then desktop=yes; fi ;;
        *) die "unsupported system: $os (MeDrop runs on macOS and Linux; on Windows use install.ps1)" ;;
    esac

    if [ "$action" = uninstall ]; then
        uninstall
        return 0
    fi

    want_app=no
    want_tools=yes
    if [ "$cli" = no ]; then
        if [ "$os" = Darwin ]; then
            want_app=yes
            want_tools=no
        elif [ "$desktop" = yes ]; then
            want_app=yes
        fi
    fi

    if [ -n "${MEDROP_VERSION:-}" ]; then
        case $MEDROP_VERSION in *[!0-9A-Za-z.+-]*) die "MEDROP_VERSION may contain only letters, digits, dot, plus and dash" ;; esac
        RELEASE=$ORIGIN/moneytosms/MeDrop/releases/download/v$MEDROP_VERSION
        say "Installing MeDrop $MEDROP_VERSION"
    else
        RELEASE=$ORIGIN/moneytosms/MeDrop/releases/latest/download
        say "Installing latest MeDrop"
    fi

    need curl
    need awk
    need tar
    need mktemp
    command -v sha256sum >/dev/null 2>&1 || command -v shasum >/dev/null 2>&1 || die "sha256sum or shasum is needed"
    if [ "$want_app" = yes ] && [ "$os" = Darwin ]; then need ditto; fi

    trap cleanup EXIT
    trap 'exit 1' HUP INT TERM
    share_slot
    mkdir -p "$DATA"
    SCRATCH=$(mktemp -d "$DATA/.install.XXXXXX")
    fetch SHA256SUMS "$SCRATCH/SHA256SUMS"
    if [ "$want_app" = yes ]; then get "$app_asset"; fi
    if [ "$want_tools" = yes ]; then get "$cli_asset"; fi

    if [ "$want_app" = yes ]; then
        if [ "$os" = Darwin ]; then
            install_mac_app "$SCRATCH/$app_asset"
        else
            install_linux_app "$SCRATCH/$app_asset"
        fi
    fi
    if [ "$want_tools" = yes ]; then install_tools "$SCRATCH/$cli_asset"; fi

    if [ "$want_app" = yes ]; then
        if [ "$os" = Darwin ]; then
            say "Done. Open MeDrop from Applications"
        else
            if ! webkit_present; then
                say "MeDrop needs WebKitGTK 4.1, which is missing. Install it, then open MeDrop: $(webkit_hint)"
            fi
            say "Done. Open MeDrop from your app menu"
        fi
        say "Terminal: $SHARE_NAME tui"
    else
        say "Done. Run: $SHARE_NAME tui"
    fi
    case ":${PATH:-}:" in
        *":$BIN:"*) ;;
        *)
            say 'Not on PATH yet. Add this line to your shell profile:'
            say '  export PATH="$HOME/.local/bin:$PATH"' ;;
    esac
}

main "$@"
