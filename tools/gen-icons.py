#!/usr/bin/env python3
"""Regenerate assets/inkbridge.png and .icns (requires Pillow)."""

from pathlib import Path

from PIL import Image, ImageDraw

S = 1024
ROOT = Path(__file__).resolve().parent.parent
img = Image.new("RGBA", (S, S), (0, 0, 0, 0))
draw = ImageDraw.Draw(img)
pad, radius = 32, 216
draw.rounded_rectangle([pad, pad, S - pad, S - pad], radius=radius, fill=(37, 99, 235, 255))


def poly(points):
    draw.polygon([(x * S // 256, y * S // 256) for x, y in points], fill=(255, 255, 255, 255))


poly([(48, 78), (116, 100), (116, 198), (48, 178)])
poly([(208, 78), (140, 100), (140, 198), (208, 178)])
draw.rectangle([120 * S // 256, 40 * S // 256, 136 * S // 256, 170 * S // 256], fill=(37, 99, 235, 255))
draw.ellipse([104 * S // 256, 30 * S // 256, 152 * S // 256, 62 * S // 256], fill=(255, 255, 255, 255))
img = img.resize((512, 512), Image.LANCZOS)
(ROOT / "assets").mkdir(exist_ok=True)
img.save(ROOT / "assets/inkbridge.png")
img.save(ROOT / "assets/inkbridge.icns", format="ICNS", sizes=[(16, 16), (32, 32), (64, 64), (128, 128), (256, 256), (512, 512)])
img.save(ROOT / "assets/inkbridge.ico", format="ICO", sizes=[(16, 16), (24, 24), (32, 32), (48, 48), (64, 64), (128, 128), (256, 256)])
print("wrote assets/inkbridge.png and assets/inkbridge.icns")
