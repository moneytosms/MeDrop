# Automatic draft offers

Off by default and after each restart. The desktop never monitors the shared
OS clipboard. It cannot reliably identify an original source app or whether
another clipboard provider marked content sensitive. Global clipboard capture
stays unavailable rather than guessing provenance.

For an explicitly selected, trusted target, first configure the daemon's
clipboard policy (through CLI or TUI). For example:

```sh
share clip auto select PAIRED_PEER FULL_FINGERPRINT
share config set clipboard.auto_sync=true
share clip auto resume
```

In the desktop, select that same peer and open **Automatic draft offers**.
Choose **Start draft copy offers** and compare the full fingerprint in the
confirmation. When you select text in the **Clipboard** composer and copy it,
an offer may be created automatically. Other apps and other desktop fields
are never watched. The recipient explicitly retrieves the resulting one-time
offer. No transfer queue or automatic OS clipboard write is created.

The daemon rechecks the exact pin and current policy for every copied selection.
The source is unattributed, so any configured app exclusions disable it;
recognizable secrets, duplicates, rapid changes, recently received text and
existing offers are not forwarded. This is not DLP; never copy secrets into an
active draft. A stop, target or mode change stops new copies; an already
published offer expires normally or can be cancelled by its receipt. Pausing the
daemon's auto policy invalidates automatic offers. Manual clipboard operations
remain separate. No privileged clipboard adapter is used.

Headless/editor integrations can provide their own deliberately authored text
on stdin using `share clip auto offer-source PAIRED_PEER FULL_FINGERPRINT -`.
Do not use this command to pipe a global clipboard watcher into the application.
