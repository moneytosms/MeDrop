# Desktop client
Parent: [root AGENTS](../../AGENTS.md). This directory owns the Wails process, native dialogs and React view. It must not implement peer transport, launch the daemon implicitly, or expose the bearer token to the WebView. Treat received names, paths and text as data and never open or execute them implicitly. State selection is explicit with `--state`. Use MeDrop for public display branding while preserving existing neutral commands, protocol and state identifiers.

Tests and setup: [README](README.md).
