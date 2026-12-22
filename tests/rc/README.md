# Combined candidate paired terminal tests

On Linux with Go, Python 3 and the optional Python pexpect test dependency:
`./tests/rc/run.sh`.

Builds exact-tree CLI/daemon binaries in a disposable directory and executes
five real paired-loopback terminal fixtures. All state and received content is
synthetic and temporary. The wrapper forces test file-backed identities so it
does not modify a platform keyring. No physical clipboard, camera, public
listener or multicast is used. Existing ordinary Go tests also cover the
component APIs and failure cases.

The fixtures are integration evidence, not a substitute for actual phone,
desktop, LAN/VPN or native security testing. They use dynamically allocated
loopback ports and finite timeouts; a failed fixture is not a readiness claim.
