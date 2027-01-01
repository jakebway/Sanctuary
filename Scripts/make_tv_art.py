#!/usr/bin/env python3
"""Makes the Fire TV app's icon and its wide banner from the app icon. Needs Pillow."""
import os
from PIL import Image, ImageDraw, ImageFont

ROOT = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..")
OUT = os.path.join(ROOT, "TV/src/main/res/drawable-nodpi")
icon = Image.open(os.path.join(ROOT, "Sanctuary/Resources/Assets.xcassets/AppIcon.appiconset/AppIcon.png")).convert("RGB")
icon.resize((512, 512), Image.LANCZOS).save(os.path.join(OUT, "icon.png"))

banner = Image.new("RGB", (640, 360))
art = icon.resize((360, 360), Image.LANCZOS)
for y in range(360):  # carry the icon's own background across
    banner.paste(art.getpixel((0, y)), (0, y, 640, y + 1))
font = ImageFont.truetype(os.path.join(ROOT, "Sanctuary/Resources/Fonts/BricolageGrotesque-Bold.ttf"), 66)
banner.paste(art.crop((40, 0, 360, 360)), (0, 0))
ImageDraw.Draw(banner).text((252, 180), "Sanctuary", font=font, fill=(244, 242, 250), anchor="lm")
banner.save(os.path.join(OUT, "banner.png"))
