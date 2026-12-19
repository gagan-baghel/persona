#!/usr/bin/env python3
"""Regenerates the cockpit's alert sounds (WAV) and layered 3D launcher icon (PNG) with the Python standard library.

    python3 pico/spatial-cockpit/scripts/generate_assets.py

The output is deterministic: the WAV files come out byte for byte and the PNGs pixel for pixel (their compressed
bytes can differ between zlib builds).
"""
import math
import struct
import wave
import zlib
from pathlib import Path

PROJECT_ROOT = Path(__file__).resolve().parent.parent
ASSETS_AUDIO_DIR = PROJECT_ROOT / "app/src/main/assets/audio"
RES_DRAWABLE_DIR = PROJECT_ROOT / "app/src/main/res/drawable"
RES_MIPMAP_DIR = PROJECT_ROOT / "app/src/main/res/mipmap-xxxhdpi"



def write_mono_wav(filepath: Path, samples: list[float], sample_rate: int = 44100) -> None:
    with wave.open(str(filepath), "w") as wf:
        wf.setnchannels(1)
        wf.setsampwidth(2)
        wf.setframerate(sample_rate)
        frames = bytearray()
        for s in samples:
            clamped = max(-0.98, min(0.98, s))
            frames.extend(struct.pack("<h", int(clamped * 32767)))
        wf.writeframes(bytes(frames))


def synth_confirm_ping(sr: int = 44100) -> list[float]:
    dur = 0.68
    n = int(sr * dur)
    out = []
    for i in range(n):
        t = i / sr
        if t < 0.22:
            env = math.exp(-t * 11.0) * min(1.0, t / 0.008)
            sig = 0.65 * math.sin(2 * math.pi * 880.0 * t) + 0.25 * math.sin(2 * math.pi * 1760.0 * t)
        elif t >= 0.26:
            t2 = t - 0.26
            env = math.exp(-t2 * 7.5) * min(1.0, t2 / 0.008)
            sig = 0.65 * math.sin(2 * math.pi * 1318.5 * t2) + 0.28 * math.sin(2 * math.pi * 2637.0 * t2)
        else:
            env = 0.0
            sig = 0.0
        out.append(sig * env * 0.85)
    return out


def synth_approve_chime(sr: int = 44100) -> list[float]:
    dur = 0.55
    n = int(sr * dur)
    notes = [(0.0, 523.25), (0.09, 659.25), (0.18, 783.99)]
    out = []
    for i in range(n):
        t = i / sr
        val = 0.0
        for start, freq in notes:
            if t >= start:
                dt = t - start
                env = math.exp(-dt * 8.0) * min(1.0, dt / 0.006)
                val += 0.36 * env * (math.sin(2 * math.pi * freq * dt) + 0.3 * math.sin(4 * math.pi * freq * dt))
        out.append(val)
    return out


def synth_reject_low(sr: int = 44100) -> list[float]:
    dur = 0.48
    n = int(sr * dur)
    out = []
    for i in range(n):
        t = i / sr
        freq = 349.23 if t < 0.18 else 261.63
        dt = t if t < 0.18 else (t - 0.18)
        env = math.exp(-dt * 10.0) * min(1.0, dt / 0.008)
        sig = 0.6 * math.sin(2 * math.pi * freq * dt) + 0.2 * math.sin(2 * math.pi * (freq * 1.5) * dt)
        out.append(sig * env * 0.75)
    return out


def synth_complete_bell(sr: int = 44100) -> list[float]:
    dur = 0.60
    n = int(sr * dur)
    out = []
    for i in range(n):
        t = i / sr
        env = math.exp(-t * 6.5) * min(1.0, t / 0.01)
        sig = 0.5 * math.sin(2 * math.pi * 783.99 * t) + 0.35 * math.sin(2 * math.pi * 1174.66 * t)
        out.append(sig * env * 0.7)
    return out


def synth_ambient_cockpit(sr: int = 22050) -> list[float]:
    dur = 2.0
    n = int(sr * dur)
    out = []
    for i in range(n):
        t = i / sr
        mod = 0.75 + 0.25 * math.sin(2 * math.pi * 0.5 * t)
        sig = (
            0.35 * math.sin(2 * math.pi * 110.0 * t)
            + 0.22 * math.sin(2 * math.pi * 165.0 * t)
            + 0.12 * math.sin(2 * math.pi * 220.0 * t)
        )
        out.append(sig * mod * 0.25)
    return out


def write_png(filepath: Path, width: int, height: int, color_type: int, raw_rows: bytes) -> None:
    """Write standard PNG using pure Python zlib + struct (color_type: 6=RGBA, 0=Grayscale)."""
    def chunk(tag: bytes, data: bytes) -> bytes:
        crc = zlib.crc32(tag + data) & 0xFFFFFFFF
        return struct.pack(">I", len(data)) + tag + data + struct.pack(">I", crc)

    ihdr = struct.pack(">IIBBBBB", width, height, 8, color_type, 0, 0, 0)
    idat = zlib.compress(raw_rows, level=6)
    png_bytes = b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", ihdr) + chunk(b"IDAT", idat) + chunk(b"IEND", b"")
    filepath.write_bytes(png_bytes)


def generate_icons_stdlib(size: int = 1024) -> None:
    cx_mid = size * 0.5
    cy_mid = size * 0.5
    max_r = size * 0.47

    bg_rows = bytearray()
    sdf0_rows = bytearray()
    fg_rows = bytearray()
    sdf1_rows = bytearray()
    comp_rows = bytearray()

    satellites = [
        (size * 0.242, size * 0.420, size * 0.058, (103, 216, 148)),
        (size * 0.500, size * 0.207, size * 0.058, (240, 166, 108)),
        (size * 0.758, size * 0.420, size * 0.068, (99, 173, 255)),
    ]
    core_r = size * 0.138

    for y in range(size):
        bg_rows.append(0)
        sdf0_rows.append(0)
        fg_rows.append(0)
        sdf1_rows.append(0)
        comp_rows.append(0)
        dy = y - cy_mid
        for x in range(size):
            dx = x - cx_mid
            dist = math.hypot(dx, dy)

            # Opaque dark page with flat inset tracks; the launcher supplies the lighting.
            br, bg_g, bb = 17, 17, 19
            if abs(dist - size * 0.254) < 0.004 * size or abs(dist - size * 0.371) < 0.004 * size:
                br, bg_g, bb = 80, 80, 89
            bg_rows.extend((br, bg_g, bb, 255))

            # SDF 0 smooth circular signed-distance ramp
            s0 = int(max(0.0, min(1.0, (max_r - dist) / (size * 0.06) + 0.5)) * 255)
            sdf0_rows.append(s0)

            # Foreground central orb + 3 satellite agent orbs
            fr, fg_c, fb, fa = 0, 0, 0, 0
            min_fg_edge = core_r - dist
            if dist <= core_r:
                edge_blend = max(0.0, min(1.0, (core_r - dist) / 3.0))
                fr, fg_c, fb = 61, 154, 255
                if dist > core_r - 5.0:
                    fr, fg_c, fb = 224, 242, 254
                fa = int(255 * edge_blend)

            for sx, sy, sr, (cr, cg, cb) in satellites:
                sdist = math.hypot(x - sx, y - sy)
                min_fg_edge = max(min_fg_edge, sr - sdist)
                if sdist <= sr:
                    fr, fg_c, fb = (255, 255, 255) if sdist > sr - 3.5 else (cr, cg, cb)
                    fa = 255

            fg_rows.extend((fr, fg_c, fb, fa))
            s1 = int(max(0.0, min(1.0, min_fg_edge / (size * 0.04) + 0.5)) * 255)
            sdf1_rows.append(s1)

            # Alpha composite for mipmap launcher icon
            if fa > 0:
                a_f = fa / 255.0
                or_c = int(fr * a_f + br * (1.0 - a_f))
                og_c = int(fg_c * a_f + bg_g * (1.0 - a_f))
                ob_c = int(fb * a_f + bb * (1.0 - a_f))
                comp_rows.extend((or_c, og_c, ob_c, 255))
            else:
                comp_rows.extend((br, bg_g, bb, 255))

    write_png(RES_DRAWABLE_DIR / "icon_3d_layer_0.png", size, size, 6, bytes(bg_rows))
    write_png(RES_DRAWABLE_DIR / "icon_3d_sdf_0.png", size, size, 0, bytes(sdf0_rows))
    write_png(RES_DRAWABLE_DIR / "icon_3d_layer_1.png", size, size, 6, bytes(fg_rows))
    write_png(RES_DRAWABLE_DIR / "icon_3d_sdf_1.png", size, size, 0, bytes(sdf1_rows))
    write_png(RES_MIPMAP_DIR / "ic_spatial_launcher.png", size, size, 6, bytes(comp_rows))


if __name__ == "__main__":
    for directory in (ASSETS_AUDIO_DIR, RES_DRAWABLE_DIR, RES_MIPMAP_DIR):
        directory.mkdir(parents=True, exist_ok=True)
    write_mono_wav(ASSETS_AUDIO_DIR / "confirm_ping.wav", synth_confirm_ping())
    write_mono_wav(ASSETS_AUDIO_DIR / "approve_chime.wav", synth_approve_chime())
    write_mono_wav(ASSETS_AUDIO_DIR / "reject_low.wav", synth_reject_low())
    write_mono_wav(ASSETS_AUDIO_DIR / "complete_bell.wav", synth_complete_bell())
    write_mono_wav(ASSETS_AUDIO_DIR / "ambient_cockpit.wav", synth_ambient_cockpit(), sample_rate=22050)
    generate_icons_stdlib()
    print("Generated 5 spatial WAV files and 5 3D icon PNG files using Python stdlib.")
