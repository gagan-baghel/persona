"""Translate the shared JSON replay into a temporary C test include."""
import base64
import json
from pathlib import Path
import sys


def literal(data):
    # Fixed-width octal escapes keep the generated file independent of the C source encoding.
    return '"' + "".join(f"\\{byte:03o}" for byte in data) + '"'


def main():
    fixture = json.loads(Path(sys.argv[1]).read_text())
    assert fixture["schema_version"] == 1 and fixture["kind"] == "grid"
    with Path(sys.argv[2]).open("w") as output:
        def line(text):
            print(text, file=output)

        for ci, case in enumerate(fixture["cases"]):
            name = f"recorded_{ci}"
            frames = case["input"]["frames"]
            steps = case["expected"]["steps"]
            assert len(frames) == len(steps)
            for fi, step in enumerate(steps):
                assert len(step["text"]) == step["rows"]
                line(f"static const char *const {name}_text_{fi}[] = {{")
                for row, cols in zip(step["text"], step["row_lengths"], strict=True):
                    assert len(row) == cols == step["cols"]
                    line(f"    {literal(row.encode())},")
                line("};")
            line(f"static const struct recorded_step {name}[] = {{")
            for fi, (frame, step) in enumerate(zip(frames, steps, strict=True)):
                contents = base64.b64decode(frame["base64"], validate=True)
                reset = frame.get("reset", {"cols": 0, "rows": 0})
                cursor = step["cursor"]
                line(f"    {{{literal(contents)}, {len(contents)}, {reset['cols']}, {reset['rows']},")
                line(f"     {step['cols']}, {step['rows']}, {cursor['col']}, {cursor['row']}, "
                     f"{int(cursor['visible'])}, {name}_text_{fi}}},")
            line("};")
        line("static const struct recorded_case recorded_cases[] = {")
        for ci, case in enumerate(fixture["cases"]):
            grid = case["input"]
            line(f"    {{{grid['cols']}, {grid['rows']}, recorded_{ci}, {len(grid['frames'])}}},")
        line("};")


if __name__ == "__main__":
    main()
