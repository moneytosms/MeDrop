# Implementation scope versus the full brief

This table lists source scope, not a claim of end-to-end verification. See
[the evidence log](TEST-EVIDENCE.md) for checks actually run.

| Area | Present in the candidate | Not complete |
| --- | --- | --- |
| Trust and access | Persistent certificate identity, mutually pinned TLS, manual verified pairing, local authorization, vetted peer grants, stale-safe edit/revoke and CLI favorites/groups with explicit pinned group sends | Physical QR scanning and one-time code pairing, full ACL/permission editor, native keychain integration, independent audit |
| Networking | Generic TCP/IP, configured routes, local discovery candidates, fallback and identity checks | Mesh integrations beyond explicit local Tailscale hints, proactive route sensing/benchmarking, physical WireGuard validation, QUIC/relays |
| Transfer and queue | File and text delivery, inbox, persistent jobs, pause/resume/cancel/retry/prioritize, expiry, and resumption; explicit hidden descendant selection | Full UX parity, advanced media/metadata and conflict policies, performance certification |
| Synchronization | Native local and peer-to-peer one-way sync with shifted-block reuse and persistent one-way watch; optional installed rsync | Non-Linux runtime validation and optional filters; bidirectional conflict handling is future scope |
| CLI and TUI | Local command surface, shell completion, raw/JSON headless inbox and interactive terminal client | Advanced controls and full feature parity |
| Desktop | Wails/React surface with shared local daemon contract, native Save As with no replacement, and opt-in tray helpers | Native runtime verification on supported OSes including tray and Save As, release packaging, global hotkeys and shell extensions |
| Android | Compose UI, Android foreground service and Go Mobile bridge built into debug APK | Release signing, physical phone testing, Android background-service behavior on real hardware |
| Browser | Explicit short-lived loopback download; opt-in private-IP HTTPS, tokenized upload up to 64 MiB and explicit HTTPS download QR export and optional download-attempt cap | Cross-device QR scanning and browser acceptance |
| Release | Source, deterministic Linux tarball, isolated test harness, optional Linux user-service helper, portable archives and workflow definitions | Device/OS release matrix, signed installers, publication and hardware performance proof |

No feature should be declared release-ready solely because a source file or
configuration exists.
