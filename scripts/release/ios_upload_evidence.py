#!/usr/bin/env python3
"""Parse App Store Connect upload evidence out of an iOS job log.

The unattended release closure historically recovered the ASC upload/file ids
and the exact checkout prefix from the downloadable job log *after* the run
finished. That one-shot log download is a single point of failure: a transient
proxy/TLS failure or a JSON error body left the closure without the ids and the
note renderer turned the missing values into literal ``?`` characters
(issue #34601, v0.21.0-beta.1 closure stall).

The release workflow now tees the upload output into
``release-evidence/asc-upload.log`` and merges the structured result into
``ios-testflight.json`` at record time. These pure parsers stay unit-testable
and are also reused by operator-side closure scripts that read a job log.

The asc table is UTF-8 box drawing, for example::

    │ bd64389a-…-… │ 05f97d38-…-… │ Persona.ipa │ 221651789 │ true │

GitHub job logs prefix every line with a timestamp, so matching is deliberately
line-oriented and whitespace/frame tolerant.
"""
from __future__ import annotations

import argparse
import json
import re
import sys
from pathlib import Path

UUID_RE = r"[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}"
UUID_PATTERN = re.compile(UUID_RE)
# Git prints the full SHA in some contexts and the 10+ character abbreviated
# prefix in the "HEAD is now at …" checkout line.
CHECKOUT_PATTERN = re.compile(r"HEAD is now at ([0-9a-f]{10,40})\b")
UPLOADING_PATTERN = re.compile(r"Uploading Persona\.ipa \(([\d,]+)\s*bytes\)")
# A table data row carries the file name and at least two UUIDs on one line.
IPA_ROW_PATTERN = re.compile(r"Persona\.ipa")
BYTES_PATTERN = re.compile(r"\b(\d{6,})\b")


def _clean_line(line: str) -> str:
    # Drop ANSI CSI sequences if a log captured them, plus the GitHub Actions
    # timestamp prefix ("2026-12-16T16:48:17.9043750Z ").
    line = re.sub(r"\x1b\[[0-9;]*m", "", line)
    line = re.sub(r"^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d+Z\s*", "", line)
    return line.strip()


def parse_upload_table(text: str) -> dict:
    """Return upload/file ids and byte size from the asc table output.

    The first UUID on the Persona.ipa row is the Upload ID and the second is
    the File ID (the table header order). Returns an empty dict when the row is
    absent or malformed; callers treat missing ids as supplementary evidence
    rather than a fatal error.
    """
    for raw in text.splitlines():
        line = _clean_line(raw)
        if not IPA_ROW_PATTERN.search(line):
            continue
        uuids = UUID_PATTERN.findall(line)
        if len(uuids) < 2:
            continue
        upload_id, file_id = uuids[0], uuids[1]
        size = None
        # Prefer the integer immediately following the file name cell.
        cells = [c.strip() for c in re.split(r"[│|]", line)]
        for idx, cell in enumerate(cells):
            if cell == "Persona.ipa" and idx + 1 < len(cells):
                m = re.fullmatch(r"([\d,]+)", cells[idx + 1])
                if m:
                    size = int(m.group(1).replace(",", ""))
                    break
        if size is None:
            numbers = [int(n) for n in BYTES_PATTERN.findall(line)]
            # The size cell is the only large plain integer on the row.
            size = next((n for n in numbers if n > 1_000_000), None)
        return {
            "asc_upload_id": upload_id,
            "asc_file_id": file_id,
            "ipa_bytes": size,
        }
    return {}


def parse_checkout_head(text: str) -> str | None:
    """Return the newest checkout SHA/prefix printed in a log, or None."""
    matches = CHECKOUT_PATTERN.findall(text)
    return matches[-1] if matches else None


def parse_uploading_bytes(text: str) -> int | None:
    """Return the byte count from the 'Uploading Persona.ipa (N bytes)' line."""
    m = UPLOADING_PATTERN.search(text)
    return int(m.group(1).replace(",", "")) if m else None


def extract_evidence(text: str) -> dict:
    """Aggregate every recoverable iOS upload/checkout field from log text."""
    evidence: dict = {}
    evidence.update(parse_upload_table(text))
    head = parse_checkout_head(text)
    if head:
        evidence["checkout_head"] = head
    uploading = parse_uploading_bytes(text)
    if uploading and not evidence.get("ipa_bytes"):
        evidence["ipa_bytes"] = uploading
    return evidence


def merge_into_evidence(evidence_path: str | Path, log_text: str) -> dict:
    """Merge parsed log evidence into an ios-testflight.json dict on disk.

    Existing non-empty values win: the workflow's ASC API read-back is the
    authoritative build/state source, while the log only supplements ids and
    the checkout prefix. Returns the merged dict.
    """
    path = Path(evidence_path)
    data = json.loads(path.read_text()) if path.exists() else {}
    for key, value in extract_evidence(log_text).items():
        if value not in (None, "") and not data.get(key):
            data[key] = value
    path.write_text(json.dumps(data, indent=2) + "\n")
    return data


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="cmd", required=True)
    p_parse = sub.add_parser("parse-log", help="parse a job log and print JSON evidence")
    p_parse.add_argument("log", type=Path)
    p_merge = sub.add_parser("merge", help="merge parsed evidence into ios-testflight.json")
    p_merge.add_argument("evidence", type=Path)
    p_merge.add_argument("log", type=Path)
    args = parser.parse_args(argv)

    if args.cmd == "parse-log":
        text = args.log.read_text(errors="replace")
        print(json.dumps(extract_evidence(text), indent=2, sort_keys=True))
        return 0
    if args.cmd == "merge":
        text = args.log.read_text(errors="replace")
        merged = merge_into_evidence(args.evidence, text)
        print(json.dumps({k: merged.get(k) for k in (
            "build", "asc_upload_id", "asc_file_id", "ipa_bytes", "checkout_head")}, indent=2))
        return 0
    return 2  # pragma: no cover


if __name__ == "__main__":
    sys.exit(main())
