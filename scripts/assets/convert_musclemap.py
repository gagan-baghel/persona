#!/usr/bin/env python3
"""Convert the pinned MuscleMap front and back geometry (requires svgpathtools==1.7.2).

Usage: python3 scripts/assets/convert_musclemap.py <MuscleMap checkout>
The generated asset includes the upstream license so it also travels in the binary.
"""
import argparse
import json
from pathlib import Path
import re
import subprocess

from svgpathtools import parse_path

COMMIT = "d53ddf4d480b65979f1008b203e6b6eda0e67e54"
SOURCE = f"https://github.com/melihcolpan/MuscleMap/tree/{COMMIT}"
DESTINATION = (Path(__file__).resolve().parents[2]
               / "server/internal/modules/health/strength_muscle_paths.json")
# Use base regions. The omitted subgroup silhouettes overlap their parent regions.
REGIONS = {
    "chest": "chest", "abs": "abs", "biceps": "biceps", "triceps": "triceps",
    "deltoids": "shoulders", "obliques": "abs", "quadriceps": "quads",
    "calves": "calves", "adductors": "adductors", "trapezius": "traps",
    "forearm": "forearms", "tibialis": "", "serratus": "", "hipFlexors": "",
    "upperBack": "upper_back", "lowerBack": "lower_back", "gluteal": "glutes",
    "hamstring": "hamstrings", "neck": "", "hands": "", "knees": "", "ankles": "",
    "feet": "", "head": "", "hair": "",
}


def sample(segment, start=0., end=1., depth=0):
    """Approximate a curve to within the drawing's pixel scale, including S shapes."""
    a, b = segment.point(start), segment.point(end)
    error = max(abs(segment.point(start + (end - start) * t) - (a + (b - a) * t))
                for t in (.25, .5, .75))
    if error <= 2.5 or depth == 12:
        yield b
        return
    mid = (start + end) / 2
    yield from sample(segment, start, mid, depth + 1)
    yield from sample(segment, mid, end, depth + 1)


def space_arc_flags(path):
    # SVG permits adjacent one-digit arc flags and x coordinates. Give the parser separate tokens.
    number = r"[-+]?(?:[0-9]*\.[0-9]+|[0-9]+\.?[0-9]*)(?:[eE][-+]?[0-9]+)?"
    arc = re.compile(r"[ ,]*".join(f"({part})" for part in
                                    [number, number, number, "[01]", "[01]", number, number]))

    def expand(match):
        rest = match[2].lstrip(" ,")
        args = []
        while rest:
            values = arc.match(rest)
            if values is None:
                raise ValueError(f"invalid arc: {match[0]}")
            args.extend(values.groups())
            rest = rest[values.end():].lstrip(" ,")
        return match[1] + " ".join(args)

    return re.sub(r"([Aa])([^MmLlHhVvCcSsQqTtAaZz]+)", expand, path)


def convert(path, left, offset):
    def point(p):
        return (round((p.real - left) / 3) + offset, round((p.imag - 95) / 3))

    result = []
    for subpath in parse_path(space_arc_flags(path)).continuous_subpaths():
        previous = point(subpath[0].start)
        points = [f"M{previous[0]} {previous[1]}"]
        deltas = []
        for segment in subpath:
            for p in sample(segment):
                current = point(p)
                if current != previous:
                    deltas.append(f"{current[0] - previous[0]} {current[1] - previous[1]}")
                previous = current
        if deltas:
            points.append("l" + " ".join(deltas))
            if subpath.isclosed():
                points.append("z")
            result.append("".join(points))
    return "".join(result)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("checkout", type=Path)
    checkout = parser.parse_args().checkout.resolve()
    def upstream(path):
        return subprocess.check_output(["git", "-C", str(checkout), "show", f"{COMMIT}:{path}"],
                                       encoding="utf-8")

    nodes = []
    input_bytes = 0
    for side, left, offset in (("Front", 0, 0), ("Back", 718, 215)):
        raw = upstream(f"Sources/MuscleMap/Data/Male{side}Paths.swift")
        for slug, block in re.findall(r"slug: \.(\w+),([\s\S]*?)(?=\n        \))", raw):
            paths = re.findall(r'"([^"]+)"', block)
            input_bytes += sum(len(path) for path in paths)
            if slug not in REGIONS:
                continue
            # One node per region and side keeps the JSON overhead low.
            path = "".join(convert(p, left, offset) for p in paths)
            if not path or len(path) > 4096 or len(re.findall(r"[Mlz]|-?\d+", path)) >= 1024:
                raise ValueError(f"{side} {slug}: path outside the diagram limits")
            nodes.append({"muscle": REGIONS[slug], "d": path})
    if not 0 < len(nodes) <= 128:
        raise ValueError("invalid diagram node count")
    asset = {"source": SOURCE, "license": upstream("LICENSE"),
             "nodes": nodes}
    DESTINATION.write_text(json.dumps(asset, separators=(",", ":")) + "\n", encoding="utf-8")
    print(f"{input_bytes} input path bytes, {DESTINATION.stat().st_size} asset bytes, {len(nodes)} nodes")


if __name__ == "__main__":
    main()
