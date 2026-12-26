# Test lab

Opt-in checks that use a second machine, the Linux laptop `pontus`, over ssh.
They use the real network on purpose, so no default check calls them. Run from
this Mac; `<source>` is a git ref (built as committed) or a worktree path
(built as it is now, `.env*` left out).

- `tests/lab/android-build.sh <source>`: debug APK, unit tests and artifact
  checks. APK in `~/.cache/medrop-v11/run/apk/<name>/`.
- `tests/lab/android-smoke.sh <source>`: the same build, then CI's
  `ci-native-paired.sh` on a headless emulator, on the APK and with the flags
  the source's workflow uses (an x86_64 R8 release where it says so). Pictures
  in `.../run/apk/<name>/screenshots/`. The emulator has no internet here: its
  network is private so it can own adb port 5037. CI's emulator has internet.
- `tests/lab/two-machines.sh <source>`: one isolated engine on each machine.
  Times discovery, pairs, sends both ways. `result.json` in
  `~/.cache/medrop-v11/run/lab/two-<name>/`. Takes minutes when a stopped
  device stays listed.

`<name>` is the worktree folder or the ref; set `LAB_NAME` if two callers would
share one. Android builds run two at a time, the emulator one at a time,
two-machine runs one at a time. A caller that has to wait says so in one line.

Rules for changing these scripts:

- On pontus everything stays in `~/.cache/medrop-lab`. No root, no system
  packages, no change to dotfiles, services, the firewall or `~/Android` (its
  accepted SDK licence is copied, nothing else).
- Every remote job runs in its own PID namespace; its one PID is recorded and
  killed, which takes everything inside with it. The job also dies when the Mac
  stops sending its line every few seconds.
- The adb server on pontus port 5037 is the owner's. CI's driver insists on that
  port, so the emulator runs in a network namespace with a 5037 of its own.
- On this Mac never use port 49821 or the owner's state; the app is running.
- Versions come from `.github/workflows/android-check.yml` of the source being
  built.
- During a two-machine run the lab devices are visible to real devices on the
  same Wi-Fi and tailnet.
