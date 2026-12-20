# Integration test guidance

Use temporary state and inbox roots, local dynamically allocated ports, and
bounded timeouts. Never use real clipboard contents, peer credentials, remote
devices, or LAN multicast by default. Test through the real public entry point
when available. Report unsupported combinations instead of declaring parity
from mocks or cross-compilation.
