#!/usr/bin/env python3
"""Fail when a web end-to-end script grows its waits for network idle (#22564).

Persona's pages hold WebSockets open, so `networkidle` (`wait_for_load_state("networkidle")`,
`waitUntil: "networkidle"`) may never settle, or settles by luck. Wait for `load`, then for the page's own text or
element (docs/lessons/testing.md). This counts `networkidle` per file in the browser end-to-end scripts
(scripts/test/*_e2e.py and web/e2e/). The committed counts (scripts/ci/web_e2e_wait_baseline.json) may stay or go
down, never up, and a new file starts at zero. --update lowers the baseline; the engine and its rules are
scripts/ci/web_token_ratchet.py's.
"""
from pathlib import Path
import re
import sys

sys.path.insert(0, str(Path(__file__).resolve().parent))
import web_token_ratchet as engine  # noqa: E402

BASELINE_REL = "scripts/ci/web_e2e_wait_baseline.json"
E2E_SUFFIXES = (".py", ".mjs", ".js", ".ts")


def covers(path):
    parts = path.split("/")
    if "node_modules" in parts:
        return False
    if path.startswith("scripts/test/") and len(parts) == 3:
        return parts[-1].endswith("_e2e.py")
    return path.startswith("web/e2e/") and path.endswith(E2E_SUFFIXES)


CATEGORIES = (
    engine.Category("networkidle", "networkidle wait(s)",
                    "wait for load, then for the page's own text or element (docs/lessons/testing.md)",
                    engine.count_regex(re.compile(r"networkidle"))),
)

RATCHET = engine.Ratchet("web e2e wait ratchet", BASELINE_REL, CATEGORIES, covers, ("scripts/test", "web/e2e"))


def main(argv=None):
    return RATCHET.main(argv, "scripts/ci/web_e2e_wait_ratchet.py", __doc__.splitlines()[0])


if __name__ == "__main__":
    sys.exit(main())
