#!/usr/bin/env python3
"""Draws the Sanctuary icon: a lit doorway on black with a play triangle inside. Needs Pillow."""
import os
from PIL import Image, ImageDraw, ImageFilter

ROOT = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..")
S = 2048


def fade(top, bottom):
    strip = Image.new("RGB", (1, S))
    for y in range(S):
        strip.putpixel((0, y), tuple(int(a + (b - a) * y / S) for a, b in zip(top, bottom)))
    return strip.resize((S, S))


def door(inset):
    """An arched doorway as a mask."""
    m = Image.new("L", (S, S), 0)
    d = ImageDraw.Draw(m)
    left, right, top, bottom = 560 + inset, S - 560 - inset, 380 + inset, 1640 - inset
    r = (right - left) // 2
    d.ellipse((left, top, right, top + 2 * r), fill=255)
    d.rectangle((left, top + r, right, bottom), fill=255)
    return m


img = fade((26, 20, 44), (0, 0, 0))
glow = door(-30).filter(ImageFilter.GaussianBlur(150)).point(lambda v: int(v * 0.75))
img.paste(Image.new("RGB", (S, S), (140, 105, 250)), (0, 0), glow)
img.paste(fade((214, 200, 255), (138, 104, 246)), (0, 0), door(0))
d = ImageDraw.Draw(img)
cx, cy, h = S // 2 + 40, 1040, 230
d.polygon([(cx - h * 0.85, cy - h), (cx - h * 0.85, cy + h), (cx + h * 0.95, cy)], fill=(18, 10, 44))
icon = img.resize((1024, 1024), Image.LANCZOS)
icon.save(os.path.join(ROOT, "Sanctuary/Resources/Assets.xcassets/AppIcon.appiconset/AppIcon.png"))
small = icon.resize((256, 256), Image.LANCZOS)
small.save(os.path.join(ROOT, "docs/icon.png"))
small.save(os.path.join(ROOT, "Engine/media/web/icon.png"))
