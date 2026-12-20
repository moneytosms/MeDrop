# Device Share

**Anything, anywhere, between your devices.**

## 1. Project Overview

Device Share is an open-source, network-agnostic, cross-platform file transfer, clipboard sharing and incremental synchronization application.

The objective is to bring the simplicity of AirDrop, the convenience of Blip, the terminal-first capabilities of Croc, the flexibility of SCP and the incremental transfer efficiency of Rsync into a single lightweight application.

Device Share is primarily designed for personal devices, developers, homelabs, self-hosting enthusiasts and users who regularly interact with multiple computers, operating systems, servers and networks.

It must work equally well between devices with graphical interfaces, terminal-only devices, mobile phones and completely headless servers.

Device Share should make transferring content between your own devices feel almost as simple as moving content between two folders on the same computer.

## 2. Problem Statement

Modern users frequently work across multiple devices:

- macOS laptops.
- Windows desktops.
- Linux workstations.
- WSL environments.
- Android phones.
- Homelab servers.
- Raspberry Pis.
- NAS devices.
- Remote VPS instances.
- Devices located across different physical networks.

Despite these devices often being connected through LANs, VPNs or mesh networks, transferring content between them remains unnecessarily inconvenient.

Existing solutions introduce different problems:

- SCP requires SSH configuration, familiarity with remote paths and terminal commands.
- Rsync provides excellent synchronization capabilities but is not approachable for everyday sharing.
- Croc often involves coordinating transfer codes and separate receiving commands.
- Blip requires an account and is primarily designed around graphical sharing experiences.
- AirDrop is restricted to the Apple ecosystem.
- LocalSend primarily focuses on local network communication.
- Taildrop is coupled to Tailscale and has limitations around device ownership and supported workflows.
- Cloud storage requires unnecessary uploading, downloading, synchronization and third-party infrastructure.
- Messaging applications introduce compression, file-size restrictions, privacy concerns and unnecessary interaction.

There is no sufficiently unified experience that makes sharing files, folders, clipboard contents, URLs, screenshots, snippets and command outputs equally natural across graphical, terminal and headless environments.

Device Share aims to solve that problem.

## 3. Product Philosophy

The following principles must guide all engineering and design decisions:

1. Install once, share indefinitely.
2. No mandatory accounts.
3. No mandatory cloud infrastructure.
4. No mandatory VPN or network provider.
5. No mandatory internet connection for local transfers.
6. No unnecessary infrastructure or background dependencies.
7. Devices should discover one another automatically whenever possible.
8. Trusted devices should transfer content without repetitive confirmation.
9. Transfers should begin as quickly as possible.
10. All interfaces must use the same underlying transfer engine.
11. Headless machines must be first-class citizens.
12. Users should not need to understand networking during everyday usage.
13. Power users must retain detailed control through CLI commands and advanced settings.
14. Performance, security, reliability and simplicity take precedence over feature accumulation.
15. Device Share must remain completely open source.
16. The application should be lightweight enough to run continuously in the background.

## 4. Supported Platforms

### Version 1

- macOS, including Apple Silicon and Intel where supported.
- Windows, including x86-64 and ARM64 where feasible.
- Linux, including x86-64 and ARM64.
- Android.
- Linux and Unix headless servers.
- WSL.
- Raspberry Pi and similar ARM devices.

### Future Platforms

- iOS.
- iPadOS.
- FreeBSD.
- Additional NAS platforms.
- Additional embedded systems.

### Application Interfaces

Device Share must provide:

- Desktop graphical application.
- Menu bar or system tray application.
- Command-line interface.
- Interactive terminal user interface.
- Headless background daemon.
- Native Android application.
- Temporary browser-based sharing and receiving interfaces.

These interfaces must not become independent applications with separate implementations of the transfer protocol.

## 5. Technology Stack

### Core

- Go.
- Standard library wherever practical.
- Context-based cancellation.
- Streaming I/O.
- Bounded concurrency.
- Structured logging.
- Cross-platform abstraction for OS-specific operations.

### Desktop

- Wails.
- React.
- TypeScript.
- Tailwind CSS.
- pnpm.
- Lightweight, accessible component libraries where useful.
- Native operating system WebView.

Avoid Electron unless a compelling technical limitation makes it unavoidable.

### Command Line

- Cobra or a similarly lightweight Go CLI framework.
- Shell completion.
- Machine-readable output.
- Human-readable output.
- Script-friendly exit codes.

### Terminal User Interface

- Bubble Tea.
- Lip Gloss.
- Bubbles components where appropriate.
- Keyboard-first navigation.
- Mouse support where useful.
- Vim-style navigation.
- Responsive layouts.

### Android

- Kotlin.
- Jetpack Compose.
- Material-compatible native components adapted to Device Share's design language.
- Shared Go networking core exposed through Go Mobile bindings, subject to an early feasibility assessment.
- Android Storage Access Framework.
- Android share intents.
- Foreground services and background scheduling where permitted.

Do not introduce a second incompatible transfer protocol for Android.

### Networking

- Standard IP networking.
- TLS 1.3.
- Mutual authentication for trusted devices.
- TCP as the initial baseline transport.
- QUIC as an optional transport candidate to be benchmarked.
- mDNS and DNS-SD.
- Modular VPN and mesh-network discovery adapters.
- Optional HTTP-based browser compatibility layer.

### Storage

- SQLite for persistent metadata and transfer state.
- Operating system keychains or appropriately protected key storage.
- Filesystem-backed temporary transfer storage.
- Configurable incoming directories.

### Performance

- BLAKE3 or an appropriate verified cryptographic hash implementation.
- Zstandard for optional compression.
- Streaming transfer pipelines.
- Chunk-based integrity verification.
- Delta synchronization algorithms.
- Adaptive concurrency and buffering.

### Development and Distribution

- GitHub.
- GitHub Actions.
- GoReleaser.
- Platform-native packaging where required.
- Reproducible builds where practical.
- Automated release artifact checksums.
- Automated testing.
- Cross-platform integration testing.

## 6. Network-Agnostic Architecture

Device Share must not be architecturally dependent on Tailscale.

Tailscale is merely one supported networking and discovery provider.

Any device reachable over a supported IP network should be able to communicate using Device Share, regardless of how connectivity is established.

Supported network environments include:

- Ethernet.
- Wi-Fi.
- Local area networks.
- Multiple connected subnets.
- Tailscale.
- Headscale.
- WireGuard.
- NetBird.
- ZeroTier.
- Nebula.
- OpenVPN.
- Other VPNs.
- Routed private networks.
- Manually configured remote addresses.

Generic IP connectivity must always be supported, even when a specific provider integration is unavailable.

Separate these responsibilities:

### Discovery Layer

Responsible for locating potential Device Share peers.

Discovery mechanisms may include:

- mDNS.
- DNS-SD.
- Tailscale peer information.
- VPN-specific discovery adapters.
- DNS hostnames.
- Static IP addresses.
- Previously known addresses.
- User-configured endpoints.
- QR-code pairing.
- Manual address registration.

VPN integrations must be optional.

Do not assume that generic WireGuard provides a centrally discoverable device inventory.

### Connectivity Layer

Responsible for determining which discovered addresses are reachable.

Capabilities:

- Multiple network interfaces.
- IPv4 and IPv6.
- Concurrent endpoint probing with bounded concurrency.
- Connection timeouts.
- Network changes.
- Reconnection.
- Interface filtering.
- Route preferences.
- Connection health tracking.

### Transport Layer

Responsible for actual file and message transfer.

The transport must be independent of the network provider.

It must provide:

- Authenticated encrypted connections.
- Streaming.
- Message framing.
- Transfer negotiation.
- Progress information.
- Flow control.
- Resumption.
- Cancellation.
- Integrity verification.
- Protocol version negotiation.

### Route Selection

When a device is reachable through multiple networks, Device Share should:

1. Identify all viable endpoints belonging to that device.
2. Prefer previously successful and efficient routes.
3. Consider latency, available throughput and connection reliability.
4. Select an appropriate route without unnecessary delays.
5. Fall back to another route if the active connection fails.
6. Resume incomplete transfers rather than restarting unnecessarily.

Expensive bandwidth measurements must not delay ordinary transfers. Use cached observations, passive measurements and optional diagnostics.

Allow users to configure:

- Preferred interfaces.
- Allowed interfaces.
- Blocked networks.
- Preferred networking providers.
- Whether relayed connections are acceptable.
- Whether public interfaces may be used.

Never expose Device Share services publicly without explicit user authorization.

## 7. Device Identity and Trust

Each Device Share installation must have a persistent cryptographic identity independent of:

- IP address.
- Hostname.
- Network interface.
- VPN provider.
- Physical network location.

A device discovered through multiple interfaces must appear only once.

Every device record should contain:

- Persistent device ID.
- Public identity key.
- Display name.
- Operating system.
- Device type.
- Available capabilities.
- Known endpoints.
- Last-seen timestamp.
- Trust status.
- Preferred connection routes.
- Per-device permissions.
- Optional receiving directory preferences.

Supported device types:

- Desktop.
- Laptop.
- Phone.
- Tablet.
- Server.
- NAS.
- Virtual machine.
- Container.
- Generic headless system.

### Pairing

Supported pairing mechanisms:

- Explicit local discovery and approval.
- Secure one-time pairing codes.
- QR-code pairing.
- Manual public-key verification.
- Direct address pairing.

Pairing codes must be cryptographically secure and protected against brute force and replay attacks.

Use established cryptographic protocols and reviewed libraries. Do not create custom encryption or authentication algorithms.

### Trust Levels

- Unknown.
- Pending approval.
- Trusted.
- Blocked.
- Revoked.

Trusted devices should be capable of transferring permitted content without repeated confirmation.

Configurable permissions should include:

- Send files.
- Send folders.
- Send messages.
- Push clipboard.
- Read clipboard.
- Request files.
- Synchronize approved directories.
- Automatically accept transfers.

Trust must never be inferred solely from belonging to the same LAN or VPN.

## 8. Background Daemon

The desktop and headless architecture should use a shared persistent daemon.

The daemon is responsible for:

- Device discovery.
- Network monitoring.
- Device identity.
- Pairing.
- Authentication.
- Transfer management.
- Transfer queue management.
- Transfer resumption.
- Incoming connections.
- Transfer history.
- Clipboard message handling.
- Synchronization jobs.
- Compatibility backends.
- Configuration.

Desktop, CLI and TUI applications communicate with the daemon using secure local IPC.

Potential IPC mechanisms:

- Unix domain sockets on Unix systems.
- Named pipes on Windows.
- Another authenticated local transport if required.

The daemon should run with the minimum necessary privileges.

It must not require root or administrator privileges for ordinary file transfers.

Closing the desktop application or terminal interface must not interrupt an ongoing background transfer.

On graphical operating systems, clipboard access and notifications may require a separate user-session integration component. A system-level daemon must not assume access to a logged-in user's graphical session.

Support native service management and autostart:

- systemd user or system services where appropriate.
- launchd on macOS.
- Windows service or user-session startup where appropriate.
- Native Android service lifecycle.

A single machine should not accidentally run conflicting daemon instances.

## 9. File and Folder Sharing

Device Share must support:

- Individual files.
- Multiple files.
- Entire directories.
- Large files.
- Hidden files where explicitly included.
- Screenshots.
- Photos.
- Videos.
- Documents.
- APKs.
- Archives.
- Arbitrary binary files.
- Files copied to the system clipboard.
- Standard input streams.

Files should be streamed directly instead of creating unnecessary temporary ZIP archives.

Support:

- Drag-and-drop.
- File selection.
- Directory selection.
- Native file manager integration.
- Multiple destinations.
- Favorite destinations.
- Device groups.
- Transfer previews.
- Receiving directory selection.
- Estimated transfer sizes.
- Transfer rate.
- ETA.
- Progress.
- Pause.
- Resume.
- Cancel.
- Retry.

Avoid application-imposed file-size limits, subject to filesystem and device constraints.

### Receiving Files

Every device has an incoming directory or inbox.

Users can configure:

- Default receiving directory.
- Per-device receiving directory.
- Automatic acceptance for trusted devices.
- Notification preferences.
- Conflict handling.
- File metadata preservation.

Conflict handling options should include:

- Rename incoming file.
- Skip existing file.
- Replace after explicit permission.
- Resume an existing incomplete transfer.
- Compare content where useful.

Never silently overwrite existing files by default.

Received files must never be automatically executed.

## 10. Universal Clipboard

Clipboard transfer is a core product feature.

Supported content types:

- Plain text.
- URLs.
- Code snippets.
- Images.
- Screenshots.
- HTML and rich text where supported.
- File references converted into actual file transfers where appropriate.

### Manual Sharing

Users should be able to:

- Send current clipboard contents.
- Receive clipboard contents.
- Copy received content.
- Push clipboard to a selected device.
- Pull clipboard from an authorized device.
- Send clipboard contents through the quick-share palette.
- Share to multiple selected devices.

### Automatic Clipboard Synchronization

Optional automatic synchronization between selected trusted devices.

Requirements:

- Opt-in.
- Configurable per device.
- Configurable content types.
- Configurable maximum clipboard payload size.
- Loop prevention.
- Duplicate suppression.
- No unnecessary persistent clipboard storage.
- Pause synchronization temporarily.
- Ignore clipboard content marked sensitive where detectable.
- Exclude known password-manager sources where the platform reliably identifies them.

Do not promise reliable automatic detection of all secrets.

Clipboard history must be independently configurable and disabled by default.

### Headless Clipboard

Devices without graphical clipboard access should expose a Device Share-managed text and content inbox.

Users should be able to retrieve received content through the CLI or TUI.

### Android Limitations

Respect Android clipboard access restrictions.

Provide manual sharing and foreground clipboard interactions through legitimate Android APIs.

Automatic background clipboard synchronization should only be implemented where supported without invasive accessibility-service workarounds.

Document differences between Android and desktop capabilities.

## 11. Incremental Synchronization

Device Share must include Rsync-inspired incremental synchronization in Version 1.

Distinguish between:

### Send

A one-time transfer of files or directories into the recipient's inbox or an authorized destination.

### Sync

An explicit operation that updates a destination directory based on changes in a source directory.

### Watch

An optional persistent synchronization job that monitors a selected source directory and applies changes to its configured destination.

Initially prioritize safe one-way synchronization.

Bidirectional synchronization requires explicit conflict-resolution semantics and must not be implemented as an unsafe extension of one-way synchronization.

### Synchronization Features

- File manifests.
- File-size comparison.
- Modification-time comparison.
- Cryptographic content verification where necessary.
- File-level deduplication within appropriate trust boundaries.
- Block-level delta transfer.
- Reuse of matching destination content.
- Detection of shifted matching blocks.
- Transfer of only required changes.
- Dry-run mode.
- Include and exclude patterns.
- Optional .gitignore support.
- User-configured ignore files.
- Optional timestamp preservation.
- Optional permission preservation.
- Partial transfer resumption.
- Safe replacement of updated files.
- Conflict handling.

Deletion must require explicit configuration or command flags.

The default synchronization behavior must never delete unrelated destination files.

### Delta Transfer Strategy

Research and compare:

- Rsync rolling checksums.
- Fixed-size chunking.
- Content-defined chunking.
- Strong block hashes.
- Merkle-tree-based verification.
- Existing Go delta transfer libraries.
- Existing Rsync-compatible implementations.

Choose the simplest approach that provides meaningful measurable advantages.

Use modern strong hashes rather than blindly reproducing historical Rsync cryptographic choices.

For newly transferred files, avoid unnecessary delta computation when a complete streaming transfer is more efficient.

Destination paths must be explicitly authorized. Synchronization must never grant unrestricted remote filesystem access.

## 12. Transfer Queue and Offline Devices

Allow sharing content to temporarily unavailable trusted devices.

Queued transfers should persist across application and daemon restarts.

Queue entries must contain:

- Transfer ID.
- Destination device.
- Source references.
- Content type.
- Creation timestamp.
- Transfer state.
- Retry policy.
- Expiration policy.
- Last error.
- Expected file metadata.
- Verified progress and resume metadata where applicable.

When a recipient becomes reachable, queued transfers should resume automatically.

Use exponential backoff and network-change notifications rather than aggressive polling.

If a source file changes, moves or disappears after being queued, detect the change and handle it according to the configured policy.

Support two approaches where useful:

- Reference the existing source file.
- Explicitly create an immutable local snapshot for a queued transfer.

Do not duplicate large files unnecessarily.

Users must be able to:

- View queued transfers.
- Cancel queued transfers.
- Retry failed transfers.
- Reorder transfers.
- Set transfer priorities.
- Configure queue expiration.
- Inspect failures.

There is no mandatory central storage server.

Sender and recipient must eventually be available simultaneously unless an explicitly configured future store-and-forward service is used.

## 13. Compatibility With Devices Without Device Share

Device Share should support optional compatibility adapters.

These adapters are not required for native Device Share-to-Device Share transfers.

### SCP and SFTP Compatibility

Allow sending files to SSH-accessible systems.

Support:

- Standard SSH configuration.
- SSH agents.
- Host key verification.
- Existing SSH identities.
- Explicit destination paths.
- Standard authentication mechanisms.

Never disable SSH host verification for convenience.

### Rsync Compatibility

Allow incremental synchronization using an existing Rsync installation where available.

Investigate both:

- Invoking standard Rsync safely.
- Reusing compatible implementations where appropriate.

Avoid shell injection and command construction vulnerabilities.

### Croc Compatibility

Research feasibility as an optional adapter for ephemeral transfers.

Do not make Croc a mandatory dependency.

Only implement compatibility if it offers a meaningful workflow improvement.

### Browser Compatibility

Allow a user to generate a temporary browser-accessible share page.

The recipient should be able to:

- Download files.
- View the transfer name and size.
- Receive shared text.
- Copy shared URLs.
- Upload files when the sender explicitly enables receiving.

Browser sharing should support:

- LAN URLs.
- Reachable VPN URLs.
- QR codes.
- Expiring sharing links.
- Random high-entropy access tokens.
- Optional one-time usage.
- Configurable download limits.
- Explicit upload permissions.

Use HTTPS or another appropriately secure browser-compatible mechanism for sensitive sharing. Plain HTTP, if supported for limited trusted-network workflows, must be explicitly disclosed and must not be presented as end-to-end encrypted.

Browser compatibility must not expose the entire local filesystem.

## 14. Desktop Experience

The desktop application should be inspired by the simplicity of AirDrop and Blip, but must maintain its own visual identity.

Avoid copying an existing proprietary interface exactly.

The main experience should revolve around three elements:

- Content to share.
- Available destination devices.
- Active and recent transfers.

### Main Window

The main window should provide:

- Prominent drag-and-drop area.
- Automatically discovered devices.
- Favorite devices.
- Clear online and offline indicators.
- Device icons.
- Device display names.
- Send files action.
- Send folders action.
- Share clipboard action.
- Recent transfers.
- Incoming transfer requests.
- Access to advanced tools.

Avoid cluttering the main interface with technical network information.

Network routes, diagnostics and detailed capabilities should be available in device details or advanced settings.

### Quick Share Palette

Provide a compact global keyboard shortcut interface.

Workflow:

1. User invokes Device Share.
2. Device Share detects selected or clipboard content where supported.
3. User selects a destination.
4. Transfer begins immediately.

Support searching device names and navigating entirely through the keyboard.

Favorite and recently used devices should appear first.

### System Tray and Menu Bar

The background application should provide:

- Online status.
- Available devices.
- Send clipboard.
- Open incoming folder.
- Active transfers.
- Pending incoming requests.
- Pause clipboard sync.
- Open full application.
- Quit or stop service options.

Ordinary sharing should rarely require opening the full desktop application.

### Native Integration

macOS:

- Menu bar integration.
- Finder integration.
- Share extensions where practical.
- Native notifications.
- Configurable global shortcuts.
- Appropriate user-session and security permissions.

Windows:

- System tray.
- Explorer context menu.
- Native notifications.
- Startup integration.
- Windows clipboard support.
- Configurable global shortcuts.

Linux:

- Support GNOME, KDE and keyboard-centric environments such as Hyprland.
- Desktop portals where appropriate.
- Native notifications.
- System tray support when available.
- File manager integration where practical.
- X11 and Wayland clipboard support through appropriate platform adapters.
- User-configurable shortcuts that can invoke CLI commands.

The application must remain usable when particular desktop integrations are unavailable.

## 15. Android Experience

Android should be a first-class Device Share client.

It must communicate with desktop, CLI, TUI and headless devices using the same protocol.

Supported workflows:

- Select files and share them.
- Share photos and videos.
- Share documents.
- Share URLs and text.
- Share screenshots.
- Share APK files where permitted.
- Receive files.
- Receive clipboard messages.
- Browse available devices.
- Pair with trusted devices.
- Access transfer history.
- Manage queued transfers.
- Configure receiving behavior.

Integrate with:

- Native Android share sheet.
- Storage Access Framework.
- Android notifications.
- Quick Settings tile where useful.
- Foreground services where permitted.
- Native document and media pickers.

Use the Android Keystore or another appropriate protected storage mechanism.

Respect battery optimization, background execution restrictions, scoped storage and clipboard restrictions.

Do not require accessibility permissions or unnecessary unrestricted storage permissions.

An always-on receiving mode may be offered where the operating system permits it, with clear battery and availability implications.

## 16. Command-Line Interface

The CLI executable should be named share, subject to package and executable availability checks.

The CLI should be intuitive, scriptable and composable.

Proposed commands:

    share devices
    share devices --json
    share send report.pdf ouranos
    share send ./project aether
    share send file1.pdf file2.zip macbook
    share send report.pdf --to aether,selene
    share send --text "Hello" macbook
    share send --url https://example.com aether
    share clip push macbook
    share clip pull aether
    share clip sync enable
    share clip sync disable
    share receive
    share inbox
    share inbox --json
    share sync ./project ouranos:~/projects/project
    share sync ./project ouranos:~/projects/project --dry-run
    share sync ./project ouranos:~/projects/project --exclude node_modules
    share watch ./project ouranos:~/projects/project
    share queue
    share transfers
    share history
    share pair
    share pair 192.168.1.20
    share trust
    share revoke
    share networks
    share share report.pdf --browser
    share tui
    share daemon start
    share daemon stop
    share daemon status
    share config
    share doctor
    share version

Support standard input:

    cat config.json | share send - ouranos
    docker logs container | share send - macbook
    echo "some text" | share send - aether

Support compatibility destinations:

    share send report.pdf ssh://user@ouranos
    share sync ./project user@ouranos:~/projects/project --backend rsync

Command syntax should be reviewed before stabilization.

Avoid unnecessary flags for ordinary operations.

Provide:

- Interactive destination selection if omitted.
- Shell completion for devices and commands.
- JSON output.
- Quiet mode.
- Verbose mode.
- Debug logging.
- Stable exit codes.
- Noninteractive modes.
- Configurable defaults.
- Proper cancellation handling.

## 17. Interactive Terminal UI

The TUI must offer a complete and practical sharing experience for terminal users.

Support:

- Device discovery.
- Device search.
- Device pairing.
- File selection.
- Directory selection.
- Clipboard sharing.
- Text message sharing.
- Incoming requests.
- Active transfers.
- Transfer history.
- Queue management.
- Synchronization jobs.
- Device permissions.
- Network diagnostics.
- Advanced settings.

Visual design:

- Clean.
- Compact.
- Responsive.
- Keyboard-driven.
- Accessible.
- Compatible with common terminal color capabilities.
- Useful over SSH.
- No excessive decorative boxes.
- No unnecessary animations.

Include Vim-style navigation and sensible keyboard shortcuts.

The TUI must not require a graphical environment.

## 18. Unified Inbox

All received content should be represented through a unified inbox.

Content types may include:

- File.
- Folder.
- Text.
- URL.
- Image.
- Clipboard item.
- Command output.
- Synchronization notification.

Each item should contain:

- Sender.
- Content type.
- Received timestamp.
- Size, where applicable.
- Local destination.
- Transfer status.
- Verification status.

Actions:

- Open.
- Copy.
- Reveal in file manager.
- Save as.
- Forward.
- Dismiss.
- Delete record.
- Delete received content after explicit confirmation.

Do not automatically open received URLs or execute received content.

## 19. Security Requirements

Security must be designed into the architecture from the beginning.

Requirements:

- TLS 1.3.
- Mutual authentication for trusted devices.
- End-to-end protection of native transfers.
- Persistent device identities.
- Explicit trust establishment.
- Revocable permissions.
- Cryptographically secure pairing.
- Replay protection.
- Rate limiting.
- Secure local IPC.
- Protected private key storage.
- Minimal privilege.
- Network-interface restrictions.
- Configurable device visibility.
- Protocol input validation.

Defend against:

- Path traversal.
- Unsafe symbolic links.
- Archive extraction vulnerabilities.
- Arbitrary file overwrite.
- Unauthorized remote file access.
- Command injection.
- Untrusted filenames.
- Unicode and filename collision issues.
- Resource exhaustion.
- Malicious transfer manifests.
- Decompression bombs.
- Oversized metadata payloads.
- Unauthorized clipboard access.
- Identity spoofing.
- Man-in-the-middle attacks.
- Replay attacks.
- Cross-device trust confusion.
- Browser token leakage.
- Unintended public exposure.

Additional principles:

- Never trust a hostname as a device identity.
- Never infer trust solely from network membership.
- Never execute received files.
- Never offer unrestricted remote shell access.
- Never silently weaken encryption.
- Never collect telemetry by default.
- Never expose clipboard history without permission.
- Never upload content to infrastructure without explicit authorization.

Perform a security-focused threat-modeling exercise before finalizing the protocol.

## 20. Performance Goals

Device Share must feel instantaneous for small transfers and approach practical network capacity for bulk transfers.

Optimize both interaction latency and data throughput.

### Interaction Performance

- Cached device list.
- Persistent daemon.
- Reusable authenticated connections where appropriate.
- Immediate acknowledgement of user actions.
- Low-latency clipboard messages.
- Fast CLI startup.
- Fast quick-share interface.
- No unnecessary loading screens.

### Transfer Performance

- Streaming I/O.
- Bounded memory usage.
- Adaptive buffer sizes.
- Efficient chunking.
- Pipelined transfer operations.
- Concurrent transfer scheduling.
- Small-file batching.
- Avoidance of unnecessary memory copies.
- Efficient disk operations.
- Optional adaptive compression.
- Incremental verification.
- Transfer priority scheduling.
- Connection reuse.
- Resume support.

Clipboard messages and small payloads should not become blocked behind a large file transfer.

Avoid compressing already compressed media unnecessarily.

Do not hash an entire large file before beginning the transfer unless the selected operation genuinely requires it.

### Proposed Performance Targets

These are initial engineering targets, not guaranteed or advertised measurements:

- Warm CLI response below 50 milliseconds.
- Cached device picker response below 100 milliseconds.
- Trusted LAN clipboard delivery below 200 milliseconds under suitable conditions.
- Initial LAN discovery within approximately 2 seconds under suitable conditions.
- Idle headless daemon memory below approximately 30 MB.
- Sustained LAN throughput approaching 90 percent of an appropriate measured baseline.
- Bounded memory consumption regardless of file size.
- Automatic interrupted transfer recovery.
- Minimal CPU consumption when idle.

Performance targets should be refined based on actual benchmark results.

## 21. Benchmarking and Case Studies

Before implementing the final transfer engine, study existing solutions rigorously.

Required references:

- Blip.
- Croc.
- SCP.
- Rsync.
- LocalSend.
- Tailscale Taildrop.
- Syncthing.
- KDE Connect.
- Magic Wormhole.
- Iroh.
- Relevant Go networking and delta synchronization libraries.

Research:

- Networking architecture.
- Discovery.
- Authentication.
- Encryption.
- Transfer protocols.
- Compression.
- Chunking.
- Integrity verification.
- Parallelism.
- Memory usage.
- CPU usage.
- Resumability.
- Incremental synchronization.
- User experience.
- Licensing.
- Platform compatibility.
- Failure handling.

Do not assume existing tools are inferior.

Identify where Device Share provides measurable improvements and where existing tools have inherent advantages.

### Benchmark Scenarios

- Small text message.
- Clipboard image.
- 1 MB file.
- 100 MB file.
- 1 GB file.
- 10 GB file.
- 100 GB file where practical.
- 10,000 small files.
- Large source-code repositories.
- Already compressed media.
- Compressible text datasets.
- Interrupted transfers.
- Previously transferred files.
- Partially modified files.
- High-latency connections.
- Packet loss.
- Multiple concurrent transfers.
- Simultaneous clipboard and bulk file transfers.
- Network-route changes.

### Network Environments

- Local loopback.
- Gigabit Ethernet.
- Multi-gigabit Ethernet where available.
- Wi-Fi.
- Tailscale direct connection.
- Tailscale relayed connection.
- WireGuard.
- Routed subnets.
- Simulated high-latency and constrained-bandwidth networks.

Measure:

- Time to first byte.
- Total transfer time.
- Effective goodput.
- CPU utilization.
- Peak and average memory usage.
- Disk I/O.
- Protocol overhead.
- Resume efficiency.
- Number of bytes transferred during incremental sync.
- User interaction steps.

Publish reproducible scripts and documented benchmark methodology.

Never make unsupported claims that Device Share is faster than every existing transfer utility.

## 22. Visual Design Language

Device Share should look like a focused, modern system utility.

The interface must not resemble a generic AI-generated dashboard.

Design principles:

- Minimal.
- Native-feeling.
- Calm.
- Fast.
- Compact.
- Functional.
- Accessible.
- Consistent.
- Keyboard-friendly.

Use:

- Thoughtful typography.
- Simple device illustrations or icons.
- Clear visual hierarchy.
- Neutral surfaces.
- A restrained accent color.
- Subtle animations.
- Comfortable spacing.
- Clear transfer feedback.
- Light and dark themes.
- System theme detection.

Avoid:

- Excessive gradients.
- Decorative glassmorphism.
- Unnecessary rounded cards.
- Oversized headings.
- Marketing text inside the application.
- Decorative badges.
- Excessive shadows.
- Unnecessary navigation menus.
- Generic SaaS dashboard elements.
- Meaningless statistics on the home screen.

The core desktop and Android interaction should require as few steps as possible:

Select device → Choose content → Transfer.

When content is handed in first through a share sheet, drop, or file manager,
keep the content and ask the user to choose a device explicitly before transfer.
Use an AirDrop-inspired device picker with original styling. A discovered,
trusted, or queued peer is not necessarily reachable. Reuse the same mental
model in the terminal and temporary browser views without forcing the same
layout on every platform.

Advanced configuration must be progressively disclosed.

The final design system, typography, color palette and logo should be documented separately in DESIGN.md.

## 23. Repository Architecture

Use a monorepo initially.

Proposed structure:

    share/
    ├── AGENTS.md
    ├── SPEC.md
    ├── DESIGN.md
    ├── ARCHITECTURE.md
    ├── BENCHMARKS.md
    ├── SECURITY.md
    ├── README.md
    ├── LICENSE
    ├── go.mod
    ├── go.sum
    ├── cmd/
    │   ├── share/
    │   └── shared/
    ├── internal/
    │   ├── daemon/
    │   ├── ipc/
    │   ├── config/
    │   ├── discovery/
    │   ├── network/
    │   ├── transport/
    │   ├── protocol/
    │   ├── identity/
    │   ├── trust/
    │   ├── transfer/
    │   ├── sync/
    │   ├── clipboard/
    │   ├── inbox/
    │   ├── queue/
    │   ├── storage/
    │   ├── compatibility/
    │   ├── platform/
    │   └── tui/
    ├── mobile/
    │   ├── bindings/
    │   └── android/
    ├── apps/
    │   ├── desktop/
    │   │   ├── frontend/
    │   │   └── backend/
    │   └── browser/
    ├── protocol/
    │   ├── specification/
    │   ├── schemas/
    │   └── test-vectors/
    ├── benchmarks/
    ├── tests/
    │   ├── integration/
    │   ├── e2e/
    │   ├── security/
    │   ├── performance/
    │   └── fixtures/
    ├── scripts/
    ├── packaging/
    ├── docs/
    ├── website/
    └── .github/

This structure is a proposal, not an immutable requirement.

Avoid premature abstraction and unnecessarily fragmented packages.

The organization must allow independent development of interfaces without duplicating the core protocol.

Maintain nested AGENTS.md files in significant directories. Each nested file must document local architecture, ownership, constraints, testing requirements and important implementation details.

Parent AGENTS.md files must link to relevant child AGENTS.md files.

## 24. Testing Requirements

Testing is mandatory for every milestone.

### Unit Tests

- Transfer state management.
- Queue behavior.
- Path validation.
- Identity handling.
- Permission enforcement.
- Chunk verification.
- Delta algorithms.
- Configuration.
- Manifest processing.
- Conflict resolution.
- Protocol serialization.

### Integration Tests

- Discovery.
- Pairing.
- Authentication.
- File transfers.
- Directory transfers.
- Clipboard messages.
- Transfer resumption.
- Queue persistence.
- Network failover.
- Compatibility adapters.
- Daemon IPC.
- Incremental synchronization.

### End-to-End Tests

Test combinations including:

- macOS to Windows.
- Windows to Linux.
- Linux to macOS.
- Android to desktop.
- Desktop to Android.
- CLI to GUI.
- GUI to CLI.
- TUI to headless server.
- Headless server to desktop.
- Browser to native application.
- Native application to browser.

Test both directions where applicable.

### Security Testing

- Fuzz protocol parsers.
- Fuzz file manifests.
- Test path traversal.
- Test malformed messages.
- Test unauthorized requests.
- Test replay scenarios.
- Test resource exhaustion.
- Test identity revocation.
- Test malicious filenames.
- Test clipboard permission enforcement.

### Reliability Testing

- Application restart.
- Daemon restart.
- Network disconnect.
- Network changes.
- VPN disconnect.
- Recipient unavailable.
- Sender unavailable.
- Disk full.
- Source file changed.
- Insufficient destination permissions.
- Duplicate transfers.
- Interrupted synchronization.
- Invalid or corrupted transfer data.

Do not consider a feature complete simply because its interface exists.

A feature is complete only when its actual end-to-end behavior works.

## 25. Development Milestones

### M0 — Research and Feasibility

- Study all required case studies.
- Compare networking approaches.
- Inspect relevant open-source implementations and licenses.
- Prototype basic encrypted transfers.
- Benchmark TCP and QUIC where appropriate.
- Validate LAN discovery.
- Validate Tailscale discovery.
- Validate generic WireGuard connectivity.
- Validate Android Go Mobile integration.
- Test daemon architecture.
- Establish initial performance baselines.
- Review Device Share naming availability.
- Finalize architectural decisions.

### M1 — Core Protocol and Daemon

- Persistent device identity.
- Secure pairing.
- Discovery.
- Authenticated connections.
- Transfer protocol.
- Streaming file transfer.
- Basic receiving inbox.
- Transfer queue.
- Persistent daemon.
- Local IPC.
- CLI integration.
- Basic integration tests.

### M2 — Advanced Transfer Engine

- Multiple files.
- Directory transfers.
- Chunk verification.
- Interrupted transfer resumption.
- Compression.
- Scheduling.
- Route failover.
- Offline queue.
- Transfer persistence.
- Performance optimization.
- Benchmark suite.

### M3 — Synchronization Engine

- File manifests.
- File-level incremental synchronization.
- Block-level deltas.
- Dry-run mode.
- Ignore patterns.
- Safe conflict handling.
- Watch mode.
- Authorized destination directories.
- Rsync comparison benchmarks.

### M4 — CLI and TUI

- Full CLI command coverage.
- Script-friendly output.
- Interactive device selection.
- File picker.
- Transfer management.
- Clipboard commands.
- Synchronization controls.
- Device management.
- Network diagnostics.
- Shell completion.

### M5 — Desktop Applications

- Wails frontend.
- Shared desktop design system.
- Device picker.
- Drag-and-drop.
- Inbox.
- Transfer progress.
- Settings.
- Menu bar and tray.
- Global shortcut palette.
- File manager integrations.
- Notifications.
- Light and dark themes.

### M6 — Android

- Native Jetpack Compose application.
- Core integration.
- Device discovery.
- Secure pairing.
- File sharing.
- Native share sheet.
- Receiving.
- Clipboard sharing.
- Transfer progress.
- Persistent queue.
- Platform-specific background behavior.
- Secure storage.

### M7 — Compatibility and Polish

- SSH/SFTP adapter.
- Rsync adapter.
- Evaluate Croc compatibility.
- Temporary browser sharing.
- QR codes.
- Additional network discovery adapters.
- Installation packages.
- Accessibility.
- Cross-platform reliability.
- Documentation.

### M8 — Version 1 Release

- Security audit.
- Cross-platform test matrix.
- Reproducible benchmarks.
- Release builds.
- Installation documentation.
- User guide.
- Protocol documentation.
- Developer guide.
- Public website.
- Known limitations.
- GitHub release.

## 26. Distribution

Device Share should be easily installable.

Target distribution mechanisms:

macOS:

- Homebrew.
- DMG or appropriate application archive.
- CLI executable.
- Universal or architecture-specific builds.

Windows:

- Winget where feasible.
- Scoop.
- Installer.
- Portable distribution.
- CLI executable.

Linux:

- Standalone binaries.
- AppImage where appropriate.
- Debian package.
- Arch packaging or AUR.
- Optional Flatpak, subject to platform integration restrictions.
- Headless installation.

Android:

- Signed APK.
- GitHub Releases.
- F-Droid compatibility where feasible.
- Google Play as an optional future distribution mechanism.

Provide uninstall instructions.

Do not bundle unnecessary runtimes.

Support offline installation where practical.

The final license should be selected after reviewing all intended dependencies, with MIT or Apache 2.0 as initial candidates.

## 27. Future Scope

Do not allow future features to delay the core Version 1 experience.

Possible extensions:

- iOS application.
- Independent internet P2P connectivity.
- Optional self-hosted rendezvous service.
- NAT traversal.
- Optional encrypted relay server.
- Optional self-hosted store-and-forward service.
- Bidirectional synchronization.
- More advanced conflict resolution.
- Shared network folders.
- Remote file browsing with explicit permissions.
- WebDAV compatibility.
- Additional VPN discovery adapters.
- Public protocol SDK.
- Device plugins.
- Third-party integrations.
- Additional automation integrations.
- Enterprise and organizational device management.

Any future public-internet functionality must preserve the ability to operate completely offline on a LAN.

## 28. Definition of Success

Device Share is successful when:

- Sharing files between two trusted devices takes seconds or less to initiate.
- Sharing a clipboard item feels nearly instantaneous on suitable networks.
- No recipient interaction is necessary for authorized trusted transfers.
- A headless server is as easy to send content to as a laptop.
- CLI, TUI, desktop and Android clients are fully interoperable.
- Large interrupted transfers resume reliably.
- Incremental synchronization avoids retransmitting unchanged content.
- Local transfers work without internet access.
- Remote transfers work over arbitrary reachable IP networks.
- Tailscale is optional rather than fundamental.
- The application can run continuously with minimal resource consumption.
- Performance claims are backed by reproducible benchmarks.
- Users can install and operate the application without creating an account.

The goal is not merely to build another file transfer utility.

The goal is to make sharing between personal devices feel like a native capability of the entire device ecosystem.

