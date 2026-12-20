"""Tests for ios_upload_evidence.py: box-drawing ASC table parsing and the
10-character checkout prefix seen in GitHub job logs (#34601)."""
import json
import sys
import tempfile
import unittest
from pathlib import Path

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))

import ios_upload_evidence as ev  # noqa: E402

UPLOAD_ID = "bd64389a-351a-4b2d-a51b-5d38fafa916d"
FILE_ID = "05f97d38-5786-4eb5-a770-189c8114e62f"
SHA10 = "e1cd65d602"

# Real captured shape (timestamps + UTF-8 box borders), ids replaced by the
# canonical fixture values but otherwise structurally identical to the
# v0.21.0-beta.1 job 153412059404 log line.
TABLE_LOG = (
    "2026-12-16T16:48:06.4982000Z entitlements ok: 6 bundles in Persona.ipa\n"
    "2026-12-16T16:48:12.6670520Z Uploading Persona.ipa (221651789 bytes) to App Store Connect...\n"
    "2026-12-16T16:48:17.9033250Z Upload committed in App Store Connect.\n"
    "2026-12-16T16:48:17.9040970Z │              Upload ID               │               File ID                │  File Name  │ File Size │ Uploaded │\n"
    "2026-12-16T16:48:17.9043750Z │ "
    f"{UPLOAD_ID} │ {FILE_ID} │ Persona.ipa │ 221651789 │ true     │\n"
    f"2026-12-16T12:22:53.2090130Z HEAD is now at {SHA10} fix(agyplan): extract ExitPlanMode (#33610)\n"
)

# Some ASC/table renderers emit ASCII pipes instead of box drawing.
ASCII_PIPE_LOG = (
    f"| {UPLOAD_ID} | {FILE_ID} | Persona.ipa | 221,651,789 | true |\n"
    "HEAD is now at e1cd65d602b0d1cb03bcb1d017100a0f004fd014 some full sha context\n"
)

JSON_ERROR_BODY = '{"message":"Bad credentials","documentation_url":"https://docs.github.com"}\n'


class UploadTableTests(unittest.TestCase):
    def test_box_drawing_row_yields_upload_file_ids_and_size(self):
        parsed = ev.parse_upload_table(TABLE_LOG)
        self.assertEqual(parsed["asc_upload_id"], UPLOAD_ID)
        self.assertEqual(parsed["asc_file_id"], FILE_ID)
        self.assertEqual(parsed["ipa_bytes"], 221651789)

    def test_ascii_pipe_row_and_comma_size(self):
        parsed = ev.parse_upload_table(ASCII_PIPE_LOG)
        self.assertEqual(parsed["asc_upload_id"], UPLOAD_ID)
        self.assertEqual(parsed["asc_file_id"], FILE_ID)
        self.assertEqual(parsed["ipa_bytes"], 221651789)

    def test_timestamp_prefix_is_stripped(self):
        # The ids must not include the leading timestamp or frame bytes.
        parsed = ev.parse_upload_table(TABLE_LOG)
        for value in (parsed["asc_upload_id"], parsed["asc_file_id"]):
            self.assertNotIn("T", value)
            self.assertNotIn("│", value)
            self.assertRegex(value, ev.UUID_PATTERN)

    def test_missing_row_returns_empty(self):
        self.assertEqual(ev.parse_upload_table("nothing useful here\n"), {})
        self.assertEqual(ev.parse_upload_table(JSON_ERROR_BODY), {})

    def test_row_with_single_uuid_does_not_fabricate_ids(self):
        log = "│ 05f97d38-5786-4eb5-a770-189c8114e62f │ Persona.ipa │ 123 │\n"
        self.assertEqual(ev.parse_upload_table(log), {})


class CheckoutTests(unittest.TestCase):
    def test_ten_char_prefix(self):
        self.assertEqual(ev.parse_checkout_head(TABLE_LOG), SHA10)

    def test_full_sha_accepted(self):
        self.assertEqual(
            ev.parse_checkout_head(ASCII_PIPE_LOG),
            "e1cd65d602b0d1cb03bcb1d017100a0f004fd014",
        )

    def test_no_checkout_line(self):
        self.assertIsNone(ev.parse_checkout_head(JSON_ERROR_BODY))


class ExtractAndMergeTests(unittest.TestCase):
    def test_extract_aggregates_all_fields(self):
        data = ev.extract_evidence(TABLE_LOG)
        self.assertEqual(data["asc_upload_id"], UPLOAD_ID)
        self.assertEqual(data["asc_file_id"], FILE_ID)
        self.assertEqual(data["ipa_bytes"], 221651789)
        self.assertEqual(data["checkout_head"], SHA10)

    def test_uploading_line_supplies_size_without_table(self):
        data = ev.extract_evidence("Uploading Persona.ipa (199999999 bytes) ...\n")
        self.assertEqual(data["ipa_bytes"], 199999999)

    def test_merge_preserves_authoritative_values_and_fills_ids(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "ios-testflight.json"
            path.write_text(json.dumps({
                "platform": "ios", "build": "202612042243",
                "source_ref": "e1cd65d602b0d1cb03bcb1d017100a0f004fd014",
                "processing_state": "VALID",
            }))
            merged = ev.merge_into_evidence(path, TABLE_LOG)
            self.assertEqual(merged["build"], "202612042243")
            self.assertEqual(merged["asc_file_id"], FILE_ID)
            self.assertEqual(merged["checkout_head"], SHA10)
            on_disk = json.loads(path.read_text())
            self.assertEqual(on_disk["asc_upload_id"], UPLOAD_ID)
            # A later merge must not overwrite an already recorded id.
            merged2 = ev.merge_into_evidence(path, ASCII_PIPE_LOG)
            self.assertEqual(merged2["asc_file_id"], FILE_ID)

    def test_merge_with_unusable_log_is_a_noop_not_a_failure(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "ios-testflight.json"
            path.write_text(json.dumps({"build": "202612042243"}))
            merged = ev.merge_into_evidence(path, JSON_ERROR_BODY)
            self.assertEqual(merged, {"build": "202612042243"})


if __name__ == "__main__":
    unittest.main()
