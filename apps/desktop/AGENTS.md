# Desktop client
Parent: [root AGENTS](../../AGENTS.md). This directory owns the Wails process, native dialogs and React view. It must not implement peer transport, launch the daemon implicitly, or expose the bearer token to the WebView. Treat received names, paths and text as data and never open or execute them implicitly. State selection is explicit with `--state`. Keep release branding provisional.

Tests and setup: [README](README.md).
