from __future__ import annotations

import math
import struct
from io import BytesIO
from pathlib import Path

from PIL import Image, ImageDraw, ImageFilter

OUT = Path(r"E:\codes\go_projects\ada_work\assets\logo")
S = 4  # supersample factor relative to the 1024 design

WHITE = (255, 255, 255)
BLACK = (17, 17, 19)
BORDER = (226, 224, 217)


def px(v: float) -> float:
    return v * S


def rot_ellipse(cx, cy, rx, ry, deg, steps=220):
    a = math.radians(deg)
    ca, sa = math.cos(a), math.sin(a)
    pts = []
    for i in range(steps):
        t = 2 * math.pi * i / steps
        x, y = rx * math.cos(t), ry * math.sin(t)
        pts.append((px(cx + x * ca - y * sa), px(cy + x * sa + y * ca)))
    return pts


def quad(p0, p1, p2, n=48):
    out = []
    for i in range(n + 1):
        t = i / n
        x = (1 - t) ** 2 * p0[0] + 2 * (1 - t) * t * p1[0] + t ** 2 * p2[0]
        y = (1 - t) ** 2 * p0[1] + 2 * (1 - t) * t * p1[1] + t ** 2 * p2[1]
        out.append((px(x), px(y)))
    return out


def draw_panda(badge: bool = True, detail: bool = True) -> Image.Image:
    size = 1024
    big = size * S
    img = Image.new("RGBA", (big, big), (0, 0, 0, 0))
    d = ImageDraw.Draw(img)

    if badge:
        d.rounded_rectangle((0, 0, big - 1, big - 1), radius=px(236), fill=WHITE + (255,))
        d.rounded_rectangle(
            (px(10), px(10), px(1014), px(1014)), radius=px(226),
            outline=BORDER + (255,), width=max(1, round(px(6))),
        )

    # 耳朵
    for cx in (280, 744):
        d.ellipse((px(cx - 118), px(292 - 118), px(cx + 118), px(292 + 118)), fill=BLACK + (255,))

    # 脸下的柔和阴影:不用粗描边,让白脸和背景分开。小尺寸不加阴影,避免糊。
    if detail:
        shadow = Image.new("RGBA", (big, big), (0, 0, 0, 0))
        ImageDraw.Draw(shadow).ellipse(
            (px(512 - 296), px(584 - 296), px(512 + 296), px(584 + 296)),
            fill=(0, 0, 0, 30),
        )
        img.alpha_composite(shadow.filter(ImageFilter.GaussianBlur(radius=px(18)))
    )
    d = ImageDraw.Draw(img)

    # 脸
    face = (px(512 - 288), px(560 - 288), px(512 + 288), px(560 + 288))
    d.ellipse(face, fill=WHITE + (255,))
    if not badge:
        # 透明版在浅色背景上需要一点边界;深色背景由白脸自己撑住。
        d.ellipse(face, outline=(226, 224, 217, 255), width=max(1, round(px(6))))

    # 眼斑 + 高光
    d.polygon(rot_ellipse(392, 556, 82, 108, 15), fill=BLACK + (255,))
    d.polygon(rot_ellipse(632, 556, 82, 108, -15), fill=BLACK + (255,))
    if detail:
        for cx in (414, 610):
            r = 15
            d.ellipse((px(cx - r), px(530 - r), px(cx + r), px(530 + r)), fill=(255, 255, 255, 238))

    # 鼻子:圆角三角形 + 细小高光
    d.polygon([(px(470), px(666)), (px(554), px(666)), (px(512), px(704))], fill=BLACK + (255,))
    d.ellipse((px(470), px(654), px(554), px(678)), fill=BLACK + (255,))
    d.ellipse((px(504), px(676), px(516), px(688)), fill=(255, 255, 255, 110))

    # 嘴:极轻的一条 U 形
    if detail:
        d.line(quad((488, 710), (512, 728), (536, 710)), fill=BLACK + (255,), width=max(1, round(px(7))))

    return img.resize((size, size), Image.LANCZOS)


def write_ico(path: Path, images: dict[int, Image.Image]) -> None:
    payloads = []
    for size, img in sorted(images.items()):
        buf = BytesIO()
        img.convert("RGBA").save(buf, format="PNG")
        payloads.append((size, buf.getvalue()))
    offset = 6 + 16 * len(payloads)
    directory = bytearray()
    for size, data in payloads:
        dim = 0 if size >= 256 else size
        directory += struct.pack("<BBBBHHII", dim, dim, 0, 0, 1, 32, len(data), offset)
        offset += len(data)
    with path.open("wb") as f:
        f.write(struct.pack("<HHH", 0, 1, len(payloads)))
        f.write(directory)
        for _, data in payloads:
            f.write(data)


def main() -> None:
    OUT.mkdir(parents=True, exist_ok=True)
    detail = draw_panda(True, detail=True)
    small = draw_panda(True, detail=False)
    detail.save(OUT / "ada-logo-1024.png")
    for size in (512, 256, 128, 64, 48, 32):
        detail.resize((size, size), Image.LANCZOS).save(OUT / f"ada-logo-{size}.png")
    for size in (24, 20, 16):
        small.resize((size, size), Image.LANCZOS).save(OUT / f"ada-logo-{size}.png")

    mark = draw_panda(False, detail=True)
    mark.save(OUT / "ada-mark-1024.png")
    for size in (512, 256, 128, 64, 32):
        mark.resize((size, size), Image.LANCZOS).save(OUT / f"ada-mark-{size}.png")

    ico = {
        16: small.resize((16, 16), Image.LANCZOS),
        20: small.resize((20, 20), Image.LANCZOS),
        24: small.resize((24, 24), Image.LANCZOS),
        32: detail.resize((32, 32), Image.LANCZOS),
        40: detail.resize((40, 40), Image.LANCZOS),
        48: detail.resize((48, 48), Image.LANCZOS),
        64: detail.resize((64, 64), Image.LANCZOS),
        128: detail.resize((128, 128), Image.LANCZOS),
        256: detail.resize((256, 256), Image.LANCZOS),
    }
    write_ico(OUT / "ada.ico", ico)
    print("wrote", OUT)


if __name__ == "__main__":
    main()
