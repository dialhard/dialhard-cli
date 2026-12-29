# Omarchy marketplace submission

This repo ships two things from the same tree: the `dialhard` Go CLI (installed via `go install`, GitHub Releases from `.goreleaser.yml`, or `packaging/aur/PKGBUILD`) and the Omarchy plugin files (`manifest.json`, `BarWidget.qml`, `Panel.qml`, `Model.js`, `preview.png`, `README.md`, `LICENSE`) at the root so `omacom/omarchy-plugin-marketplace` can list the repository directly.

## Checks before submitting

Run the local checks first:

```bash
make check
make test
```

On an Omarchy machine, run the native plugin validator too:

```bash
omarchy plugin validate .
```

## Releases

The repository is public at `github.com/dialhard/dialhard-cli`. The current release is `v1.0.1` (as of 2026-12-29).

To publish a new release:

1. Set the new version in `manifest.json`, `Makefile` (`VERSION`), and `internal/version/version.go`, and commit.
2. Create an annotated `vX.Y.Z` tag on that commit, and publish the commit and the tag to GitHub. The tag runs `.github/workflows/release.yml`, which creates the GitHub Release with the Linux and macOS tarballs and `checksums.txt`.
3. The workflow does not update the AUR package. After the tag is on GitHub, set `pkgver` and `sha256sums` (the checksum of the tag's source tarball) in `packaging/aur/PKGBUILD`, and commit.

## Submit to `omacom/omarchy-plugin-marketplace`

This issue body matches `omacom/omarchy-plugin-marketplace`'s `SUBMISSION.md` template:

```bash
cat > /tmp/omarchy-dialhard-submission.md <<'EOF'
### Repository URL
https://github.com/dialhard/dialhard-cli

### Category
Productivity

### Tags
Bar, Quickshell, AI

### Suggest a missing tag
telephony

### Maintainer notes
This repository has the Omarchy top-bar Dialer Composer plugin (`io.github.dialhard.dialer`) at the root and its companion Go CLI (`dialhard`, stdlib only) under `cmd/` and `internal/`.

- The plugin runs `dialhard` via `Quickshell.Io.Process` with explicit argv arrays and `--` before user input. No shell interpolation, remote install scripts, elevated privilege requests, or secondary Quickshell instances.
- All CLI strings pass through `Model.clean()` and render with `textFormat: Text.PlainText`.
- Uses Qt 6.12-safe `import qs.Commons as Commons`, `Commons.Color.*`, `Style.*`, and `PluginBarApi` panel injection.
- Browser Dialer mode works without authentication once `dialhard` is on `$PATH`. Signing in via OAuth 2.1 or a PAT enables Callback calls and contact search.

### Submission checklist
- [x] The repository is public and contains installation and removal instructions.
- [x] I have documented the plugin license and any external dependencies.
- [x] I confirm that I own or have permission to submit this plugin and its preview assets.
- [x] The plugin does not overwrite user configuration without explicit consent.
- [x] I understand that approval is for listing and is not a security review.
EOF

gh issue create \
  --repo omacom/omarchy-plugin-marketplace \
  --title "[Plugin]: Dialhard Dialer" \
  --body-file /tmp/omarchy-dialhard-submission.md
```

## AUR package (optional)

There is an Arch Linux `PKGBUILD` at `packaging/aur/PKGBUILD` if you want to publish `dialhard-cli` to the AUR or build it locally with `makepkg -si`.
