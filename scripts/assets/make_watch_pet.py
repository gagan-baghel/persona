#!/usr/bin/env python3
"""Builds the Apple Watch's Milk Frog (docs/apple/persona.md "The Milk Frog on the watch") into the built-in nwverse package.

  python3 scripts/assets/make_watch_pet.py SOURCE [--from-pet] [--out DIR]

SOURCE holds the finished art, which stays out of the repo: frames/<clip>/000.png onward, and face-<state>.png. Each
clip becomes one animated PNG the watch plays, each face a small picture for the row and the watch face. pet.json
names them with their hashes, so a watch fetches only what changed. DIR defaults to the package's pet/.
With --from-pet, SOURCE is a separate, unquantized pet/ directory at the target sizes. Use a fixed original pack
to migrate existing art and keep its frame delays, loop counts and pixel density. Needs Pillow.
"""
import argparse
import hashlib
from io import BytesIO
import json
import pathlib
import struct
import zlib

from PIL import Image, ImageChops, ImageSequence

OUT = pathlib.Path("server/internal/hub/personas") / "nwverse" / "pet"
SIZE = 288  # pixels: the page draws it 144 points wide at 2x
FACE = 128
PNG_SIGNATURE = b"\x89PNG\r\n\x1a\n"
PIXEL_DENSITY = struct.pack(">IIB", 0, 1, 0)  # The original pack's pHYs for authored frames.
CLIP_COLORS = 127
TRANSPARENT = CLIP_COLORS
SAMPLE_SIDE = 72
# fps; still is the frame that shows the state alone (the always-on display, while the wrist is down).
CLIPS = {
    "needs_you": (10, 0), "working": (10, 2), "done": (12, 20), "idle": (10, 0),
    "sleep": (10, 15), "offline": (10, 10), "tap": (10, 0),
}
STATES = ["needs_you", "working", "done", "idle", "sleep", "offline"]


def png_chunks(png):
    if not png.startswith(PNG_SIGNATURE):
        raise ValueError("Expected a PNG file")
    offset = len(PNG_SIGNATURE)
    while offset < len(png):
        size, kind = struct.unpack_from(">I4s", png, offset)
        start = offset + 8
        yield kind, png[start:start + size]
        offset = start + size + 4


def png_chunk(kind, payload):
    return struct.pack(">I", len(payload)) + kind + payload + struct.pack(">I", zlib.crc32(kind + payload))


def png_header(side, palette, density):
    yield PNG_SIGNATURE
    yield png_chunk(b"IHDR", struct.pack(">IIBBBBB", side, side, 8, 3, 0, 0, 0))
    yield png_chunk(b"PLTE", palette)
    if density is not None:
        yield png_chunk(b"pHYs", density)


def compressed_indices(indices):
    # Pillow's indexed PNG writer leaves rows unfiltered, which compresses these sparse patches better.
    # Only the compressed pixel indices are used. The enclosing PNG supplies the shared palette.
    indexed = Image.frombytes("P", indices.size, indices.tobytes())
    with BytesIO() as stream:
        indexed.save(stream, format="PNG", bits=8, optimize=True)
        return b"".join(data for kind, data in png_chunks(stream.getvalue()) if kind == b"IDAT")


def index_pixels(indexed):
    return Image.frombytes("L", indexed.size, indexed.tobytes())


def shared_palette(frames):
    # Take the same regular sample from every frame, including holds, so stationary areas use stable colors.
    sample = Image.new("RGB", (SAMPLE_SIDE, SAMPLE_SIDE * len(frames)))
    for index, frame in enumerate(frames):
        thumb = frame.resize((SAMPLE_SIDE, SAMPLE_SIDE), Image.Resampling.NEAREST)
        sample.paste(thumb, (0, index * SAMPLE_SIDE))
    return sample.quantize(colors=CLIP_COLORS, method=Image.Quantize.MEDIANCUT, kmeans=1, dither=Image.Dither.NONE)


def encode_clip(frames, delays, plays, density):
    palette = shared_palette(frames)
    colors = bytes(palette.getpalette()).ljust(3 * (CLIP_COLORS + 1), b"\0")
    chunks = list(png_header(SIZE, colors, density))
    chunks.append(png_chunk(b"tRNS", b"\xff" * CLIP_COLORS + b"\0"))
    chunks.append(png_chunk(b"acTL", struct.pack(">II", len(frames), plays)))

    sequence = 0
    previous = None
    for frame, (numerator, denominator) in zip(frames, delays, strict=True):
        indices = index_pixels(frame.quantize(palette=palette, dither=Image.Dither.NONE))
        first = previous is None
        if first:
            x = y = 0
            patch = indices
        else:
            difference = ImageChops.difference(previous, indices)
            bounds = difference.getbbox()
            if bounds is None:
                # A transparent pixel holds the previous canvas for this frame's entire delay.
                x = y = 0
                patch = Image.new("L", (1, 1), TRANSPARENT)
            else:
                x, y = bounds[:2]
                patch = indices.crop(bounds)
                unchanged = difference.crop(bounds).point([255] + [0] * 255)
                patch.paste(TRANSPARENT, mask=unchanged)

        # Frame zero is also the fallback PNG. Later rectangles blend over a canvas that is never disposed.
        chunks.append(png_chunk(b"fcTL", struct.pack(
            ">IIIIIHHBB", sequence, patch.width, patch.height, x, y, numerator, denominator, 0, int(not first),
        )))
        sequence += 1
        compressed = compressed_indices(patch)
        if first:
            chunks.append(png_chunk(b"IDAT", compressed))
        else:
            chunks.append(png_chunk(b"fdAT", struct.pack(">I", sequence) + compressed))
            sequence += 1
        previous = indices
    chunks.append(png_chunk(b"IEND", b""))
    return b"".join(chunks)


def encode_face(frame, density):
    indexed = frame.quantize(colors=256, method=Image.Quantize.MEDIANCUT, dither=Image.Dither.NONE)
    colors = bytes(indexed.getpalette()).ljust(256 * 3, b"\0")
    chunks = list(png_header(FACE, colors, density))
    chunks.append(png_chunk(b"IDAT", compressed_indices(indexed)))
    chunks.append(png_chunk(b"IEND", b""))
    return b"".join(chunks)


def opaque_rgb(image, side):
    rgba = image.convert("RGBA")
    if rgba.getchannel("A").getextrema() != (255, 255):
        raise ValueError("Watch pet art must be fully opaque")
    rgb = rgba.convert("RGB")
    if rgb.size != (side, side):
        rgb = rgb.resize((side, side), Image.Resampling.LANCZOS)
    return rgb


def check_original(image, path, side):
    if image.mode not in ("RGB", "RGBA") or image.size != (side, side):
        raise ValueError(f"{path}: expected unquantized RGB art at {side}×{side}")


def read_original_clip(path):
    png = path.read_bytes()
    chunks = list(png_chunks(png))
    controls = dict(chunks)
    if b"acTL" not in controls:
        raise ValueError(f"{path}: expected an animated PNG")
    count, plays = struct.unpack(">II", controls[b"acTL"])
    delays = [struct.unpack(">IIIIIHHBB", data)[5:7] for kind, data in chunks if kind == b"fcTL"]
    with Image.open(BytesIO(png)) as image:
        check_original(image, path, SIZE)
        if image.info.get("default_image") or image.n_frames != count or len(delays) != count:
            raise ValueError(f"{path}: expected one animation frame per control chunk, including the first image")
        frames = [opaque_rgb(frame, SIZE) for frame in ImageSequence.Iterator(image)]
    return frames, delays, plays, controls.get(b"pHYs")


def read_art_frames(source, name, fps):
    frames = []
    for path in sorted((source / "frames" / name).glob("*.png")):
        with Image.open(path) as image:
            frames.append(opaque_rgb(image, SIZE))
    return frames, [(1, fps)] * len(frames), 0, PIXEL_DENSITY


def read_face(path, from_pet):
    png = path.read_bytes()
    with Image.open(BytesIO(png)) as image:
        if image.is_animated:
            raise ValueError(f"{path}: expected a still image")
        if from_pet:
            check_original(image, path, FACE)
        frame = opaque_rgb(image, FACE)
    density = dict(png_chunks(png)).get(b"pHYs") if from_pet else PIXEL_DENSITY
    return frame, density


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("source", type=pathlib.Path)
    parser.add_argument("--from-pet", action="store_true", help="migrate a separate, unquantized pet/ directory")
    parser.add_argument("--out", type=pathlib.Path, default=OUT)
    args = parser.parse_args()
    if args.source.resolve() == args.out.resolve():
        parser.error("SOURCE and the output directory must differ")

    images = {}
    clips = {}
    for name, (fps, still) in CLIPS.items():
        filename = f"{name}.png"
        if args.from_pet:
            frames, delays, plays, density = read_original_clip(args.source / filename)
        else:
            frames, delays, plays, density = read_art_frames(args.source, name, fps)
        if len(frames) <= still:
            parser.error(f"{name}: missing still frame {still}")
        data = encode_clip(frames, delays, plays, density)
        images[filename] = data
        clips[name] = {"file": f"pet/{filename}", "sha256": hashlib.sha256(data).hexdigest(),
                       "fps": fps, "frames": len(frames), "still": still}

    faces = {}
    for name in STATES:
        filename = f"face-{name}.png"
        data = encode_face(*read_face(args.source / filename, args.from_pet))
        images[filename] = data
        faces[name] = {"file": f"pet/{filename}", "sha256": hashlib.sha256(data).hexdigest()}

    manifest = {"format": 1, "size": SIZE, "clips": clips, "faces": faces}
    args.out.mkdir(parents=True, exist_ok=True)
    for filename, data in images.items():
        (args.out / filename).write_bytes(data)
    (args.out / "pet.json").write_bytes((json.dumps(manifest, indent=2) + "\n").encode("utf-8"))


if __name__ == "__main__":
    main()
