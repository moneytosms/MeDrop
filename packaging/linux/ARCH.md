# Arch Linux package staging

This generates a review-only binary package recipe from the two Linux
release tarballs and SHA-256 sidecars created by the existing portable
builder. The package contains CLI and daemon executables, not a desktop
AppImage. No archive is uploaded, installed, or executed during staging.

```sh
./packaging/linux/build-release.sh 0.1.0 amd64 ./staged-archives
./packaging/linux/build-release.sh 0.1.0 arm64 ./staged-archives
python3 packaging/linux/stage-arch.py 0.1.0 v0.1.0 \
  ./staged-archives ./arch-recipe
python3 packaging/linux/test-stage-arch.py
```

The stager rejects incorrect sidecars, duplicate/missing/unexpected tar
paths, links, oversized entries and mismatched ELF architectures. It emits
an architecture-specific `PKGBUILD` with the exact intended release-tag
URLs and SHA-256 values; archive hashes are not signing or proof that the
archives have been published. Binary stripping/debug generation is disabled
so packaging does not alter the exact shipped executable bytes. It installs
only the four commands, documentation and MIT copyright notice, including
an **inert documentation-only** user-service example. The optional Python
user-service helper remains an explicit user choice (pass
`--daemon /usr/bin/shared`).

On Arch/Omarchy, a maintainer must review the recipe and verify the final
release assets before using the standard [PKGBUILD](https://man.archlinux.org/man/PKGBUILD.5.en)
and [makepkg](https://man.archlinux.org/man/makepkg.8.en) workflows.
`makepkg --verifysource` checks the staged upstream source archive against
the manifest; `makepkg` builds the package without installing it. Native
`makepkg`, package installation/removal, signatures and the target-machine
workflow are still release tests, not established by the synthetic staging
tests in this directory. Do not rename, sign, or publish the recipe as an
official AUR package without a separate maintainer review. On explicit
installation by the user, stop/remove any manually installed service
before uninstalling with the package manager; private user state remains
outside the package payload.
