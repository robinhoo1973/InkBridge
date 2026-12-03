#!/usr/bin/env python3
"""Regenerate InkBridge icons (requires Pillow).

The mark is a deep-navy rounded tile with a white open book and a green sync
arc. It is drawn at 1024px, then downsampled for the installers and for the
256px PNG embedded by the running Go binary.
"""

from pathlib import Path

from PIL import Image, ImageDraw

S = 1024
ROOT = Path(__file__).resolve().parent.parent
GO_ASSET = ROOT / "go/internal/gui/assets/inkbridge.png"

# Diagonal navy gradient on a rounded tile.
base = Image.new("RGBA", (S, S), (0, 0, 0, 0))
px = base.load()
start = (9, 24, 46)
end = (29, 78, 216)
for y in range(S):
    for x in range(S):
        t = (x + y) / (2 * (S - 1))
        px[x, y] = (
            int(start[0] + (end[0] - start[0]) * t),
            int(start[1] + (end[1] - start[1]) * t),
            int(start[2] + (end[2] - start[2]) * t),
            255,
        )
mask = Image.new("L", (S, S), 0)
ImageDraw.Draw(mask).rounded_rectangle([32, 32, S - 32, S - 32], radius=216, fill=255)
img = Image.new("RGBA", (S, S), (0, 0, 0, 0))
img.paste(base, (0, 0), mask)
draw = ImageDraw.Draw(img)


def poly(points, fill):
    draw.polygon([(x * S // 256, y * S // 256) for x, y in points], fill=fill)


# Open book: left page, right page, dark spine, and a mint sync arc beneath.
poly([(46, 74), (118, 98), (118, 196), (46, 176)], (255, 255, 255, 255))
poly([(210, 74), (138, 98), (138, 196), (210, 176)], (224, 238, 255, 255))
draw.rectangle(
    [121 * S // 256, 38 * S // 256, 135 * S // 256, 180 * S // 256],
    fill=(13, 34, 64, 255),
)
draw.arc(
    [212 * S // 256, 142 * S // 256, 560 * S // 256, 250 * S // 256],
    start=200,
    end=340,
    fill=(34, 197, 94, 255),
    width=10 * S // 256,
)
# Small green node marks the "synced" end of the arc.
r = 11 * S // 256
cx, cy = 222 * S // 256, 226 * S // 256
draw.ellipse([cx - r, cy - r, cx + r, cy + r], fill=(34, 197, 94, 255))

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
print("wrote assets/inkbridge.{png,icns,ico} and go/internal/gui/assets/inkbridge.png")
