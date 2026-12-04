# Stable Linux release checklist

Every published stable CLI version is released on both [GitHub](https://github.com/wsmajt/opentracker/releases) and the [AUR](https://aur.archlinux.org/packages/opentracker-cli) from the same tag, in the same release session. This applies to stable releases, not to every commit on `main`. For example, GitHub tag `v1.6.2` corresponds to CLI `1.6.2` and a new AUR package version of `1.6.2-1`.

## Prepare the tag and draft

1. Set `VERSION` in the [Makefile](../Makefile) and `pkgver` and `_version` in the source repository's [PKGBUILD](../PKGBUILD) to the new CLI version. Reset `pkgrel` to `1` for the new version and regenerate [`.SRCINFO`](../.SRCINFO) with `makepkg --printsrcinfo > .SRCINFO`. Leave `SKIP` in these source templates: they are inside the archive of the tag they reference, so embedding that archive's SHA-256 there would change the archive being hashed.
2. Verify the version changes are in the intended release commit. Create and push a new stable `vMAJOR.MINOR.PATCH` tag for that commit. Treat the tag as immutable from the moment it is pushed; never move it or delete and recreate it.
3. Check the [Linux release workflow](../.github/workflows/release.yml). A tag push triggers it; manual dispatch from `main` takes an existing stable tag. It builds from the resolved commit on native Linux `amd64` and `arm64` runners, checks that each binary reports the tag version without `v`, and creates a GitHub **draft** containing `opentracker-<tag>-linux-amd64.tar.gz`, `opentracker-<tag>-linux-arm64.tar.gz`, and `SHA256SUMS`. It does not publish the draft or update the AUR, and it will not overwrite an existing release. Review the draft, check both archives against `SHA256SUMS`, and replace the generated notes with the reviewed release notes.

## Verify the AUR package separately

1. Update `PKGBUILD` in the existing, independent AUR checkout. Set `pkgver` and `_version` to the CLI version and `pkgrel` to `1`. Download the exact GitHub **source** archive named by `source` (`https://github.com/wsmajt/opentracker/archive/v<version>.tar.gz`), not a local tarball or either of the draft's binary archives. Run `sha256sum` on that download and put its SHA-256 in `sha256sums`. Never publish `SKIP` to the AUR. The workflow's `SHA256SUMS` covers the binary archives, not this source archive.
2. From the AUR checkout on Arch Linux, regenerate the metadata and build as a regular user:

   ```bash
   makepkg --printsrcinfo > .SRCINFO
   makepkg --syncdeps
   ```

3. Check that `PKGBUILD` and `.SRCINFO` agree on the version, release number, source URL, and SHA-256. Install the freshly built package locally, verify the installed package version, and confirm the installed `opentracker version` matches the tag without the `v`.

## Publish and confirm both channels

1. Once the draft and AUR build are verified, publish the GitHub release and submit the verified `PKGBUILD` and `.SRCINFO` to the AUR in the same session.
2. Reopen the public GitHub release and verify the exact tag and commit, release notes, both Linux archive names, and `SHA256SUMS`. Download the published assets and verify both archive hashes against the published checksums. Check that the public AUR package lists the exact `pkgver-pkgrel` and that its published packaging files point to the same tag's source archive with the verified source SHA-256.
3. If either channel fails, report which version is live on each channel and what failed. If neither is live, hold publication until both are ready. If only one is live, complete the missing publication from the same tag once safe. If tagged source needs a correction, prepare a new version and tag instead of changing the existing tag. Do not report the release complete until both channels are verified.
