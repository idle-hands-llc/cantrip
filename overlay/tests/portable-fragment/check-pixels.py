"""Compare an actual Quickshell screenshot to the portable fragment fixture."""
from pathlib import Path
import sys


def main(image, samples):
    width, height = 128, 96
    magic, dimensions, depth, pixels = Path(image).read_bytes().split(b"\n", 3)
    if (magic, dimensions, depth, len(pixels)) != (b"P6", f"{width} {height}".encode(), b"255", width * height * 3):
        raise SystemExit("expected a 128x96 RGB PPM screenshot from grim -t ppm")
    compared = 0
    for row in Path(samples).read_text().splitlines():
        row = row.strip()
        if not row or row.startswith("#"):
            continue
        x, y, _, _, _, _, r, g, b = map(int, row.split())
        if not (0 <= x < width and 0 <= y < height):
            raise SystemExit(f"pixel coordinates out of range: ({x}, {y})")
        offset = (y * width + x) * 3
        actual = tuple(pixels[offset : offset + 3])
        expected = (r, g, b)
        print(f"Quickshell ({x}, {y}): composited {actual} (expected {expected})")
        if any(abs(a - e) > 3 for a, e in zip(actual, expected)):
            raise SystemExit("pixel outside tolerance")
        compared += 1
    if not compared:
        raise SystemExit("pixel fixture contains no samples")


if __name__ == "__main__":
    main(*sys.argv[1:])
