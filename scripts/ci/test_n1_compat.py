import sys
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parent))
import n1_compat  # noqa: E402


class ChoosePreviousTests(unittest.TestCase):
    def test_newest_stable_tag_not_at_head(self):
        tags = [("v0.15.0", "head"), ("v0.14.0", "old"), ("v0.13.0", "older")]
        self.assertEqual("v0.14.0", n1_compat.choose_previous(tags, "head"))

    def test_prerelease_tags_are_skipped(self):
        self.assertEqual("v0.13.0", n1_compat.choose_previous([("v0.14.0-beta.1", "x"), ("v0.13.0", "y")], "head"))

    def test_no_previous_release(self):
        self.assertIsNone(n1_compat.choose_previous([("v0.13.0-beta.5", "head")], "head"))


class WireTests(unittest.TestCase):
    def test_release_recorder_compares_typed_frames_and_replays_captures_separately(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            probe = Path("server/internal/compatprobe")
            previous = root / "previous"
            (previous / probe).mkdir(parents=True)
            (root / probe / "testdata").mkdir(parents=True)
            (root / probe / "wire_corpus_test.go").touch()
            frozen = root / probe / "testdata/wire-corpus-v0.16.0.json"
            frozen.write_text('{"nodeproto.handshake":{"version":1},"app.hello":{"protocol":1}}')
            with patch.object(n1_compat, "ROOT", root), patch.object(n1_compat, "go_test") as run:
                recorded = root / "wire.json"
                recorded.write_text('{"nodeproto.handshake":{"version":1}}')
                n1_compat.check_wire("v0.16.0", previous, {})
                run.assert_any_call(previous / "server", "^TestRecordWireCorpus$", {"PERSONA_WIRE_CORPUS_OUT": str(recorded)},
                                    "release wire recorder", "compatprobe")
                run.assert_called_with(root / "server", "^TestWireCorpusReplay$", {}, "wire replay", "compatprobe")
                recorded.write_text('{"nodeproto.handshake":{"version":2}}')
                with self.assertRaisesRegex(n1_compat.Failed, "differ from the frozen corpus"):
                    n1_compat.check_wire("v0.16.0", previous, {})


if __name__ == "__main__":
    unittest.main()
