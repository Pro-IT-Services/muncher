"""Makes the Apple app's icons from Muncher's brand (assets/brand).

    python apps/apple/tools/make_icons.py

Writes App/Assets.xcassets:
- AppIcon: the iPhone and iPad icon, the indigo M on the dark tile (iOS rounds the corners).
- "App Icon & Top Shelf Image": Apple TV's layered icon (a dark back layer and the M in front,
  which the TV moves apart when the icon is focused) and the Top Shelf pictures (the wordmark).

The mark and the colours come from assets/brand/build.py, so a change there carries over;
the wordmark is read from assets/brand/svg/wordmark.svg. Needs the same Python packages as
build.py (Pillow, resvg_py, fontTools).
"""

from __future__ import annotations

import json
import re
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[3]
sys.path.insert(0, str(ROOT / "assets" / "brand"))
import build  # noqa: E402  (the brand's own definitions)

ACCENT, BG, SURFACE = build.ACCENT, build.BG, build.SURFACE
OUT = ROOT / "apps" / "apple" / "App" / "Assets.xcassets"
INFO = {"author": "xcode", "version": 1}


def write_json(path: Path, data: dict) -> None:
    path.mkdir(parents=True, exist_ok=True)
    (path / "Contents.json").write_text(json.dumps(data, indent=2) + "\n", encoding="utf-8", newline="\n")


def glow(w: float, h: float, opacity: float) -> str:
    return (
        f'<defs><radialGradient id="glow" cx="0.5" cy="0.5" r="0.6">'
        f'<stop offset="0" stop-color="{ACCENT}" stop-opacity="{opacity}"/>'
        f'<stop offset="1" stop-color="{ACCENT}" stop-opacity="0"/></radialGradient></defs>'
        f'<rect width="{w}" height="{h}" fill="url(#glow)"/>'
    )


def back_layer(w: int, h: int) -> str:
    """The tile colour with a faint accent glow behind where the M sits."""
    return build.svg(f'<rect width="{w}" height="{h}" fill="{SURFACE}"/>' + glow(w, h, 0.13), f"0 0 {w} {h}")


def front_layer(w: int, h: int) -> str:
    """The M alone, centred, about half the icon's height (the TV crops the edges when it
    enlarges a focused icon)."""
    s = h * 0.5 / build.M_BOX[3]
    cx, cy = build.M_BOX[0] + build.M_BOX[2] / 2, build.M_BOX[1] + build.M_BOX[3] / 2
    return build.svg(
        f'<g transform="translate({w / 2 - cx * s:.3f} {h / 2 - cy * s:.3f}) scale({s:.5f})">{build.m_glyph("bite", ACCENT)}</g>',
        f"0 0 {w} {h}",
    )


def wordmark() -> tuple[str, float, float]:
    text = (ROOT / "assets" / "brand" / "svg" / "wordmark.svg").read_text(encoding="utf-8")
    _, _, w, h = (float(v) for v in re.search(r'viewBox="([^"]+)"', text).group(1).split())
    inner = re.sub(r"^.*?<title>.*?</title>", "", text, flags=re.S).rsplit("</svg>", 1)[0]
    return inner, w, h


def top_shelf(w: int, h: int) -> str:
    """The wordmark on Muncher's ground, shown above the app row when Muncher is in the top row."""
    inner, ww, wh = wordmark()
    scale = h * 0.2 / wh
    x, y = (w - ww * scale) / 2, (h - wh * scale) / 2
    return build.svg(
        f'<rect width="{w}" height="{h}" fill="{BG}"/>' + glow(w, h, 0.10)
        + f'<g transform="translate({x:.2f} {y:.2f}) scale({scale:.5f})">{inner}</g>',
        f"0 0 {w} {h}",
    )


def save(svg_text: str, size: tuple[int, int], path: Path, opaque: bool) -> str:
    img = build.render(svg_text, size)
    if opaque:
        img = img.convert("RGB")
    build.save_png(img, path)
    return path.name


def image_set(path: Path, svg_text: str, size: tuple[int, int], scales: list[int], opaque: bool) -> None:
    images = []
    for scale in scales:
        name = f"{path.stem.replace(' ', '-').lower()}{'' if scale == 1 else f'@{scale}x'}.png"
        save(svg_text, (size[0] * scale, size[1] * scale), path / name, opaque)
        images.append({"filename": name, "idiom": "tv", "scale": f"{scale}x"})
    write_json(path, {"images": images, "info": INFO})


def image_stack(path: Path, size: tuple[int, int], scales: list[int]) -> None:
    w, h = size
    layers = [("Front", front_layer(w, h), False), ("Back", back_layer(w, h), True)]
    for name, svg_text, opaque in layers:
        layer = path / f"{name}.imagestacklayer"
        write_json(layer, {"info": INFO})
        image_set(layer / "Content.imageset", svg_text, size, scales, opaque)
    write_json(path, {"info": INFO, "layers": [{"filename": f"{n}.imagestacklayer"} for n, _, _ in layers]})


def main() -> None:
    write_json(OUT, {"info": INFO})

    ios = OUT / "AppIcon.appiconset"
    name = save(build.svg(build.tile(build.scaled(build.m_glyph("bite", ACCENT), 0.68), rounded=False), "0 0 64 64"),
                (1024, 1024), ios / "app-icon-1024.png", opaque=True)
    write_json(ios, {"images": [{"filename": name, "idiom": "universal", "platform": "ios", "size": "1024x1024"}], "info": INFO})

    tv = OUT / "App Icon & Top Shelf Image.brandassets"
    image_stack(tv / "App Icon.imagestack", (400, 240), [1, 2])
    image_stack(tv / "App Icon - App Store.imagestack", (1280, 768), [1])
    image_set(tv / "Top Shelf Image.imageset", top_shelf(1920, 720), (1920, 720), [1, 2], opaque=True)
    image_set(tv / "Top Shelf Image Wide.imageset", top_shelf(2320, 720), (2320, 720), [1, 2], opaque=True)
    write_json(tv, {
        "assets": [
            {"filename": "App Icon - App Store.imagestack", "idiom": "tv", "role": "primary-app-icon", "size": "1280x768"},
            {"filename": "App Icon.imagestack", "idiom": "tv", "role": "primary-app-icon", "size": "400x240"},
            {"filename": "Top Shelf Image Wide.imageset", "idiom": "tv", "role": "top-shelf-image-wide", "size": "2320x720"},
            {"filename": "Top Shelf Image.imageset", "idiom": "tv", "role": "top-shelf-image", "size": "1920x720"},
        ],
        "info": INFO,
    })
    print(f"wrote {OUT.relative_to(ROOT)}")


if __name__ == "__main__":
    main()
