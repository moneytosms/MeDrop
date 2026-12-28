# Repository guidance

The product has a provisional name. Use neutral identifiers in durable paths and protocols. [SPEC.md](SPEC.md) is the product target, not a statement of release readiness. Confirm current support in [README.md](README.md) and [verification evidence](docs/TEST-EVIDENCE.md).

- Keep one native transfer engine. The Android adapter embeds it; desktop and terminal clients use its local control API. Discovery supplies untrusted address candidates and cannot confer trust.
- No cloud, telemetry, mandatory account or network-provider assumption. One exception the user approved: public introduction and address servers for devices that are already paired, with an off switch. File content never goes through them. A second approved exception: the desktop and Android apps ask GitHub for the latest release number once a day, also with an off switch, and download and install that release when the user chooses Update. Bind peer listeners to loopback unless the user expressly selects a reachable private address; local control is always loopback with its own access token.
- Never execute received payloads. Keep network-side state and destination handling confined; use standard TLS, authenticated pinning and verified streams. Treat remote filenames, headers and transport state as untrusted. See [SECURITY.md](SECURITY.md).
- Use isolated branches, owned files, and small tests with independent review. Verify observable user workflows, not just the presence of controls. Start with `./scripts/check.sh`; see each platform's own guide for toolchains and runtime requirements.
- Do not publish artifacts or change system services, trust settings or operating-system startup unless explicitly asked.

## Component scopes

- [Native daemon and control/peer contracts](internal/core/AGENTS.md)
- [CLI](cmd/share/AGENTS.md), [LAN discovery](internal/discovery/AGENTS.md)
- [Direct connections across networks](internal/remote/AGENTS.md), [page for phones without the app](internal/guest/AGENTS.md)
- [Incremental sync](internal/syncplan/AGENTS.md), [optional compatibility](internal/compat/AGENTS.md)
- [Wails desktop](apps/desktop/AGENTS.md), [Android](mobile/AGENTS.md), [integration tests](tests/AGENTS.md)

Benchmark entry point: [benchmarks](benchmarks/AGENTS.md).
