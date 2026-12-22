# Windows reviewed create-only sync: not enabled

The Windows native reviewed-create receiver remains unsupported. There is no less-safe fallback to replace/move a mutable pathname or an existing destination.

## Available primitives

The pinned x/sys Windows package exposes `NtCreateFile`, `NtSetInformationFile`, and file-handle attribute/identity queries. Microsoft's [NtCreateFile contract](https://learn.microsoft.com/en-us/windows/win32/api/winternl/nf-winternl-ntcreatefile) supports a directory-relative object name and exclusive creation. The [native FILE_RENAME_INFORMATION contract](https://learn.microsoft.com/windows-hardware/drivers/ddi/ntifs/ns-ntifs-_file_rename_information) supports a held source file, a target directory handle, a simple relative target filename, and refusal to replace an existing target. These can potentially support same-volume, no-replace publication from a verified held file.

This is **not yet sufficient** for the current product contract. The receiving root is ordinary user-visible storage. It may be renamed, changed into a reparse point, or reached via alternate Windows volume/short-name aliases. A no-follow flag on an individual leaf or a string comparison is not an atomic containment guarantee. In particular:

- The [OBJECT_ATTRIBUTES contract](https://learn.microsoft.com/en-us/windows/win32/api/ntdef/ns-ntdef-_object_attributes) describes rejecting reparse traversal, while the user-mode NtCreateFile documentation is narrower about supported flags. The safe behavior must be confirmed for filesystem-relative opens and supported Windows versions, with no permissive fallback.
- Microsoft's [FSCTL_SET_REPARSE_POINT object-store specification](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-fsa/4aeefef8-92c3-4abc-af7a-a610caf8a165) includes attribute-write access as sufficient authorization. Denying data-write/delete sharing is not an established guarantee that a directory's reparse metadata cannot change.
- Native rename can perform a fresh target-directory open. Its interface has no equivalent explicit reparse-rejection flag for that internal step. Rechecking the reparse tag just before the syscall leaves a race.
- A full solution must anchor to a local fixed-volume identity, retain no-reparse ancestor handles throughout the review, check grant/state-tree overlap by filesystem identity rather than spelling, and establish that publication remains bound to the approved object despite concurrent directory/reparse changes. It must prevent alternate data streams, unexpected attributes/ACL inheritance, and unsupported filesystem/domain changes, and dispose of only the exact held stage on failure. None of those may be replaced by a check-then-path-rename.

## Native feasibility fixtures

The Windows-only test file checks primitives in fresh test-owned temporary NTFS directories: single-component relative opens, exclusive new staging file with a held data handle, refusal of a second data write/delete handle, a target collision that preserves bytes, a held-source no-replace relative rename into a sibling directory, exact resulting bytes, and reparse-entry rejection in a fixture requiring the ability to create a Windows symlink. The fixture never alters an actual receiving directory, enables a production code path, or assumes that all native behavior is proven merely by cross-compilation.

The primitive fixtures are disabled by default so experimental runtime behavior cannot break the ordinary suite. To execute explicitly on native Windows PowerShell (on local NTFS, with developer mode or symlink permission enabled):

```powershell
$env:DEVICE_SHARE_WINDOWS_GUARDED_PROBE = '1'
go test ./internal/core -run 'TestWindowsGuardedCreate.*Feasibility' -count=1 -v
Remove-Item Env:DEVICE_SHARE_WINDOWS_GUARDED_PROBE
```

An opt-in failure, unsupported filesystem, or unavailable symlink fixture fails the experiment instead of reporting a misleading skip. The normal Windows suite still asserts that the production capability is disabled.

Passing this fixture on hosted Windows would establish only those basic operations. Additional adversarial tests that mutate directory reparse attributes, ancestor identity, volume aliases and target names before and during commit, and a supported platform contract that makes the operation safe under those changes, are required before enabling guarded create on Windows. A native runtime failure should remain a blocker rather than trigger a weaker fallback.
