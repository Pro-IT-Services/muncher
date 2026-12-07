"""Builds the Google Play store graphics from the brand definitions.

    python assets/store/build.py [--inter DIR]

Writes to assets/store/play/:

    icon-512.png             app icon for the listing (512 x 512, 32-bit PNG)
    feature-graphic.png      feature graphic (1024 x 500, 24-bit PNG, no alpha)
    tv-banner.png            Android TV banner for the listing (1280 x 720, no alpha)
    tv-banner-320x180.png    the same at launcher size, for checking the app's own banner

Uses the helpers, palette and Inter outlines of assets/brand/build.py, so it
needs the same Python packages and the Inter font. Screenshots are not made
here: they must show the real app (see docs/google-play.md).
"""

from __future__ import annotations

import argparse
import importlib.util
from pathlib import Path

HERE = Path(__file__).resolve().parent
_spec = importlib.util.spec_from_file_location("brand", HERE.parent / "brand" / "build.py")
brand = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(brand)

OUT = HERE / "play"
ACCENT, TEXT, MUTED, BG, SURFACE = brand.ACCENT, brand.TEXT, brand.MUTED, brand.BG, brand.SURFACE
fmt = brand.fmt


def main() -> None:
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--inter", help="folder with Inter-Regular and Inter-SemiBold (.otf or .ttf)")
    args = ap.parse_args()
    semibold_path = brand.find_inter(args.inter)
    semibold = brand.Font(semibold_path)
    regular = brand.Font(semibold_path.with_name(semibold_path.name.replace("SemiBold", "Regular")))
    word_inner, word_w, word_h = brand.wordmark(semibold, "wbite", ACCENT, TEXT)

    def text_line(font: brand.Font, text: str, x: float, baseline: float, cap: float, color: str, anchor: str = "start") -> str:
        s = cap / font.cap
        d, end = font.outline(text, 0, 0, 1)
        width = end * s
        if anchor == "middle":
            x -= width / 2
        return f'<path transform="translate({fmt(x)} {fmt(baseline)}) scale({s:.5f})" d="{d}" fill="{color}"/>'

    def glow(cx: float, cy: float, r: float, opacity: float) -> str:
        return (
            f'<radialGradient id="glow" cx="{cx}" cy="{cy}" r="{r}">'
            f'<stop offset="0" stop-color="{ACCENT}" stop-opacity="{opacity}"/>'
            f'<stop offset="1" stop-color="{ACCENT}" stop-opacity="0"/></radialGradient>'
        )

    # ----- icon: a full-bleed square; Play rounds the corners itself -----
    icon = brand.svg(brand.tile(brand.scaled(brand.m_glyph("bite", ACCENT), 0.68), rounded=False), "0 0 64 64")

    # ----- feature graphic, 1024 x 500 -----
    # Wordmark and two lines on the left, a large faint M on the right. Play may
    # crop the edges on some screens, so everything that matters stays inside
    # the middle 80 % of the width and height.
    W, H = 1024, 500
    wh = 96
    ws = wh / word_h
    left = 110
    top = 150
    big = H * 0.92 / 47
    feature = brand.svg(
        f"<defs>{glow(0.78, 0.5, 0.62, 0.20)}</defs>"
        f'<rect width="{W}" height="{H}" fill="{BG}"/><rect width="{W}" height="{H}" fill="url(#glow)"/>'
        f'<g transform="translate({fmt(760 - 4.5 * big)} {fmt(H * 0.5 - 32 * big)}) scale({fmt(big)})" opacity="0.12">{brand.m_glyph("bigbite", ACCENT)}</g>'
        f'<g transform="translate({left} {top}) scale({fmt(ws)})">{word_inner}</g>'
        + text_line(regular, "Your movies, shows and music,", left, top + wh + 70, 25, TEXT)
        + text_line(regular, "from your own server, on phone and TV.", left, top + wh + 112, 25, TEXT),
        f"0 0 {W} {H}", W, H,
    )

    # ----- Android TV banner, 1280 x 720 (16:9, like the 320 x 180 launcher banner) -----
    BW, BH = 1280, 720
    # The app's name must be legible on the banner, even at the launcher's 320 x 180.
    bwh = 190
    bws = bwh / word_h
    bww = word_w * bws
    banner = brand.svg(
        f"<defs>{glow(0.5, 0.5, 0.6, 0.16)}</defs>"
        f'<rect width="{BW}" height="{BH}" fill="{BG}"/><rect width="{BW}" height="{BH}" fill="url(#glow)"/>'
        f'<g transform="translate({fmt((BW - bww) / 2)} {fmt((BH - bwh) / 2 - 30)}) scale({fmt(bws)})">{word_inner}</g>'
        + text_line(regular, "Your own media server", BW / 2, (BH + bwh) / 2 + 50, 34, MUTED, anchor="middle"),
        f"0 0 {BW} {BH}", BW, BH,
    )

    OUT.mkdir(parents=True, exist_ok=True)
    brand.save_png(brand.render(icon, 512), OUT / "icon-512.png")
    brand.save_png(brand.render(feature, (W, H)).convert("RGB"), OUT / "feature-graphic.png")
    brand.save_png(brand.render(banner, (BW, BH)).convert("RGB"), OUT / "tv-banner.png")
    brand.save_png(brand.render(banner, (320, 180)).convert("RGB"), OUT / "tv-banner-320x180.png")
    for name, text in [("icon.svg", icon), ("feature-graphic.svg", feature), ("tv-banner.svg", banner)]:
        brand.write(OUT / "src" / name, text)
    print("wrote", ", ".join(sorted(p.name for p in OUT.glob("*.png"))))


if __name__ == "__main__":
    main()
