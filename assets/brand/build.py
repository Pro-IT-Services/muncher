"""Builds every Muncher logo and icon file from one definition of the mark.

    python assets/brand/build.py [--inter DIR]

Writes the SVG sources to assets/brand/svg/, the rendered PNG, ICO and ICNS
files to assets/brand/png/, and copies the files the project uses to their
places: web/public/, web/src/assets/, packaging/windows/ and
packaging/linux/icons/. After a change, also regenerate the Windows resource
of muncher.exe (go generate ./cmd/muncher).

Needs Python 3.10+ with fontTools, Pillow and resvg_py
(pip install fonttools pillow resvg_py), and the Inter font (SIL Open Font
License) as static OTF/TTF files Inter-Regular and Inter-SemiBold in DIR. The
wordmark and the social image text are turned into outlines, so the SVG
files need no font. Run from anywhere; paths are relative to the repository.
"""

from __future__ import annotations

import argparse
import io
import json
import shutil
import struct
from pathlib import Path

import resvg_py
from fontTools.pens.boundsPen import BoundsPen
from fontTools.pens.svgPathPen import SVGPathPen
from fontTools.pens.transformPen import TransformPen
from fontTools.ttLib import TTFont
from PIL import Image

ROOT = Path(__file__).resolve().parents[2]
BRAND = ROOT / "assets" / "brand"
SVG_DIR = BRAND / "svg"
PNG_DIR = BRAND / "png"

# The palette, the same as web/src/styles.css.
ACCENT = "#6e7bff"   # --accent: the mark
INK = "#0a0c26"     # --accent-ink: the mark on light backgrounds
TEXT = "#eef0f3"    # --text: the wordmark on dark backgrounds
MUTED = "#9aa1ab"   # --muted
BG = "#0e0f11"      # --bg
SURFACE = "#17191c" # --surface: the app icon's tile
BORDER = "#2e3238"  # --border

# The M on a 64-unit grid. Its outline (with the 3-unit round stroke) spans
# x 4.5-59.5 and y 8.5-55.5, centred on (32, 32).
M_PATH = "M6 54V10H18L32 30L46 10H58V54H47V28L32 48L17 28V54Z"
M_BOX = (4.5, 8.5, 55.0, 47.0)  # x, y, width, height
# The bite out of the right shoulder: three overlapping circles leave a
# scalloped edge. Below 48 px a single larger circle reads better.
BITE_FULL = [(59.5, 7.5, 9.0), (50.0, 6.5, 5.2), (62.0, 19.5, 4.8)]
BITE_SMALL = [(60.0, 7.0, 11.0)]


def m_glyph(uid: str, color: str, small: bool = False) -> str:
    """The bitten M, as SVG elements on the 64-unit grid."""
    bites = "".join(f'<circle cx="{x}" cy="{y}" r="{r}"/>' for x, y, r in (BITE_SMALL if small else BITE_FULL))
    return (
        f'<mask id="{uid}" maskUnits="userSpaceOnUse" x="-8" y="-8" width="80" height="80">'
        f'<rect x="-8" y="-8" width="80" height="80" fill="#fff"/><g fill="#000">{bites}</g></mask>'
        f'<path d="{M_PATH}" fill="{color}" stroke="{color}" stroke-width="3" stroke-linejoin="round" mask="url(#{uid})"/>'
    )


def svg(inner: str, view_box: str, width: float | None = None, height: float | None = None, title: str = "Muncher") -> str:
    size = ""
    if width is not None:
        size = f' width="{fmt(width)}" height="{fmt(height)}"'
    return (
        f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="{view_box}"{size} role="img" aria-label="{title}">'
        f"<title>{title}</title>{inner}</svg>\n"
    )


def fmt(v: float) -> str:
    return f"{v:.2f}".rstrip("0").rstrip(".")


def scaled(inner: str, scale: float) -> str:
    return f'<g transform="translate(32 32) scale({scale}) translate(-32 -32)">{inner}</g>'


def tile(inner: str, rounded: bool = True) -> str:
    """The app icon's dark tile, with a hairline border when it is rounded."""
    if not rounded:
        return f'<rect width="64" height="64" fill="{SURFACE}"/>{inner}'
    return (
        f'<rect width="64" height="64" rx="14" fill="{SURFACE}"/>'
        f'<rect x="0.75" y="0.75" width="62.5" height="62.5" rx="13.25" fill="none" stroke="{BORDER}" stroke-width="1.5"/>'
        f"{inner}"
    )


# ---------- text outlines (Inter) ----------

class Font:
    def __init__(self, path: Path):
        self.font = TTFont(path)
        self.glyphs = self.font.getGlyphSet()
        self.cmap = self.font.getBestCmap()
        self.hmtx = self.font["hmtx"]
        self.cap = self.font["OS/2"].sCapHeight

    def outline(self, text: str, x: float, baseline: float, scale: float, tracking: float = 0) -> tuple[str, float]:
        """SVG path data for text set at (x, baseline), and the x where it ends.
        scale is output units per font unit; tracking is in font units."""
        pen = SVGPathPen(self.glyphs, ntos=lambda v: f"{v:.2f}".rstrip("0").rstrip("."))
        cursor = 0.0
        for ch in text:
            name = self.cmap[ord(ch)]
            t = TransformPen(pen, (scale, 0, 0, -scale, x + cursor * scale, baseline))
            self.glyphs[name].draw(t)
            cursor += self.hmtx[name][0] + tracking
        return pen.getCommands(), x + (cursor - tracking) * scale


# The wordmark: the M stands in for the first letter of "Muncher". Inter
# SemiBold is drawn with an outline stroke to bring its weight close to the
# M's (stems about 11 units against the M's 14).
WORD_STROKE = 120  # font units, centred on the outline (half of it adds weight)
WORD_GAP = 5.5     # between the M and the u, in M units


def wordmark(font: Font, uid: str, m_color: str, text_color: str, small: bool = False) -> tuple[str, float, float]:
    """The wordmark with its top-left at (0, 0): the elements, width and height.
    The M's top is 2.5 units down; its baseline is at height - 2.5."""
    x0, y0, mw, mh = M_BOX
    s = mh / font.cap                    # M height = Inter's cap height
    stroke = WORD_STROKE * s
    u_lsb = font.hmtx[font.cmap[ord("u")]][1]
    start = mw + WORD_GAP + stroke / 2 - u_lsb * s
    d, end = font.outline("uncher", start, mh, s, tracking=-20)
    r = font.cmap[ord("r")]
    bounds = BoundsPen(font.glyphs)
    font.glyphs[r].draw(bounds)
    r_rsb = font.hmtx[r][0] - bounds.bounds[2]  # the r's right side bearing
    width = end - r_rsb * s + stroke / 2
    # Room above and below the cap height for the stroke and the round
    # letters' overshoot.
    pad = 2.5
    inner = (
        f'<g transform="translate(0 {pad})">'
        f'<g transform="translate({-x0} {-y0})">{m_glyph(uid, m_color, small)}</g>'
        f'<path d="{d}" fill="{text_color}" stroke="{text_color}" stroke-width="{fmt(stroke)}" stroke-linejoin="round"/>'
        f"</g>"
    )
    return inner, width, mh + 2 * pad


# ---------- rendering ----------

def render(svg_text: str, size: int | tuple[int, int]) -> Image.Image:
    w, h = (size, size) if isinstance(size, int) else size
    png = resvg_py.svg_to_bytes(svg_string=svg_text, width=w, height=h, skip_system_fonts=True)
    return Image.open(io.BytesIO(bytes(png))).convert("RGBA")


def save_png(img: Image.Image, path: Path) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    img.save(path, optimize=True)


def png_bytes(img: Image.Image) -> bytes:
    b = io.BytesIO()
    img.save(b, format="PNG", optimize=True)
    return b.getvalue()


def write_ico(images: list[Image.Image], path: Path) -> None:
    """An ICO with one PNG-compressed image per size (Windows Vista and later)."""
    blobs = [png_bytes(im) for im in images]
    head = struct.pack("<HHH", 0, 1, len(images))
    offset = 6 + 16 * len(images)
    entries = b""
    for im, blob in zip(images, blobs):
        w, h = im.size
        entries += struct.pack("<BBBBHHII", w % 256, h % 256, 0, 0, 1, 32, len(blob), offset)
        offset += len(blob)
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_bytes(head + entries + b"".join(blobs))


def write_icns(by_size: dict[int, Image.Image], path: Path) -> None:
    """A macOS .icns with PNG images (OS X 10.7 and later)."""
    types = [("icp4", 16), ("icp5", 32), ("icp6", 64), ("ic07", 128), ("ic08", 256), ("ic09", 512),
             ("ic10", 1024), ("ic11", 32), ("ic12", 64), ("ic13", 512), ("ic14", 1024)]
    body = b""
    for code, size in types:
        blob = png_bytes(by_size[size])
        body += code.encode() + struct.pack(">I", 8 + len(blob)) + blob
    path.write_bytes(b"icns" + struct.pack(">I", 8 + len(body)) + body)


def write(path: Path, text: str) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(text, encoding="utf-8", newline="\n")


def find_inter(arg: str | None) -> Path:
    candidates = [Path(arg)] if arg else []
    candidates += sorted(Path("C:/Program Files/JetBrains").glob("*/jbr/lib/fonts"), reverse=True)
    candidates += [Path.home() / ".fonts", Path("/usr/share/fonts/opentype/inter"), Path("/usr/share/fonts/truetype/inter")]
    for d in candidates:
        for ext in ("otf", "ttf"):
            if (d / f"Inter-SemiBold.{ext}").exists() and (d / f"Inter-Regular.{ext}").exists():
                return d / f"Inter-SemiBold.{ext}"
    raise SystemExit("Inter-Regular and Inter-SemiBold (OTF or TTF) not found; pass --inter DIR")


def main() -> None:
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--inter", help="folder with Inter-Regular and Inter-SemiBold (.otf or .ttf)")
    args = ap.parse_args()
    semibold_path = find_inter(args.inter)
    semibold = Font(semibold_path)
    regular = Font(semibold_path.with_name(semibold_path.name.replace("SemiBold", "Regular")))

    # ----- SVG sources -----
    sources: dict[str, str] = {}
    sources["mark.svg"] = svg(m_glyph("bite", ACCENT), "0 0 64 64")
    sources["mark-small.svg"] = svg(m_glyph("bite", ACCENT, small=True), "0 0 64 64")
    sources["mark-ink.svg"] = svg(m_glyph("bite", INK), "0 0 64 64")
    sources["app-icon.svg"] = svg(tile(scaled(m_glyph("bite", ACCENT), 0.72)), "0 0 64 64")
    sources["app-icon-small.svg"] = svg(tile(scaled(m_glyph("bite", ACCENT, small=True), 0.84)), "0 0 64 64")
    # Full-bleed squares: Android masks them to a circle or squircle (the
    # M stays inside the central safe circle), iOS rounds the corners.
    sources["app-icon-maskable.svg"] = svg(tile(scaled(m_glyph("bite", ACCENT), 0.6), rounded=False), "0 0 64 64")
    sources["app-icon-square.svg"] = svg(tile(scaled(m_glyph("bite", ACCENT), 0.68), rounded=False), "0 0 64 64")

    for name, m_color, t_color in [("wordmark.svg", ACCENT, TEXT), ("wordmark-light.svg", INK, INK), ("wordmark-small.svg", ACCENT, TEXT)]:
        inner, w, h = wordmark(semibold, "bite", m_color, t_color, small=name == "wordmark-small.svg")
        sources[name] = svg(inner, f"0 0 {fmt(w)} {fmt(h)}", w * 4, h * 4)
    word_inner, word_w, word_h = wordmark(semibold, "wbite", ACCENT, TEXT)

    def social(width: int, height: int) -> str:
        # Wordmark and tagline on the left, a large cropped M on the right.
        wh = height * 0.2
        ws = wh / word_h
        left = width * 0.085
        top = height * 0.5 - wh * 0.95
        tag1, _ = regular.outline("Your own server for movies, shows,", 0, 0, 1)
        tag2, _ = regular.outline("music, books and photos.", 0, 0, 1)
        ts = height * 0.052 / regular.cap
        gap = height * 0.105
        big = height * 1.15 / 47
        return svg(
            f'<defs><radialGradient id="glow" cx="0.82" cy="0.5" r="0.6">'
            f'<stop offset="0" stop-color="{ACCENT}" stop-opacity="0.16"/><stop offset="1" stop-color="{ACCENT}" stop-opacity="0"/>'
            f"</radialGradient></defs>"
            f'<rect width="{width}" height="{height}" fill="{BG}"/>'
            f'<rect width="{width}" height="{height}" fill="url(#glow)"/>'
            f'<g transform="translate({fmt(width * 0.76 - 4.5 * big)} {fmt(height * 0.5 - 32 * big)}) scale({fmt(big)})" opacity="0.10">{m_glyph("bigbite", ACCENT)}</g>'
            f'<g transform="translate({fmt(left)} {fmt(top)}) scale({fmt(ws)})">{word_inner}</g>'
            f'<g fill="{MUTED}">'
            f'<path transform="translate({fmt(left)} {fmt(top + wh + gap)}) scale({ts:.5f})" d="{tag1}"/>'
            f'<path transform="translate({fmt(left)} {fmt(top + wh + gap + height * 0.085)}) scale({ts:.5f})" d="{tag2}"/>'
            f"</g>",
            f"0 0 {width} {height}", width, height,
        )

    sources["social-preview.svg"] = social(1280, 640)
    sources["og-image.svg"] = social(1200, 630)

    for name, text in sources.items():
        write(SVG_DIR / name, text)

    # ----- rasters -----
    icon = sources["app-icon.svg"]
    icon_small = sources["app-icon-small.svg"]

    def app_icon(size: int) -> Image.Image:
        return render(icon_small if size <= 32 else icon, size)

    sizes = [16, 20, 22, 24, 32, 40, 48, 64, 128, 256, 512, 1024]
    icons = {n: app_icon(n) for n in sizes}
    for n in sizes:
        save_png(icons[n], PNG_DIR / f"app-icon-{n}.png")
    write_ico([icons[n] for n in (16, 20, 24, 32, 40, 48, 64, 256)], PNG_DIR / "muncher.ico")
    write_ico([icons[n] for n in (16, 32, 48)], PNG_DIR / "favicon.ico")
    write_icns(icons, PNG_DIR / "muncher.icns")
    save_png(render(sources["app-icon-maskable.svg"], 512), PNG_DIR / "app-icon-maskable-512.png")
    save_png(render(sources["app-icon-maskable.svg"], 192), PNG_DIR / "app-icon-maskable-192.png")
    save_png(render(sources["app-icon-square.svg"], 180).convert("RGB"), PNG_DIR / "apple-touch-icon.png")
    save_png(render(sources["social-preview.svg"], (1280, 640)).convert("RGB"), PNG_DIR / "social-preview.png")
    save_png(render(sources["og-image.svg"], (1200, 630)).convert("RGB"), PNG_DIR / "og-image.png")

    # ----- into the project -----
    public = ROOT / "web" / "public"
    shutil.copy(SVG_DIR / "app-icon-small.svg", public / "favicon.svg")
    shutil.copy(PNG_DIR / "favicon.ico", public / "favicon.ico")
    shutil.copy(PNG_DIR / "apple-touch-icon.png", public / "apple-touch-icon.png")
    save_png(app_icon(192), public / "icon-192.png")
    shutil.copy(PNG_DIR / "app-icon-512.png", public / "icon-512.png")
    shutil.copy(PNG_DIR / "app-icon-maskable-192.png", public / "icon-maskable-192.png")
    shutil.copy(PNG_DIR / "app-icon-maskable-512.png", public / "icon-maskable-512.png")
    shutil.copy(PNG_DIR / "og-image.png", public / "og-image.png")
    (ROOT / "web" / "src" / "assets").mkdir(exist_ok=True)
    shutil.copy(SVG_DIR / "wordmark.svg", ROOT / "web" / "src" / "assets" / "wordmark.svg")

    site = ROOT / "site" / "img"
    shutil.copy(SVG_DIR / "app-icon-small.svg", site / "favicon.svg")
    shutil.copy(PNG_DIR / "favicon.ico", site / "favicon.ico")
    shutil.copy(PNG_DIR / "apple-touch-icon.png", site / "apple-touch-icon.png")
    shutil.copy(PNG_DIR / "og-image.png", site / "og-image.png")
    shutil.copy(SVG_DIR / "mark.svg", site / "mark.svg")
    shutil.copy(SVG_DIR / "wordmark.svg", site / "wordmark.svg")

    shutil.copy(PNG_DIR / "muncher.ico", ROOT / "packaging" / "windows" / "muncher.ico")

    hicolor = ROOT / "packaging" / "linux" / "icons" / "hicolor"
    for n in (16, 22, 24, 32, 48, 64, 128, 256, 512):
        save_png(icons[n], hicolor / f"{n}x{n}" / "apps" / "muncher.png")
    write(hicolor / "scalable" / "apps" / "muncher.svg", icon)

    print(json.dumps({"svg": sorted(sources), "font": str(semibold_path)}, indent=1))


if __name__ == "__main__":
    main()
