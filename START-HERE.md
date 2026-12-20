# Device Share: source snapshot

**December 20, 2026. Development snapshot, not a V1 release.** This archive
contains the project source, docs, lockfiles, test fixtures and packaging
recipes. It omits built executables, APK/AAR files, third-party install
directories, caches, Git history, local app state and credentials.

## Where to start

| Looking for | Open |
| --- | --- |
| Build and try the CLI/daemon locally | [README.md](README.md) |
| Original product targets | [SPEC.md](SPEC.md) |
| Research and comparison notes | [docs/REFERENCES.md](docs/REFERENCES.md), [BENCHMARKS.md](BENCHMARKS.md) |
| Architecture, UI and trust decisions | [ARCHITECTURE.md](ARCHITECTURE.md), [DESIGN.md](DESIGN.md), [SECURITY.md](SECURITY.md) |
| Implemented versus missing | [docs/SCOPE.md](docs/SCOPE.md), [docs/REQUIREMENTS.md](docs/REQUIREMENTS.md) |
| Next steps and physical-device checks | [docs/NEXT-CHECKS.md](docs/NEXT-CHECKS.md), [docs/V1-HARDWARE.md](docs/V1-HARDWARE.md) |
| Exact tests and results | [docs/TEST-EVIDENCE.md](docs/TEST-EVIDENCE.md), [benchmark data](benchmarks/) |
| Desktop and Android build guides | [apps/desktop/README.md](apps/desktop/README.md), [mobile/README.md](mobile/README.md) |

## What this snapshot can demonstrate

The Linux suite exercised verified file and text transfers, interruption
and resume, durable offline queues, one-way delta synchronization, terminal
sharing, pinned permissions, and one-time clipboard text. Local Chromium
exercised HTTPS file upload/download, private receive pages, and capped
downloads; desktop UI coverage used a mocked bridge with separate live Go
bridge tests. A recent Android debug APK built and passed signature and
architecture checks. That is not an Android runtime result.

## What to do next

1. **Finish the product flows.** Prioritize richer clipboard formats and
   inbox actions, receiving/conflict controls, and UI parity. Keep clipboard
   opt-in, never overwrite by default, and don't infer trust from discovery.
2. **Run the native matrix.** Install on an Android phone and run native
   desktop sessions. Verify SAF, the share sheet, clipboard, tray and
   foreground/background behavior. Exercise real two-device LAN and VPN
   routes, interruption and recovery, and optional SSH/rsync interoperability.
3. **Prepare the release.** Complete the remaining identity/key-storage and
   pairing work, obtain independent review, record comparable performance
   results, and test signed installers on clean accounts. See the acceptance
   matrix for the other code gaps. iOS, public relays and bidirectional sync
   are future scope.

No repo publication, hosted CI run, or signed release is implied by this ZIP.
