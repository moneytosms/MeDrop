# Build versus reuse

| Reference | Where it fits | Implication |
| --- | --- | --- |
| [Croc](https://github.com/schollz/croc) and [Magic Wormhole](https://magic-wormhole.readthedocs.io/en/latest/welcome.html) | Code-based transfers to occasional contacts | Keep useful workflows distinct from durable pairing. No relay or rendezvous is required for an already reachable peer. |
| [OpenSSH scp](https://man.openbsd.org/scp) and [SFTP](https://man.openbsd.org/sftp) | Exchange with existing SSH-accessible hosts | Reuse an installed client rather than implementing SSH or host-key policy. Do not equate its permissions with those of the native daemon. |
| [Rsync algorithm](https://rsync.samba.org/tech_report/) | Incrementally update known destination files | Compare whole-file, fixed chunks and rolling checksums; selecting the same transfer strategy for tiny and huge files can be wasteful. |
| [LocalSend](https://github.com/localsend/protocol) | LAN-oriented sharing and discovery | Good usability reference; maintain a manual endpoint independent of multicast. |
| [Taildrop](https://tailscale.com/docs/features/taildrop) | Quick sharing on one provider network | Treat provider tooling as optional discovery, not as device identity. |
| [Syncthing](https://docs.syncthing.net/specs/bep-v1.html) | Persistent folder convergence using block metadata | One-way explicit deployment is simpler than continuous bidirectional reconciliation. |
| [KDE Connect](https://kdeconnect.kde.org/) | Companion integration, file sharing, clipboard | Distinguish the OS session from a headless service. Do not grant a service access to a user session by default. |
| [Iroh](https://github.com/n0-computer/iroh) | QUIC with connectivity tooling | Consider only if route and resumability benchmarks justify the additional integration. |
| [Blip](https://blip.net/) | Cross-device quick-share workflow | Study interaction steps separately from transport performance. |

Links identify external designs, not dependencies, license clearance, or
compatibility claims. Pin and audit exact artifacts before distributing a
runtime. No upstream code is copied by this note.
