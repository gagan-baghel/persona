"""Check the Watch assets that ship in the hub, including every decoded frame."""

import hashlib
from io import BytesIO
import json
from pathlib import Path
import struct
import subprocess
import sys
import tempfile
import unittest
import zlib

from PIL import Image, ImageDraw, ImageSequence

ROOT = Path(__file__).resolve().parents[2]
PET = ROOT / "server/internal/hub/personas/nwverse/pet"
GENERATOR = ROOT / "scripts/assets/make_watch_pet.py"
SIGNATURE = b"\x89PNG\r\n\x1a\n"
PHYS = struct.pack(">IIB", 0, 1, 0)
CLIPS = {
    "needs_you": (48, 10, 0),
    "working": (48, 10, 2),
    "done": (48, 12, 20),
    "idle": (60, 10, 0),
    "sleep": (60, 10, 15),
    "offline": (51, 10, 10),
    "tap": (14, 10, 0),
}
FACES = tuple(name for name in CLIPS if name != "tap")


class WatchPetAssetsTests(unittest.TestCase):
    def read_png(self, name, side):
        data = (PET / name).read_bytes()
        self.assertEqual(data[:8], SIGNATURE)
        chunks = []
        with BytesIO(data[8:]) as stream:
            while header := stream.read(8):
                length, kind = struct.unpack(">I4s", header)
                payload = stream.read(length)
                self.assertEqual(len(payload), length, kind)
                self.assertEqual(stream.read(4), struct.pack(">I", zlib.crc32(kind + payload)), kind)
                chunks.append((kind, payload))
        self.assertEqual(chunks[0], (b"IHDR", struct.pack(">IIBBBBB", side, side, 8, 3, 0, 0, 0)))
        self.assertEqual(chunks[-1], (b"IEND", b""))
        self.assertEqual([data for kind, data in chunks if kind == b"pHYs"], [PHYS])
        return chunks

    def test_all_manifest_entries_and_hashes(self):
        manifest = json.loads((PET / "pet.json").read_text())
        self.assertEqual(list(manifest), ["format", "size", "clips", "faces"])
        self.assertEqual((manifest["format"], manifest["size"]), (1, 288))
        self.assertEqual(list(manifest["clips"]), list(CLIPS))
        self.assertEqual(list(manifest["faces"]), list(FACES))

        for name, (frames, fps, still) in CLIPS.items():
            with self.subTest(clip=name):
                entry = manifest["clips"][name]
                self.assertEqual(list(entry), ["file", "sha256", "fps", "frames", "still"])
                self.assertEqual(entry["file"], f"pet/{name}.png")
                self.assertEqual((entry["frames"], entry["fps"], entry["still"]), (frames, fps, still))
                self.assertLess(still, frames)
                self.assertEqual(entry["sha256"], hashlib.sha256((PET / f"{name}.png").read_bytes()).hexdigest())

        for name in FACES:
            with self.subTest(face=name):
                entry = manifest["faces"][name]
                self.assertEqual(list(entry), ["file", "sha256"])
                self.assertEqual(entry["file"], f"pet/face-{name}.png")
                self.assertEqual(entry["sha256"], hashlib.sha256((PET / f"face-{name}.png").read_bytes()).hexdigest())

    def test_clip_timing_and_all_composited_frames(self):
        for name, (frames, fps, _) in CLIPS.items():
            with self.subTest(clip=name):
                filename = f"{name}.png"
                chunks = self.read_png(filename, 288)
                self.assertEqual([data for kind, data in chunks if kind == b"acTL"], [struct.pack(">II", frames, 0)])
                self.assertEqual([len(data) for kind, data in chunks if kind == b"PLTE"], [128 * 3])
                self.assertEqual([data for kind, data in chunks if kind == b"tRNS"], [b"\xff" * 127 + b"\0"])
                sequence = [struct.unpack_from(">I", data)[0] for kind, data in chunks if kind in (b"fcTL", b"fdAT")]
                self.assertEqual(sequence, list(range(len(sequence))))
                controls = [struct.unpack(">IIIIIHHBB", data) for kind, data in chunks if kind == b"fcTL"]
                self.assertEqual(len(controls), frames)
                self.assertEqual(controls[0][1:5], (288, 288, 0, 0))
                for index, (_, width, height, x, y, numerator, denominator, dispose, blend) in enumerate(controls):
                    with self.subTest(frame=index):
                        self.assertEqual((numerator, denominator, dispose, blend), (1, fps, 0, int(index > 0)))
                        self.assertGreater(width, 0)
                        self.assertGreater(height, 0)
                        self.assertLessEqual(x + width, 288)
                        self.assertLessEqual(y + height, 288)

                with Image.open(PET / filename) as image:
                    self.assertFalse(image.default_image)
                    self.assertEqual(image.n_frames, frames)
                    decoded = 0
                    for index, frame in enumerate(ImageSequence.Iterator(image)):
                        with self.subTest(decoded_frame=index):
                            self.assert_opaque(frame, 288)
                        decoded += 1
                    self.assertEqual(decoded, frames)

    def test_faces_are_opaque_indexed_pngs(self):
        for name in FACES:
            with self.subTest(face=name):
                filename = f"face-{name}.png"
                chunks = self.read_png(filename, 128)
                self.assertEqual([len(data) for kind, data in chunks if kind == b"PLTE"], [256 * 3])
                self.assertFalse({kind for kind, _ in chunks} & {b"acTL", b"fcTL", b"fdAT", b"tRNS"})
                with Image.open(PET / filename) as image:
                    self.assertEqual(image.n_frames, 1)
                    self.assert_opaque(image, 128)

    def assert_opaque(self, image, side):
        rgba = image.convert("RGBA")
        self.assertEqual(rgba.size, (side, side))
        self.assertEqual(rgba.getchannel("A").getextrema(), (255, 255))

    def test_pack_byte_budget(self):
        expected = {"pet.json", *(f"{name}.png" for name in CLIPS), *(f"face-{name}.png" for name in FACES)}
        self.assertEqual({path.name for path in PET.iterdir()}, expected)
        self.assertLessEqual(sum((PET / name).stat().st_size for name in expected), 709_897)

    def test_generator_is_deterministic_and_keeps_duplicate_frames(self):
        # Two separated changes leave unchanged pixels inside the frame rectangle.
        original = Image.new("RGB", (288, 288), (50, 175, 100))
        changed = original.copy()
        draw = ImageDraw.Draw(changed)
        draw.rectangle((8, 8, 15, 15), fill=(220, 70, 45))
        draw.rectangle((32, 32, 39, 39), fill=(30, 90, 220))

        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            source = root / "source"
            for name, (_, _, still) in CLIPS.items():
                art = source / "frames" / name
                art.mkdir(parents=True)
                original.save(art / "000.png")
                for index in range(1, still + 3):
                    changed.save(art / f"{index:03d}.png")
            for name in FACES:
                original.resize((128, 128)).save(source / f"face-{name}.png")

            first, second = root / "first", root / "second"
            for out in (first, second):
                subprocess.run([sys.executable, str(GENERATOR), str(source), "--out", str(out)], check=True)
            self.assertEqual({path.name: path.read_bytes() for path in first.iterdir()},
                             {path.name: path.read_bytes() for path in second.iterdir()})

            with Image.open(first / "tap.png") as image:
                self.assertEqual(image.n_frames, 3)
                for frame, expected in zip(ImageSequence.Iterator(image), (original, changed, changed), strict=True):
                    self.assertEqual(frame.convert("RGBA").tobytes(), expected.convert("RGBA").tobytes())


if __name__ == "__main__":
    unittest.main()
