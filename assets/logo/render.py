from __future__ import annotations

import struct
from io import BytesIO
from pathlib import Path

from PIL import Image, ImageDraw

OUT = Path(r"E:\codes\go_projects\ada_work\assets\logo")
SRC = OUT / "panda-brush-source.png"

PAPER = (247, 242, 232)
BORDER = (226, 217, 202)
INK = (24, 21, 18)


def load_art() -> Image.Image:
    """水墨源图本身是透明底:直接按 alpha 裁切,保留原始笔触与浓淡。"""
    src = Image.open(SRC).convert("RGBA")
    alpha = src.getchannel("A")
    bbox = alpha.getbbox()
    if bbox is None:
        raise SystemExit("源图没有找到墨迹")
    # 留一点呼吸,避免笔锋贴边。
    pad = 24
    box = (
        max(0, bbox[0] - pad),
        max(0, bbox[1] - pad),
        min(src.width, bbox[2] + pad),
        min(src.height, bbox[3] + pad),
    )
    return src.crop(box)


def fit_art(art: Image.Image, box_w: int, box_h: int) -> Image.Image:
    scale = min(box_w / art.width, box_h / art.height)
    size = (max(1, round(art.width * scale)), max(1, round(art.height * scale)))
    return art.resize(size, Image.LANCZOS)


def logo_square(art: Image.Image, size: int = 1024, box: float = 0.88) -> Image.Image:
    """带纸底的方形图标:不裁切原画,只让水墨落在纸上。"""
    img = Image.new("RGBA", (size, size), (0, 0, 0, 0))
    d = ImageDraw.Draw(img)
    radius = round(size * 236 / 1024)
    d.rounded_rectangle((0, 0, size - 1, size - 1), radius=radius, fill=PAPER + (255,))
    inset = max(1, round(size * 4 / 1024))
    d.rounded_rectangle(
        (inset, inset, size - 1 - inset, size - 1 - inset),
        radius=max(1, radius - inset),
        outline=BORDER + (255,), width=max(1, round(size * 3 / 1024)),
    )
    width = round(size * box)
    placed = fit_art(art, width, width)
    x = (size - placed.width) // 2
    y = (size - placed.height) // 2
    img.alpha_composite(placed, (x, y))
    return img


def mark_square(art: Image.Image, size: int = 1024, box: float = 0.92) -> Image.Image:
    img = Image.new("RGBA", (size, size), (0, 0, 0, 0))
    width = round(size * box)
    placed = fit_art(art, width, width)
    img.alpha_composite(placed, ((size - placed.width) // 2, (size - placed.height) // 2))
    return img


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


def write_image_svg(path: Path, png: Path) -> None:
    """SVG 只做 1024 PNG 的外壳:水墨原图不强行描成路径,保留真实笔触。"""
    path.write_text(
        '<svg xmlns="http://www.w3.org/2000/svg" width="1024" height="1024" '
        'viewBox="0 0 1024 1024">\n'
        f'  <image width="1024" height="1024" href="{png.name}"/>\n'
        "</svg>\n",
        encoding="utf-8",
    )


def main() -> None:
    OUT.mkdir(parents=True, exist_ok=True)
    art = load_art()
    source = logo_square(art)
    mark = mark_square(art)

    source.save(OUT / "ada-logo-1024.png")
    for size in (512, 256, 128, 64, 48, 32, 24, 20, 16):
        source.resize((size, size), Image.LANCZOS).save(OUT / f"ada-logo-{size}.png")

    mark.save(OUT / "ada-mark-1024.png")
    for size in (512, 256, 128, 64, 32):
        mark.resize((size, size), Image.LANCZOS).save(OUT / f"ada-mark-{size}.png")

    ico = {
        16: source.resize((16, 16), Image.LANCZOS),
        20: source.resize((20, 20), Image.LANCZOS),
        24: source.resize((24, 24), Image.LANCZOS),
        32: source.resize((32, 32), Image.LANCZOS),
        40: source.resize((40, 40), Image.LANCZOS),
        48: source.resize((48, 48), Image.LANCZOS),
        64: source.resize((64, 64), Image.LANCZOS),
        128: source.resize((128, 128), Image.LANCZOS),
        256: source.resize((256, 256), Image.LANCZOS),
    }
    write_ico(OUT / "ada.ico", ico)

    write_image_svg(OUT / "ada-logo.svg", OUT / "ada-logo-1024.png")
    write_image_svg(OUT / "ada-mark.svg", OUT / "ada-mark-1024.png")
    print("wrote", OUT)


if __name__ == "__main__":
    main()
