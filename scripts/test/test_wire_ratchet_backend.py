"""Backend seam for the wire types ratchet (issue #23480).

The baseline comparison is pure Python and already takes a counter callable; this suite pins the new JSON
counts-file backend (``--counts-file`` / ``WIRE_COUNTS_FILE``) and backend resolution, so a machine without a Go
build environment can compare a ``wirecount.TestEmit`` artifact without spawning ``go test``. The Go counter itself
and the merge gate are covered by ``scripts/ci/test_wire_types_ratchet.py`` on the Go CI lane.
"""
import contextlib
import io
import json
import os
from pathlib import Path
import sys
import tempfile
import unittest
from unittest import mock

CI_DIR = Path(__file__).resolve().parents[1] / "ci"
sys.path.insert(0, str(CI_DIR))
import wire_types_ratchet as w  # noqa: E402


def counts_document(metrics=None, wide=None):
    return json.dumps({"metrics": metrics or {}, "wide": wide or {}})


class ParseCountsTests(unittest.TestCase):
    def test_accepts_the_testemit_shape_and_filters_empty_maps(self):
        doc = {
            "metrics": {"bare-id": {"Session.MachineID": 1}, "map-any": {}},
            "wide": {"bare-id": {"Session.MachineID": 1, "Helper.ID": 2}, "raw-json": {}},
        }
        parsed = w.parse_counts(json.dumps(doc), "test")
        self.assertEqual({"bare-id": {"Session.MachineID": 1}}, parsed["metrics"])
        self.assertEqual({"bare-id": {"Session.MachineID": 1, "Helper.ID": 2}}, parsed["wide"])

    def test_rejects_bad_json(self):
        with self.assertRaises(w.WireTypesError):
            w.parse_counts("{not json", "x")

    def test_rejects_a_non_object_document(self):
        with self.assertRaises(w.WireTypesError):
            w.parse_counts("[1, 2]", "x")

    def test_rejects_an_unknown_metric(self):
        with self.assertRaises(w.WireTypesError):
            w.parse_counts(counts_document({"not-a-metric": {"A.X": 1}}), "x")

    def test_wide_rejects_a_handler_metric(self):
        # The wide section covers the eleven field metrics only.
        with self.assertRaises(w.WireTypesError):
            w.parse_counts(counts_document(wide={"inline-event": {"some.event": 1}}), "x")

    def test_rejects_invalid_counts(self):
        for bad in (0, -1, "1", True, 1.5):
            with self.subTest(bad=bad):
                with self.assertRaises(w.WireTypesError):
                    w.parse_counts(counts_document({"bare-id": {"A.ID": bad}}), "x")


class CountsFileCounterTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.path = Path(self.temp.name) / "counts.json"

    def test_reads_the_document_for_any_root_argument(self):
        self.path.write_text(counts_document({"bare-id": {"A.ID": 2}}), encoding="utf-8")
        counter = w.counts_file_counter(self.path)
        self.assertEqual({"metrics": {"bare-id": {"A.ID": 2}}, "wide": {}}, counter(Path("/some/server")))

    def test_a_missing_file_is_a_wire_types_error(self):
        counter = w.counts_file_counter(Path(self.temp.name) / "missing.json")
        with self.assertRaises(w.WireTypesError):
            counter(None)


class ResolveCounterTests(unittest.TestCase):
    def test_the_default_backend_is_the_go_counter(self):
        self.assertIs(w.resolve_counter(None, env={}), w.run_counter)
        self.assertIs(w.resolve_counter("", env={}), w.run_counter)

    def test_an_explicit_file_selects_the_file_backend(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "counts.json"
            path.write_text(counts_document({"bare-id": {"Arg.ID": 1}}), encoding="utf-8")
            counter = w.resolve_counter(str(path), env={})
            self.assertEqual({"Arg.ID": 1}, counter(None)["metrics"]["bare-id"])

    def test_the_environment_file_is_used(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "counts.json"
            path.write_text(counts_document({"bare-id": {"Env.ID": 1}}), encoding="utf-8")
            counter = w.resolve_counter(None, env={w.COUNTS_FILE_ENV: str(path)})
            self.assertEqual({"Env.ID": 1}, counter(None)["metrics"]["bare-id"])

    def test_an_explicit_argument_overrides_the_environment(self):
        with tempfile.TemporaryDirectory() as tmp:
            env_path = Path(tmp) / "env.json"
            env_path.write_text(counts_document({"bare-id": {"Env.ID": 1}}), encoding="utf-8")
            arg_path = Path(tmp) / "arg.json"
            arg_path.write_text(counts_document({"bare-id": {"Arg.ID": 1}}), encoding="utf-8")
            counter = w.resolve_counter(str(arg_path), env={w.COUNTS_FILE_ENV: str(env_path)})
            self.assertEqual({"Arg.ID": 1}, counter(None)["metrics"]["bare-id"])


class CliCountsFileTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name) / "repo"
        (self.root / "scripts" / "ci").mkdir(parents=True)
        (self.root / w.BASELINE_REL).write_text(json.dumps({
            "metrics": {"bare-id": {"Session.MachineID": 1}},
            "wide": {"bare-id": {"Session.MachineID": 1}},
        }), encoding="utf-8")
        self.counts = Path(self.temp.name) / "counts.json"
        self._saved_env = dict(os.environ)

    def tearDown(self):
        os.environ.clear()
        os.environ.update(self._saved_env)

    def run_cli(self, *argv, env=None):
        if env is not None:
            os.environ.clear()
            os.environ.update(env)
        out, err = io.StringIO(), io.StringIO()
        with contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
            code = w.main(["--root", str(self.root), *argv])
        return code, out.getvalue(), err.getvalue()

    def test_a_matching_counts_file_passes(self):
        self.counts.write_text(counts_document(
            {"bare-id": {"Session.MachineID": 1}},
            {"bare-id": {"Session.MachineID": 1}}), encoding="utf-8")
        code, out, err = self.run_cli("--counts-file", str(self.counts))
        self.assertEqual(0, code, err)
        self.assertIn("none above the baseline", out)

    def test_a_new_name_in_the_counts_file_fails(self):
        self.counts.write_text(counts_document(
            {"bare-id": {"Session.MachineID": 1, "New.ThingID": 1}},
            {"bare-id": {"Session.MachineID": 1, "New.ThingID": 1}}), encoding="utf-8")
        code, _, err = self.run_cli("--counts-file", str(self.counts))
        self.assertEqual(1, code)
        self.assertIn("New.ThingID (new)", err)

    def test_the_counts_file_path_never_invokes_go(self):
        self.counts.write_text(counts_document(
            {"bare-id": {"Session.MachineID": 1}},
            {"bare-id": {"Session.MachineID": 1}}), encoding="utf-8")
        with mock.patch.object(w, "run_counter", side_effect=AssertionError("the Go backend must not run")):
            code, _, err = self.run_cli("--counts-file", str(self.counts))
        self.assertEqual(0, code, err)

    def test_the_environment_variable_selects_the_counts_file(self):
        self.counts.write_text(counts_document(
            {"bare-id": {"Session.MachineID": 1, "Env.NewID": 1}},
            {"bare-id": {"Session.MachineID": 1, "Env.NewID": 1}}), encoding="utf-8")
        clean_env = {"PATH": self._saved_env.get("PATH", ""), "HOME": self._saved_env.get("HOME", ""),
                     w.COUNTS_FILE_ENV: str(self.counts)}
        code, _, err = self.run_cli(env=clean_env)
        self.assertEqual(1, code)
        self.assertIn("Env.NewID (new)", err)

    def test_print_reports_the_counts_file_totals(self):
        self.counts.write_text(counts_document(
            {"bare-id": {"Session.MachineID": 2}},
            {"bare-id": {"Session.MachineID": 2}}), encoding="utf-8")
        code, out, err = self.run_cli("--print", "--counts-file", str(self.counts))
        self.assertEqual(0, code, err)
        self.assertIn("bare-id 2", out)

    def test_update_lowers_the_baseline_from_the_counts_file(self):
        baseline = self.root / w.BASELINE_REL
        baseline.write_text(json.dumps({
            "metrics": {"bare-id": {"Session.MachineID": 2}},
            "wide": {"bare-id": {"Session.MachineID": 2}},
        }), encoding="utf-8")
        self.counts.write_text(counts_document(
            {"bare-id": {"Session.MachineID": 1}},
            {"bare-id": {"Session.MachineID": 1}}), encoding="utf-8")
        code, out, err = self.run_cli("--update", "--counts-file", str(self.counts))
        self.assertEqual(0, code, err)
        updated = json.loads(baseline.read_text(encoding="utf-8"))
        self.assertEqual({"Session.MachineID": 1}, updated["metrics"]["bare-id"])
        self.assertIn("lowered the baseline", out)


if __name__ == "__main__":
    unittest.main()
