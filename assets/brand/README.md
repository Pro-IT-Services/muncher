# Muncher brand

The mark is a heavy geometric **M with a bite out of its right shoulder**. In
the wordmark it is also the first letter of “Muncher”.

Everything here is made by `build.py` from one definition of the mark. Change
the mark there (not in the generated files), then run:

    python assets/brand/build.py
    go generate ./cmd/muncher

The first command writes `svg/` and `png/` and copies the files the project
uses into place (see below). The second updates the icon inside `muncher.exe`.
`build.py` needs Python with `fonttools`, `pillow` and `resvg_py`, and the
Inter font (Inter-Regular and Inter-SemiBold, SIL Open Font License); it
looks in the usual places or takes `--inter DIR`. Text is turned into
outlines, so the SVG files need no font.

## Colours

The same as the web app (`web/src/styles.css`).

| Use | Colour |
| --- | --- |
| Indigo, the mark | `#6e7bff` |
| Ink, the mark and text on light backgrounds | `#0a0c26` |
| Wordmark text on dark backgrounds | `#eef0f3` |
| Background | `#0e0f11` |
| App icon tile | `#17191c`, hairline border `#2e3238` |

## Usage

- On dark backgrounds use the indigo M with light text (`wordmark.svg`). On
  light backgrounds use the one-colour ink version (`wordmark-light.svg`);
  indigo on white is too faint.
- Where a square icon is needed, use the app icon: the indigo M on the dark
  rounded tile. Do not put the M on an indigo tile or recolour it.
- Below 48 px the bite is a single larger notch (`*-small.svg`), because the
  three small scallops blur together. `build.py` picks the right one per size.
- Keep clear space around the wordmark of at least a quarter of the M's
  height.
- The name is always written “Muncher”.

## Files

`svg/` (sources, 64-unit grid for the marks):

| File | What |
| --- | --- |
| `mark.svg`, `mark-small.svg`, `mark-ink.svg` | The M alone: indigo, indigo for small sizes, ink |
| `wordmark.svg`, `wordmark-small.svg`, `wordmark-light.svg` | The wordmark for dark backgrounds, for small sizes, for light backgrounds |
| `app-icon.svg`, `app-icon-small.svg` | The app icon (M on the dark rounded tile), and its version for 16–32 px |
| `app-icon-maskable.svg` | Full-bleed square for Android's masked icons (M inside the safe circle) |
| `app-icon-square.svg` | Full-bleed square for the Apple touch icon (iOS rounds the corners) |
| `og-image.svg`, `social-preview.svg` | Link preview (1200×630) and GitHub social preview (1280×640) |

`png/`: the app icon at 16–1024 px, `muncher.ico` (16–256), `favicon.ico`
(16, 32, 48), `muncher.icns` (macOS, for a future app bundle), the maskable
and Apple touch icons, and the two social images.

Where they are used:

| Place | Files |
| --- | --- |
| Web app | `web/src/assets/wordmark.svg` (the `Logo` component); `web/public/`: `favicon.svg`, `favicon.ico`, `apple-touch-icon.png`, `icon-192.png`, `icon-512.png`, `icon-maskable-*.png`, `og-image.png`, listed in `web/index.html` and `web/public/manifest.json` |
| Windows | `packaging/windows/muncher.ico`: the MSI's Add/Remove Programs entry and Start menu shortcut, and, through `cmd/muncher/rsrc_windows_amd64.syso` (made by `scripts/winres`), the icon of `muncher.exe` |
| Linux | `packaging/linux/icons/hicolor/`: installed to `/usr/share/icons/hicolor` with the `muncher.desktop` menu entry (`packaging/linux/nfpm.yaml`) |
| Apple TV, iPhone, iPad | `apps/apple/App/Assets.xcassets`: the iPhone icon, Apple TV's layered icon and its Top Shelf pictures, made from the mark and `svg/wordmark.svg` by `apps/apple/tools/make_icons.py` (run it after `build.py`) |
| README | `svg/wordmark.svg` and `svg/wordmark-light.svg` (dark and light GitHub themes) |
| GitHub | `png/social-preview.png`: upload it under the repository's Settings → General → Social preview |
