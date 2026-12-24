# Desktop client
Parent: [root AGENTS](../../AGENTS.md). This directory owns the Wails process, native dialogs and React view. It must not implement peer transport or expose the bearer token to the WebView. It may start the bundled engine itself when none is running (`StartEngine`, from the home screen's first failed request). That engine opens no peer listener until the person turns Receiving on. Any other engine start, and any listen address, needs an explicit choice (Settings > Advanced > Connection). Treat received names, paths and text as data and never open or execute them implicitly. State selection is explicit with `--state`. Use MeDrop for public display branding while preserving existing neutral commands, protocol and state identifiers.

Tests and setup: [README](README.md).
