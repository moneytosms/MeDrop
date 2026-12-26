# Mac side of the lab: send a source tree to pontus and run a job there.
# Sourced by the scripts next to it.

LAB_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
LAB_HOST=${LAB_HOST:-pontus}
SSH=(ssh -o BatchMode=yes -o ConnectTimeout=15 -o ServerAliveInterval=10 -o ServerAliveCountMax=6 "$LAB_HOST")
REMOTE=.cache/medrop-lab # under the home folder on pontus

die() { echo "lab: $*" >&2; exit 1; }

# lab_source <git ref | worktree path>: sets SRC_REF or SRC_DIR, and NAME.
lab_source() {
    SRC_REF='' SRC_DIR=''
    if [[ -d $1 ]]; then
        SRC_DIR=$(git -C "$1" rev-parse --show-toplevel) || die "$1 is not a git worktree"
        NAME=${SRC_DIR##*/}
    else
        SRC_REF=$(git rev-parse --verify --quiet "$1^{commit}") || die "no such ref or folder: $1"
        NAME=$1
        echo "lab: $1 is $(git rev-parse --short "$SRC_REF")"
    fi
    NAME=$(printf '%s' "${LAB_NAME:-$NAME}" | tr -c 'A-Za-z0-9._-' '-')
    [[ $NAME =~ [A-Za-z0-9] ]] || die "unusable name: $NAME"
}

# The source as a tar stream: a ref as committed, a folder as it is now.
lab_tar() {
    if [[ -n $SRC_REF ]]; then
        git archive --format=tar "$SRC_REF"
    else
        git -C "$SRC_DIR" ls-files -z --cached --others --exclude-standard |
            while IFS= read -r -d '' f; do
                if [[ -e $SRC_DIR/$f || -L $SRC_DIR/$f ]]; then printf '%s\0' "$f"; fi
            done |
            COPYFILE_DISABLE=1 tar -C "$SRC_DIR" --no-xattrs --exclude='.env*' --null -T - -cf -
    fi
}

# Puts the source and these lab scripts in an upload folder of this run's own.
lab_upload() {
    RUN_ID=$$-$RANDOM
    UP=$REMOTE/callers/$NAME/incoming.$RUN_ID
    lab_tar | "${SSH[@]}" "mkdir -p $UP/src $UP/lab && tar -xf - -C $UP/src" || die "could not copy the source to $LAB_HOST"
    COPYFILE_DISABLE=1 tar -C "$LAB_DIR" --no-xattrs -cf - remote.sh agent.py |
        "${SSH[@]}" "tar -xf - -C $UP/lab" || die "could not copy the lab scripts to $LAB_HOST"
}

# Stdin of the remote job. When it stops (this script ended, Ctrl-C, network
# gone) the job on pontus is killed.
heartbeat() { while kill -0 $$ 2>/dev/null; do echo; sleep 3; done 2>/dev/null; }

# lab_remote <op>: runs remote.sh there and returns its exit status.
lab_remote() {
    local rc
    set +e
    heartbeat | "${SSH[@]}" "bash $UP/lab/remote.sh guard $NAME $RUN_ID $1"
    rc=${PIPESTATUS[1]}
    set -e
    return "$rc"
}

# lab_fetch <folder>: copies what the job left in its out folder.
lab_fetch() {
    mkdir -p "$1"
    "${SSH[@]}" "tar -C $REMOTE/callers/$NAME/out -cf - ." | tar -xf - -C "$1"
}
