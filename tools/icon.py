"""Draws the app icon and writes every size that is needed."""
from PIL import Image, ImageDraw
import math, os
S = 1024
img = Image.new("RGBA", (S, S), (0, 0, 0, 0))
g = Image.new("RGBA", (1, S))
for y in range(S):
    t = y / S
    g.putpixel((0, y), (int(14 + 4 * t), int(148 - 58 * t), int(146 - 30 * t), 255))
mask = Image.new("L", (S, S), 0)
ImageDraw.Draw(mask).rounded_rectangle((32, 32, S - 32, S - 32), 220, fill=255)
img.paste(g.resize((S, S)), (0, 0), mask)
d = ImageDraw.Draw(img)
w = (255, 255, 255, 255)
d.rounded_rectangle((452, 180, 572, 520), 40, fill=w)
d.polygon([(290, 440), (734, 440), (512, 676)], fill=w)
def wave(y, amp, th):
    top = [(x, y + amp * math.sin((x - 200) / 624 * 4 * math.pi)) for x in range(200, 825, 4)]
    for x, yy in top:
        d.ellipse((x - th, yy - th, x + th, yy + th), fill=w)
wave(790, 34, 34)
root = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..")
img.resize((256, 256), Image.LANCZOS).save(root + "/cmd/app/icon.ico", sizes=[(n, n) for n in (16, 20, 24, 32, 40, 48, 64, 128, 256)])
os.makedirs(root + "/extension/icons", exist_ok=True)
for n in (16, 32, 48, 128):
    img.resize((n, n), Image.LANCZOS).save(f"{root}/extension/icons/{n}.png")
img.resize((64, 64), Image.LANCZOS).save(root + "/internal/ui/web/icon.png")
