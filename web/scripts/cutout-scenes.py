"""Give the device scene art a transparent background.

The nine scene renders were exported as opaque PNGs with a white backdrop plus
a soft contact shadow. Drawn on the app's light-grey surface they showed as a
hard white rectangle — a pasted-on sticker rather than part of the layout. The
fix is in the asset: the backdrop becomes transparent, so the art sits on
whatever surface the design uses.

Why not "white becomes transparent": the robot, desk and chair are white too.
A luminance threshold either leaves a white halo (shadow not removed) or eats
the desk (everything white is removed). Both were tried and look wrong.

What works is region growing from the border that only walks across *smooth*
transitions. The backdrop is a gentle gradient — white into the shadow and back
— while the object's silhouette is a sharp edge. So the fill spreads through
the shadow and stops at the model. Where the white object meets the white
backdrop without an edge, the fill leaks slightly, which is invisible because
both are the same colour.

Alpha is then feathered by a pixel or so to keep the cut edge from aliasing.
"""

from __future__ import annotations

import pathlib
import sys
from collections import deque

import numpy as np
from PIL import Image
from scipy import ndimage

# Largest luminance step the fill will cross. The shadow gradient is far
# gentler than this; the silhouette edge is far steeper.
MAX_STEP = 1
# Feather width in pixels at the cut edge.
FEATHER = 1.2

ASSETS = pathlib.Path(__file__).resolve().parent.parent / "src" / "assets"


def cutout(path: pathlib.Path) -> None:
    img = Image.open(path).convert("RGB")
    rgb = np.asarray(img).astype(np.int16)
    h, w, _ = rgb.shape
    lum = rgb.min(axis=2)

    # Region growing from every border pixel across smooth luminance steps.
    bg = np.zeros((h, w), dtype=bool)
    q: deque[tuple[int, int]] = deque()
    for x in range(w):
        for y in (0, h - 1):
            if not bg[y, x]:
                bg[y, x] = True
                q.append((y, x))
    for y in range(h):
        for x in (0, w - 1):
            if not bg[y, x]:
                bg[y, x] = True
                q.append((y, x))

    while q:
        y, x = q.popleft()
        base = lum[y, x]
        for dy, dx in ((1, 0), (-1, 0), (0, 1), (0, -1)):
            ny, nx = y + dy, x + dx
            if ny < 0 or nx < 0 or ny >= h or nx >= w or bg[ny, nx]:
                continue
            if abs(int(lum[ny, nx]) - int(base)) <= MAX_STEP:
                bg[ny, nx] = True
                q.append((ny, nx))

    alpha = np.where(bg, 0.0, 1.0)
    alpha = ndimage.gaussian_filter(alpha, FEATHER)

    out = np.dstack([np.asarray(img), (alpha * 255).round().astype(np.uint8)])
    Image.fromarray(out, mode="RGBA").save(path, optimize=True)
    print(f"{path.name}: backdrop {bg.mean() * 100:.0f}% made transparent")


def main() -> int:
    files = sorted(ASSETS.glob("scene-*.png"))
    if not files:
        print("no scene-*.png found", file=sys.stderr)
        return 1
    for f in files:
        cutout(f)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
