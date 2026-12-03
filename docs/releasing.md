# AUR release checklist

Use this checklist to update the `opentracker-cli` package after preparing a CLI release. The [PKGBUILD](../PKGBUILD) builds from the GitHub tag archive and passes `_version` to `make build` as the CLI version.

1. Push the `v<version>` tag for the intended CLI release commit. For `1.6.1`, the tag is `v1.6.1`.
2. Wait for the tag archive to be downloadable from GitHub (`https://github.com/wsmajt/opentracker/archive/v1.6.1.tar.gz` for `1.6.1`). Use the exact source URL in `PKGBUILD`, not a local tarball. Do not move the tag after packaging it.
3. In the packaging checkout, set `pkgver` and `_version` to the new CLI version and reset `pkgrel` to `1` for the new version. Download the archive, run `sha256sum` on it, and put the resulting SHA-256 in `sha256sums` instead of `SKIP`.
4. On Arch Linux, regenerate the metadata and verify that the package builds. From the directory containing the updated `PKGBUILD`, run as a regular user:

   ```bash
   makepkg --printsrcinfo > .SRCINFO
   makepkg --syncdeps
   ```

5. Check that `.SRCINFO` lists the expected version, source URL, and SHA-256. Install the freshly built package locally and confirm `opentracker version` matches the tag without the `v`. Only then submit the updated `PKGBUILD` and `.SRCINFO` to the AUR.
