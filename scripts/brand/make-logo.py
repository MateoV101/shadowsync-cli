import sys
from PIL import Image, ImageFilter, ImageChops
src, out = sys.argv[1], sys.argv[2]
im = Image.open(src).convert("RGBA")
W, H = im.size
px = im.load()
digits = Image.new("L", (W, H), 0); dg = digits.load()
orange = Image.new("RGBA", (W, H), (0, 0, 0, 0)); og = orange.load()
for y in range(H):
    for x in range(W):
        r, g, b, a = px[x, y]
        if a < 20:
            continue
        if r - b > 60:
            og[x, y] = (232, 121, 50, min(255, a * 2))
        else:
            lum = (r + g + b) / 3
            ink = (255 - lum) / 255 * a / 255
            dg[x, y] = min(255, int(ink * 255 * 4))
sil = digits.point(lambda v: 255 if v > 30 else 0).filter(ImageFilter.MaxFilter(15))
sil = sil.filter(ImageFilter.GaussianBlur(14)).point(lambda v: 255 if v > 175 else 0)
sil = sil.filter(ImageFilter.MinFilter(7)).filter(ImageFilter.GaussianBlur(3))
bbox = ImageChops.lighter(sil, orange.getchannel("A")).getbbox()

def variant(ink, fill_alpha):
    v = Image.new("RGBA", (W, H), (0, 0, 0, 0))
    v.paste(Image.new("RGBA", (W, H), ink + (255,)), mask=sil.point(lambda a: int(a * fill_alpha)))
    v.alpha_composite(Image.merge("RGBA", (*Image.new("RGB", (W, H), ink).split(), digits)))
    v.alpha_composite(orange)
    return v.crop(bbox)

for name, ink, fill in (("logo", (24, 27, 32), 0.0), ("logo-dark", (231, 234, 238), 0.20)):
    v = variant(ink, fill)
    cw, ch = v.size; side = max(cw, ch) + 12
    sq = Image.new("RGBA", (side, side), (0, 0, 0, 0)); sq.paste(v, ((side - cw)//2, (side - ch)//2))
    sq.resize((256, 256), Image.LANCZOS).save(f"{out}/{name}.png", optimize=True)
    if name == "logo":
        sq.resize((180, 180), Image.LANCZOS).save(f"{out}/apple-touch-icon.png", optimize=True)
        sq.resize((32, 32), Image.LANCZOS).save(f"{out}/favicon.png", optimize=True)
print(bbox)
