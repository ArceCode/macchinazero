#!/usr/bin/env python3
"""Regenerate the header, the wordmark, the icons and the social images."""

import argparse
import math
import random
import re
import struct
import unicodedata
import zlib
from itertools import groupby
from pathlib import Path

WEB = Path(__file__).resolve().parents[1] / "web"
NIGHT, SKY, GOLD, LIGHT = "0e2524", "143c40", "ffdb72", "fff8e6"
RED, MINT = "f0705a", "7fe0b4"
INK, ACCENT, DAY = "1d4a33", "c9452b", "a6daee"
# Every color of the night scene that changes in the light theme.
DAYLIGHT = {
    SKY: DAY, "1a4a4d": "b0dff0", "22595a": "bce5f1", "33706a": "cbebee", "5b8b74": "dcefe3",
    "97a77b": "eef1d3", "d9bd7c": "fbecbb", "ffcf83": "ffdf98",
    "8fb59a": "ffffff", "3b7a70": "86bf86", "245a53": "5fa564", NIGHT: "377a43",
    "0a1b1b": "43544c", "8d8a5f": "f3e7b8", "1a4541": "c77b55", GOLD: "ffd34f",
    "bfe6dd": "5b8fa3",
}
# The name lives in one place.
NAME = re.search(r'siteName = "([^"]+)"', (WEB.parent / "brand.go").read_text())[1]


class Canvas:
    """Draw on an integer grid. Empty pixels remain transparent."""

    def __init__(self, width, height):
        self.width = width
        self.height = height
        self.rows = [[None] * width for _ in range(height)]

    def rect(self, x, y, width, height, color):
        for j in range(max(y, 0), min(y + height, self.height)):
            for i in range(max(x, 0), min(x + width, self.width)):
                self.rows[j][i] = color

    def dot(self, x, y, color):
        self.rect(x, y, 1, 1, color)

    def svg(self):
        # Encode continuous horizontal runs in one SVG path per color.
        paths = {}
        for y, row in enumerate(self.rows):
            x = 0
            for color, pixels in groupby(row):
                width = len(list(pixels))
                if color:
                    paths.setdefault(color, []).append(f"M{x} {y}h{width}v1H{x}z")
                x += width

        lines = [
            f'<svg xmlns="http://www.w3.org/2000/svg" '
            f'viewBox="0 0 {self.width} {self.height}" shape-rendering="crispEdges">'
        ]
        for color, runs in paths.items():
            lines.append(f'<path fill="#{color}" d="{"".join(runs)}"/>')
        lines.append("</svg>")
        return ("\n".join(lines) + "\n").encode("ascii")


def ridge(canvas, points, color, rng):
    """Fill the land below a line through the given peaks and valleys."""
    for (x0, y0), (x1, y1) in zip(points, points[1:]):
        for x in range(x0, x1 + 1):
            y = y0 + (y1 - y0) * (x - x0) / (x1 - x0)
            canvas.rect(x, int(y + rng.uniform(-0.5, 0.5)), 1, canvas.height, color)


def sprite(canvas, x, y, rows, colors):
    for j, row in enumerate(rows):
        for i, pixel in enumerate(row):
            if pixel in colors:
                canvas.dot(x + i, y + j, colors[pixel])


def turbine(canvas, x, y):
    canvas.rect(x, y, 1, 24, LIGHT)
    for i in range(1, 7):
        canvas.dot(x, y - i, LIGHT)
        canvas.dot(x - i, y + i // 2, LIGHT)
        canvas.dot(x + i, y + i // 2, LIGHT)


def scene(day=False, walker=299):
    """Hills with a road shared by a bicycle, a walker and an electric car.

    Narrow headers hide the left half of the scene. Their version has the
    walker at 379, past the car.
    """
    canvas = Canvas(520, 52)
    rng = random.Random(64)
    canvas.rect(0, 0, 520, 52, SKY)
    # Keep the area behind the wordmark dark. Dither the edge of each band.
    bands = [(9, "1a4a4d"), (15, "22595a"), (21, "33706a"), (26, "5b8b74"),
             (30, "97a77b"), (34, "d9bd7c"), (38, "ffcf83")]
    for top, color in bands:
        for y in range(top, 52):
            left = 330 - top * 3 - (y - top) * 2
            canvas.rect(left, y, 520, 1, color)
            for dx in range(y % 2, 13, 2):
                canvas.dot(left - dx, y, color)
    for _ in range(60):
        x, y = rng.randrange(520), rng.randrange(2, 17)
        if not (8 < x < 200 and y > 9):
            star = rng.choice(["3f7f7e", "6fa9a3", LIGHT])
            if not day:
                canvas.dot(x, y, star)
    for y in range(-8, 9):
        radius = round(math.sqrt(70 - y * y))
        canvas.rect(428 - radius, 24 + y, radius * 2 + 1, 1, LIGHT if y < 3 and not day else GOLD)
    for x, y, width in [(262, 17, 22), (338, 12, 17), (384, 21, 26), (462, 15, 30)]:
        canvas.rect(x, y, width, 1, "8fb59a")
        canvas.rect(x + 3, y - 1, width // 2, 1, "8fb59a")

    ridge(canvas, [(150, 52), (212, 36), (238, 39), (276, 24), (302, 33), (331, 18),
                   (362, 32), (391, 26), (420, 36), (452, 27), (486, 34), (519, 22)], "3b7a70", rng)
    # Snow on the two highest peaks.
    for x, y in [(276, 24), (331, 18)]:
        for j in range(4):
            canvas.rect(x - j, y + j, j * 2 + 1, 1, LIGHT)
    for x, y in [(462, 14), (482, 18), (500, 12)]:
        turbine(canvas, x, y)
    ridge(canvas, [(120, 52), (205, 41), (246, 44), (290, 36), (334, 43), (372, 37),
                   (410, 42), (447, 36), (481, 41), (519, 34)], "245a53", rng)
    # A lit village on the middle hills.
    for x, y, width in [(281, 34, 5), (287, 32, 4), (292, 34, 6), (366, 35, 5), (372, 33, 6)]:
        canvas.rect(x, y, width, 8, "1a4541")
        canvas.rect(x + 1, y - 1, width - 2, 1, "1a4541")
        canvas.dot(x + 1, y + 2, GOLD)
        canvas.dot(x + width - 2, y + 4, GOLD)
    ridge(canvas, [(0, 51), (110, 48), (215, 44), (300, 45), (400, 43), (519, 44)], NIGHT, rng)
    for x, y in [(238, 34), (243, 37), (322, 35), (404, 33), (409, 36), (511, 32)]:
        canvas.rect(x, y, 1, 14, NIGHT)
        canvas.rect(x - 1, y + 2, 3, 9, NIGHT)
        canvas.rect(x - 2, y + 5, 5, 5, NIGHT)
    canvas.rect(0, 49, 520, 3, "0a1b1b")
    for x in range(4, 520, 14):
        canvas.rect(x, 50, 6, 1, "8d8a5f")

    paint = {"w": LIGHT, "r": RED, "g": GOLD, "k": "0a1b1b", "m": MINT, "c": "bfe6dd"}
    sprite(canvas, 258, 37, ["......ww....", "......ww....", "....rrr.....", "...rrrrr....",
                             "...rr..ww...", "...kkk...w..", "..wwkwwwwww.", ".w.wwk.ww.w.",
                             "w...wk.w...w", "w...wk.w...w", ".w.w....w.w.", "..w......w.."], paint)
    sprite(canvas, 342, 40, ["......wwwwwwww......", ".....wccwwcccww.....", "....wcccwwccccww....",
                             ".wwwwwwwwwwwwwwwwww.", "gwwwwwwwwwwwwwwwwwwr", "wwwwwwwwwwwwwwwwwwww",
                             "wwwkkkwwwwwwwwkkkwww", "..kkwkk......kkwkk..", "...kkk........kkk..."], paint)
    # The car is charging.
    charger = ["mmmmm", "mkkkm", "mkgkm", "mggkm", "mkggm", "mgkkm", "mkkkm",
               "mmmmm", "mmmmm", "mmmmm", "mmmmm", "mmmmm", "mmmmm", "mmmmm"]
    sprite(canvas, 368, 35, charger, paint)
    canvas.rect(362, 45, 6, 1, GOLD)
    if day:
        canvas.rows = [[DAYLIGHT.get(color, color) for color in row] for row in canvas.rows]
        # Green on green is hard to see. Draw a white charger with a dark edge.
        sprite(canvas, 368, 35, charger, {"m": "ffffff", "k": "1f66c1", "g": "ffe066"})
        canvas.rect(368, 34, 5, 1, "2b3b4a")
        for x in (367, 373):
            canvas.rect(x, 35, 1, 14, "2b3b4a")
        canvas.dot(367, 45, DAYLIGHT[GOLD])
    paint = ({"s": "f5bd85", "r": "e2533c", "b": "2f5f8a"} if day else
             {"s": "ffcf83", "r": RED, "b": "bfe6dd"}) | {"g": GOLD, "w": LIGHT}
    sprite(canvas, walker, 37, ["...ss.............", "...ss.............", "..rrr.............",
                                "..rrrr............", "..rrrsg...........", "..rrr..g..........",
                                "..bbb...g.....ww..", "..bbbb...g....wwww", ".bb.bb....gg..ww..",
                                ".bb..bb.w...ggww..", "bb...bb..wwwwwww..", "ww...ww..w.w.w.w.."], paint)
    return canvas


FONT = {
    "A": "011110 110011 110011 111111 110011 110011 110011",
    "B": "111110 110011 110011 111110 110011 110011 111110",
    "C": "011110 110011 110000 110000 110000 110011 011110",
    "D": "111110 110011 110011 110011 110011 110011 111110",
    "E": "111111 110000 110000 111110 110000 110000 111111",
    "F": "111111 110000 110000 111110 110000 110000 110000",
    "G": "011110 110011 110000 110111 110011 110011 011110",
    "H": "110011 110011 110011 111111 110011 110011 110011",
    "I": "1111 0110 0110 0110 0110 0110 1111",
    "J": "001111 000011 000011 000011 110011 110011 011110",
    "K": "110011 110110 111100 111000 111100 110110 110011",
    "L": "110000 110000 110000 110000 110000 110000 111111",
    "M": "1100011 1110111 1111111 1101011 1100011 1100011 1100011",
    "N": "110011 111011 111011 111111 110111 110111 110011",
    "O": "011110 110011 110011 110011 110011 110011 011110",
    "P": "111110 110011 110011 111110 110000 110000 110000",
    "Q": "011110 110011 110011 110011 110111 110011 011111",
    "R": "111110 110011 110011 111110 110110 110011 110011",
    "S": "011110 110011 110000 011110 000011 110011 011110",
    "T": "111111 001100 001100 001100 001100 001100 001100",
    "U": "110011 110011 110011 110011 110011 110011 011110",
    "V": "110011 110011 110011 110011 110011 011110 001100",
    "W": "1100011 1100011 1100011 1101011 1111111 1110111 1100011",
    "X": "110011 110011 011110 001100 011110 110011 110011",
    "Y": "110011 110011 110011 011110 001100 001100 001100",
    "Z": "111111 000011 000110 001100 011000 110000 111111",
    "0": "011110 110011 110111 111111 111011 110011 011110",
    "1": "0110 1110 0110 0110 0110 0110 1111",
    "2": "011110 110011 000011 000110 001100 011000 111111",
    "3": "111110 000011 000011 011110 000011 000011 111110",
    "4": "000110 001110 011110 110110 111111 000110 000110",
    "5": "111111 110000 110000 111110 000011 110011 011110",
    "6": "011110 110000 110000 111110 110011 110011 011110",
    "7": "111111 000011 000110 001100 011000 011000 011000",
    "8": "011110 110011 110011 011110 110011 110011 011110",
    "9": "011110 110011 110011 011111 000011 000011 011110",
    "'": "11 11 01 00 00 00 00",
    "-": "0000 0000 0000 1111 0000 0000 0000",
    ".": "00 00 00 00 00 11 11",
}


def logo(day=False):
    """Draw the site name. The words after the first have their own color."""
    first, rest, under = (INK, ACCENT, "ffffff") if day else (LIGHT, GOLD, NIGHT)
    name = "".join(c for c in unicodedata.normalize("NFD", NAME.upper())
                   if unicodedata.category(c) != "Mn")
    width = sum(4 if c == " " else len(FONT[c].split()[0]) + 1 for c in name) - 1
    canvas = Canvas(width, 9)
    for shadow in (1, 0):
        x, ink = 0, first
        for char in name:
            if char == " ":
                x += 4
                ink = rest
                continue
            rows = FONT[char].split()
            for y, row in enumerate(rows):
                for i, pixel in enumerate(row):
                    if pixel == "1":
                        canvas.dot(x + i, y + shadow, under if shadow else ink)
            x += 1 + len(rows[0])
    return canvas


def mark():
    """A map pin with a bolt, on a bicycle track."""
    colors = {"#": "0a1b1b", "r": RED, "d": "c04f42", "w": LIGHT, "g": GOLD, "t": MINT}
    drawing = [
        "        ##########        ",
        "      ##rrrrrrrrrr##      ",
        "     #rrrrrrrrrrrrdd#     ",
        "    #rrrr######rrrrdd#    ",
        "   #rrrr#wwwwww#rrrrdd#   ",
        "   #rrr#wwww##ww#rrrdd#   ",
        "   #rr#wwww#g#www#rrdd#   ",
        "   #rr#www#gg#www#rrdd#   ",
        "   #rr#ww#ggg##ww#rrdd#   ",
        "   #rr#ww##ggg#ww#rrdd#   ",
        "   #rr#www#gg#www#rrdd#   ",
        "   #rr#www#g#wwww#rrdd#   ",
        "   #rrr#ww##wwww#rrrdd#   ",
        "    #rrr#wwwwww#rrrdd#    ",
        "    #rrrr######rrrrdd#    ",
        "     #rrrrrrrrrrrrdd#     ",
        "      #rrrrrrrrrrdd#      ",
        "       #rrrrrrrrdd#       ",
        "  ####  #rrrrrrdd#  ####  ",
        " #tttt###rrrrrdd###tttt#  ",
        " #tttttttt#rrdd#ttttttt#  ",
        "  ##ttttttt####ttttttt#   ",
        "    ################      ",
    ]
    canvas = Canvas(26, 23)
    sprite(canvas, 0, 0, drawing, colors)
    return canvas


def png(canvas, scale=1):
    """Integer enlargement keeps the pixel grid aligned at every output size."""
    def chunk(tag, data):
        return struct.pack(">I", len(data)) + tag + data + struct.pack(">I", zlib.crc32(tag + data))

    colors = {None: bytes(4)}
    for row in canvas.rows:
        for color in set(row) - colors.keys():
            colors[color] = bytes.fromhex(color + "ff") * scale
    colors[None] *= scale
    pixels = b"".join((b"\0" + b"".join(colors[c] for c in row)) * scale for row in canvas.rows)
    header = struct.pack(">IIBBBBB", canvas.width * scale, canvas.height * scale, 8, 6, 0, 0, 0)
    return (b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", header)
            + chunk(b"IDAT", zlib.compress(pixels, 9)) + chunk(b"IEND", b""))


def favicon():
    # Only the pin fits in a 16-pixel browser tab.
    icon = Canvas(16, 16)
    colors = {"#": NIGHT, "r": RED, "w": LIGHT, "g": GOLD}
    sprite(icon, 0, 0, [
        "    ########    ", "  ##rrrrrrrr##  ", " #rrrrrrrrrrrr# ", " #rrrwwwwwwrrr# ",
        "#rrrwwwwggwwrrr#", "#rrrwwwggwwwrrr#", "#rrrwwggggwwrrr#", "#rrrwwwggwwwrrr#",
        "#rrrwwggwwwwrrr#", " #rrrwwwwwwrrr# ", " #rrrrrrrrrrrr# ", "  #rrrrrrrrrr#  ",
        "   #rrrrrrrr#   ", "    #rrrrrr#    ", "     #rrrr#     ", "      ####      "], colors)
    return icon


def ico(icon):
    # Plain 32-bit Windows bitmaps with a bottom-up transparency mask.
    directory = struct.pack("<HHH", 0, 1, 3)
    images = b""
    for scale in (1, 2, 3):
        size = scale * icon.width
        rows = [[c for c in row for _ in range(scale)] for row in reversed(icon.rows) for _ in range(scale)]
        pixels = b"".join(bytes.fromhex(c)[::-1] + b"\xff" if c else bytes(4) for row in rows for c in row)
        stride = (size + 31) // 32 * 4
        mask = b"".join(int("".join("0" if c else "1" for c in row).ljust(stride * 8, "0"), 2)
                        .to_bytes(stride, "big") for row in rows)
        bitmap = struct.pack("<IiiHHIIiiII", 40, size, size * 2, 1, 32, 0, len(pixels), 0, 0, 0, 0)
        data = bitmap + pixels + mask
        directory += struct.pack("<BBBBHHII", size, size, 0, 0, 1, 32, len(data), 54 + len(images))
        images += data
    return directory + images


def icons():
    small = favicon()
    yield "favicon.svg", small.svg()
    yield "favicon.ico", ico(small)
    pc = mark()
    # 512px maskable artwork fits the central safe circle (radius 204.8).
    for name, size, scale in [("apple-touch-icon", 180, 5), ("icon-192", 192, 6),
                              ("icon-512", 512, 16), ("maskable", 512, 12),
                              ("monochrome", 512, 12), ("rss", 96, 3)]:
        tile = Canvas(size, size)
        mono = name == "monochrome"
        if not mono:
            tile.rect(0, 0, size, size, NIGHT)
        left, top = (size - pc.width * scale) // 2, (size - pc.height * scale) // 2
        for y, row in enumerate(pc.rows):
            for x, color in enumerate(row):
                if not color:
                    continue
                if mono:
                    # Launchers tint the alpha channel. Cut out the center and the outline.
                    if color in (LIGHT, "0a1b1b"):
                        continue
                    color = "ffffff"
                tile.rect(left + x * scale, top + y * scale, scale, scale, color)
        yield name + ".png", png(tile)


def social(sky):
    # A 400 x 210 scene at 3x gives a 1200 x 630 social image.
    bg = Canvas(400, 210)
    for y, color in [(0, "84c8e6"), (16, "8bcce8"), (51, "93d0ea"), (99, "9ad4ec"),
                     (130, "a0d7ed"), (157, DAY)]:
        bg.rect(0, y, 400, 210, color)
        for x in range(y % 2, 400, 2):
            bg.dot(x, y - 1, color)
    for y, row in enumerate(sky.rows):
        bg.rows[y + 158] = row[-400:]

    def cloud(x, y, width):
        bg.rect(x, y, width, 2, "ffffff")
        bg.rect(x + 4, y - 2, width // 2, 2, "ffffff")

    background = [row[:] for row in bg.rows]
    for x, y, width in [(38, 34, 34), (318, 22, 44), (352, 78, 26), (12, 84, 24), (70, 152, 30)]:
        cloud(x, y, width)

    def paste(image, x, y, scale):
        for j, row in enumerate(image.rows):
            for i, pixel in enumerate(row):
                if pixel:
                    bg.rect(x + i * scale, y + j * scale, scale, scale, pixel)

    name = logo(day=True)
    paste(mark(), 161, 21, 3)
    scale = min(4, 380 // name.width)
    paste(name, (400 - name.width * scale) // 2, 106, scale)
    yield "social.png", png(bg, 3)
    bg.rows = background
    # Leave the lettering area free of clouds.
    cloud(66, 158, 30)
    paste(mark(), 22, 16, 1)
    paste(name, 55, 20, 2 if name.width <= 160 else 1)
    yield "card.png", png(bg)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--check", action="store_true", help="compare without writing")
    args = parser.parse_args()
    sky = scene(day=True)
    for name, data in [("sky.svg", scene().svg()), ("sky-small.svg", scene(walker=379).svg()),
                       ("sky-day.svg", sky.svg()),
                       ("sky-day-small.svg", scene(day=True, walker=379).svg()),
                       ("logo.svg", logo().svg()), ("logo-day.svg", logo(day=True).svg()),
                       ("mark.svg", mark().svg()), *icons(), *social(sky)]:
        path = WEB / name
        if args.check:
            if not path.exists() or path.read_bytes() != data:
                raise SystemExit(f"{path.name} differs. Run python3 scripts/art.py to rebuild.")
        else:
            path.write_bytes(data)


if __name__ == "__main__":
    main()
