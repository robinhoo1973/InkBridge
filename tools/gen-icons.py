#!/usr/bin/env python3
"""Regenerate InkBridge icons (requires Pillow).

The mark is a deep-navy rounded tile with a softly curved open book and a
mint sync arc. It is drawn at 1024px, then downsampled for the installers and
for the 256px PNG embedded by the running Go binary.
"""

from pathlib import Path

from PIL import Image, ImageDraw, ImageFilter

S = 1024
ROOT = Path(__file__).resolve().parent.parent
GO_ASSET = ROOT / "go/internal/gui/assets/inkbridge.png"
TRAY_ASSET = ROOT / "go/internal/gui/assets/inkbridge-tray.png"
WINDOW_ASSET = ROOT / "go/internal/gui/assets/inkbridge-window.png"


def bezier(p0, p1, p2, n=28):
    return [
        (
            (1 - t) ** 2 * p0[0] + 2 * (1 - t) * t * p1[0] + t * t * p2[0],
            (1 - t) ** 2 * p0[1] + 2 * (1 - t) * t * p1[1] + t * t * p2[1],
        )
        for t in (i / (n - 1) for i in range(n))
    ]


def tile():
    img = Image.new("RGBA", (S, S), (0, 0, 0, 0))
    px = img.load()
    start = (7, 21, 42)
    end = (20, 58, 138)
    for y in range(S):
        for x in range(S):
            t = (x * 0.3 + y * 0.7) / (S - 1)
            dx = (x - 512) / 512
            dy = (y - 470) / 512
            glow = max(0.0, 1.0 - (dx * dx + dy * dy) * 1.6) * 0.10
            px[x, y] = (
                min(255, int(start[0] + (end[0] - start[0]) * t + 40 * glow)),
                min(255, int(start[1] + (end[1] - start[1]) * t + 60 * glow)),
                min(255, int(start[2] + (end[2] - start[2]) * t + 90 * glow)),
                255,
            )
    mask = Image.new("L", (S, S), 0)
    ImageDraw.Draw(mask).rounded_rectangle(
        [28, 28, S - 28, S - 28], radius=224, fill=255
    )
    out = Image.new("RGBA", (S, S), (0, 0, 0, 0))
    out.paste(img, (0, 0), mask)
    return out


def page_poly(side):
    if side < 0:
        outer_x, inner_x = 270, 500
    else:
        outer_x, inner_x = 754, 524
    top = bezier((outer_x, 330), ((outer_x + inner_x) / 2, 306), (inner_x, 392))
    bottom = bezier((inner_x, 700), ((outer_x + inner_x) / 2, 724), (outer_x, 672))
    return top + [(inner_x, 700)] + bottom + [(outer_x, 672)]


def book_shadow():
    shadow = Image.new("RGBA", (S, S), (0, 0, 0, 0))
    draw = ImageDraw.Draw(shadow)
    for side in (-1, 1):
        draw.polygon(
            [(x, y + 20) for x, y in page_poly(side)], fill=(0, 0, 0, 150)
        )
    return shadow.filter(ImageFilter.GaussianBlur(22))


def draw_book(img):
    draw = ImageDraw.Draw(img)
    draw.polygon(page_poly(-1), fill=(255, 255, 255, 255))
    draw.polygon(page_poly(1), fill=(213, 231, 255, 255))
    draw.rectangle([498, 386, 526, 704], fill=(7, 19, 36, 255))
    # Page-stack hints on the outer edges.
    draw.line([(262, 360), (262, 650)], fill=(190, 210, 238, 150), width=3)
    draw.line([(762, 360), (762, 650)], fill=(160, 190, 230, 120), width=3)
    # Soft top highlight.
    draw.line(bezier((270, 334), (390, 300), (500, 394)), fill=(255, 255, 255, 190), width=3)
    draw.line(bezier((754, 334), (634, 300), (524, 394)), fill=(255, 255, 255, 150), width=3)


def draw_sync_arc(img):
    draw = ImageDraw.Draw(img)
    box = [600, 470, 910, 780]
    draw.arc(box, start=290, end=118, fill=(52, 211, 153, 255), width=20)
    draw.polygon(
        [(836, 744), (872, 716), (886, 762)], fill=(52, 211, 153, 255)
    )


img = tile()
img.alpha_composite(book_shadow())
draw_book(img)
draw_sync_arc(img)
img = img.resize((512, 512), Image.LANCZOS)

(ROOT / "assets").mkdir(exist_ok=True)
img.save(ROOT / "assets/inkbridge.png")
img.save(
    ROOT / "assets/inkbridge.icns",
    format="ICNS",
    sizes=[(16, 16), (32, 32), (64, 64), (128, 128), (256, 256), (512, 512)],
)
img.save(
    ROOT / "assets/inkbridge.ico",
    format="ICO",
    sizes=[(16, 16), (24, 24), (32, 32), (48, 48), (64, 64), (128, 128), (256, 256)],
)
GO_ASSET.parent.mkdir(parents=True, exist_ok=True)
img.resize((256, 256), Image.LANCZOS).save(GO_ASSET)
img.resize((128, 128), Image.LANCZOS).save(WINDOW_ASSET)


def tray_mark():
    """Monochrome, transparent mark for the macOS menu-bar template icon."""
    tray = Image.new("RGBA", (S, S), (0, 0, 0, 0))
    draw = ImageDraw.Draw(tray)
    draw.polygon(page_poly(-1), fill=(0, 0, 0, 255))
    draw.polygon(page_poly(1), fill=(0, 0, 0, 255))
    draw.arc([600, 470, 910, 780], start=290, end=118, fill=(0, 0, 0, 255), width=30)
    draw.polygon([(836, 744), (872, 716), (886, 762)], fill=(0, 0, 0, 255))
    return tray.resize((64, 64), Image.LANCZOS)


tray_mark().save(TRAY_ASSET)
print("wrote assets/inkbridge.{png,icns,ico}, gui assets, window icon and tray mark")
