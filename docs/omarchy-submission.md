# Omarchy Marketplace Submission Kit

This repository is structured to satisfy both:
1. **CLI distribution** (standalone zero-dependency Go binary: `go install`, GitHub Releases via `.goreleaser.yml`, and Arch Linux / Omarchy `packaging/aur/PKGBUILD`).
2. **Omarchy Plugin Marketplace listing** (`omacom/omarchy-plugin-marketplace`, published at `https://plugins.omarchy.org`) with `manifest.json`, `BarWidget.qml`, `Panel.qml`, `Model.js`, `preview.png`, `README.md`, and `LICENSE` at the repository root.

---

## Pre-Submission Verification

Run local checks before pushing and submitting:

```bash
make check
make test
```

On an Omarchy machine, also run Omarchy's native validator:

```bash
omarchy plugin validate .
```

---

## Publish the Public Repository & Release Tag

1. Create the public GitHub repository `dialhard/dialhard-cli` (under `https://github.com/dialhard`) and push:

```bash
gh repo create dialhard/dialhard-cli --public --source=. --remote=origin --push
```

2. Tag `v1.0.0` so GitHub Actions builds and publishes static Linux/macOS binaries + checksums:

```bash
git tag -a v1.0.0 -m "Release v1.0.0"
git push origin v1.0.0
```

---

## Submit to `omacom/omarchy-plugin-marketplace`

The exact issue body below conforms to `omacom/omarchy-plugin-marketplace`'s `SUBMISSION.md` template:

```bash
cat > /tmp/omarchy-dialhard-submission.md <<'EOF'
### Repository URL
https://github.com/dialhard/dialhard-cli

### Category
Productivity

### Tags
bar, quickshell, ai

### Suggest a missing tag
telephony

### Maintainer notes
Includes both the Omarchy top-bar Dialer Composer plugin (`io.github.dialhard.dialer`) at the repository root and the companion zero-dependency Go CLI (`dialhard`) in `cmd/` and `internal/`.

- The plugin invokes `dialhard` via `Quickshell.Io.Process` using explicit argv arrays only (no shell interpolation, no `curl | sh`, no `sudo`/`pkexec`, no package-manager calls, no secondary Quickshell instance).
- All external CLI strings are sanitized through `Model.clean()` and rendered with `textFormat: Text.PlainText`.
- Uses Qt 6.12-safe qualified `import qs.Commons as Commons`, `Commons.Color.*`, `Style.*`, and `PluginBarApi`-compatible panel injection.
- Works out of the box in Browser Dialer mode without authentication once `dialhard` is on `$PATH`, and supports optional OAuth 2.1 / PAT sign-in for Callback calls and contact search.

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

---

## Arch Linux / Omarchy AUR Submission (Optional CLI Distribution)

An Arch Linux `PKGBUILD` is provided at `packaging/aur/PKGBUILD` so Omarchy users can install the `dialhard` CLI via `makepkg -si` or an AUR helper once published to AUR as `dialhard-cli`.
