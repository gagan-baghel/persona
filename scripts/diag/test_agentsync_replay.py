import json
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path


class AgentSyncReplayTests(unittest.TestCase):
    def replay(self, *updates):
        return self.replay_messages(*((time, {"type": "revs", "machine_id": "fixture", "revs": revisions})
                                      for time, revisions in updates))

    def replay_messages(self, *updates):
        return self.replay_bytes("".join(
            json.dumps({"t": time, "msg": message}, ensure_ascii=False) + "\n" for time, message in updates
        ).encode("utf-8"))

    def replay_bytes(self, recording_bytes):
        script = Path(__file__).with_name("agentsync_replay.py")
        with tempfile.TemporaryDirectory() as directory:
            recording = Path(directory) / "push.jsonl"
            recording.write_bytes(recording_bytes)
            return subprocess.run([sys.executable, "-B", str(script), str(recording)], capture_output=True,
                                  text=True, timeout=10)

    def test_bad_recording_reports_physical_line_without_a_partial_summary(self):
        prefix = (
            '{"t":0,"msg":{"type":"hello"}}\n'
            '{"t":1000,"msg":{"type":"revs","machine_id":"fixture","revs":{"a":1}}}\n'
            '{"t":2000,"msg":{"type":"revs","machine_id":"fixture","revs":{"a":2}}}\n'
        )
        for broken in ('{"t":3000,"msg":"fixture-private', 'null', '{"t":"later","msg":{}}',
                       '{"t":3000,"msg":[]}', '{"t":3000,"msg":{"type":"sessions","machine_id":"fixture","sessions":[null]}}',
                       '{"t":3000,"msg":{"type":"revs","machine_id":"fixture","revs":[1]}}'):
            with self.subTest(broken=broken):
                result = self.replay_bytes((prefix + broken).encode("utf-8"))
                self.assertEqual(result.returncode, 1)
                self.assertEqual(result.stdout, "")
                self.assertEqual(result.stderr, "invalid push recording at line 4\n")

        result = self.replay_bytes(prefix.encode("utf-8") + b'{"t":3000,"msg":{"type":"\xff"}}\n')
        self.assertEqual(result.returncode, 1)
        self.assertEqual(result.stdout, "")
        self.assertEqual(result.stderr, "invalid push recording at line 4\n")

    def test_utf8_session_keys_remain_distinct(self):
        result = self.replay((0, {"café": 1, "caffè": 1}), (30000, {"café": 2, "caffè": 2}))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("2 transcript changes over 0.0 min in 2 sessions", result.stdout)

    def test_other_pushes_do_not_need_session_fields(self):
        result = self.replay_messages((0, {"type": "hello"}),
                                      (1000, {"type": "revs", "machine_id": "fixture", "revs": {"a": 1}}),
                                      (2000, {"type": "revs", "machine_id": "fixture", "revs": {"a": 2}}))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("1 transcript changes", result.stdout)

    def test_zero_span_keeps_counts_without_rates(self):
        for initial, changed in [({"a": 1}, {"a": 2}), ({"a": 1, "b": 1}, {"a": 2, "b": 2})]:
            with self.subTest(changes=len(changed)):
                result = self.replay((0, initial), (30000, changed))
                self.assertEqual(result.returncode, 0, result.stderr)
                count = len(changed)
                self.assertEqual(result.stdout, f"{count} transcript changes over 0.0 min in {count} sessions "
                                                f"(0 while working): pulls {count} before, {count} after "
                                                "(per-minute rates unavailable)\n")

    def test_positive_span_keeps_per_minute_rates(self):
        result = self.replay((0, {"a": 1}), (30000, {"a": 2}), (90000, {"a": 3}))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout, "2 transcript changes over 1.0 min in 1 sessions (0 while working): "
                                        "pulls 2.0/min before, 2.0/min after\n")

    def test_no_changes_keeps_existing_error(self):
        result = self.replay((0, {"a": 1}))
        self.assertEqual(result.returncode, 1)
        self.assertEqual(result.stderr, "no transcript changes in the recording\n")

    def test_backwards_timestamp_reports_the_recording_line_without_statistics(self):
        result = self.replay((0, {"a": 1}), (2000, {"a": 2}), (1000, {"a": 3}))
        self.assertEqual(result.returncode, 1)
        self.assertEqual(result.stdout, "")
        self.assertEqual(result.stderr, "invalid push recording at line 3: timestamp moved backwards\n")

    def test_separate_records_can_share_a_timestamp(self):
        result = self.replay((0, {"a": 1}), (1000, {"a": 2}), (1000, {"a": 3}))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("2 transcript changes", result.stdout)
        self.assertIn("pulls 1 before, 1 after", result.stdout)

    def test_working_pacing_uses_state_and_accepts_legacy_status(self):
        for fields, working, after in (({"status": "idle", "state": "working"}, 3, 60),
                                       ({"status": "working", "state": "idle"}, 0, 90),
                                       ({"status": "working"}, 3, 60)):
            with self.subTest(fields=fields):
                result = self.replay_messages(
                    (0, {"type": "sessions", "machine_id": "fixture",
                         "sessions": [{"session_id": "a", "rev": 1, **fields}]}),
                    *((time, {"type": "revs", "machine_id": "fixture", "revs": {"a": rev}})
                      for time, rev in ((1000, 2), (2000, 3), (3000, 4))),
                )
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertIn(f"({working} while working): pulls 90.0/min before, {after:.1f}/min after", result.stdout)

    def test_completion_releases_a_waiting_pull_without_counting_a_change(self):
        def session(rev, state):
            return {"type": "sessions", "machine_id": "fixture", "sessions": [
                {"session_id": "a", "rev": rev, "state": state, "status": state}]}

        result = self.replay_messages((0, session(1, "working")), (1000, session(2, "working")),
                                      (2000, session(3, "working")), (2500, session(3, "idle")),
                                      (3000, session(4, "idle")))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout, "3 transcript changes over 0.0 min in 1 sessions (2 while working): "
                                       "pulls 90.0/min before, 90.0/min after\n")


if __name__ == "__main__":
    unittest.main()
