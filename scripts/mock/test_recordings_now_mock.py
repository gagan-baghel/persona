"""GET /api/v1/recordings?now=1 lists the meetings recorded now (#21156): MOCK_RECORDING_NOW's phone meeting and a meeting
just uploaded, not one that ended nor a note; the reconciliation list is unchanged without now=1."""
from datetime import datetime, timedelta, timezone
import unittest
import uuid

from test_meeting_attendance_mock import Hub, start


class RecordingsNowMockTests(Hub, unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.base, stop = start({"MOCK_RECORDINGS_DOWN": "0", "MOCK_RECORDING_NOW": "Weekly product sync"})
        cls.addClassCleanup(stop)

    def put(self, rid, **fields):
        body = {"revision": 1, "kind": "meeting", "started_at": (datetime.now(timezone.utc) - timedelta(minutes=5)).isoformat(),
                "device": "computer", "language": "en", "segments": [], "complete": False, **fields}
        status, out = self.call("PUT", "/api/v1/recordings/" + rid, body)
        self.assertEqual(status, 200, out)

    def test_lists_meetings_recording_now(self):
        live, ended, note = str(uuid.uuid4()), str(uuid.uuid4()), str(uuid.uuid4())
        self.put(live, title="Design review")
        self.put(ended, complete=True, ended_at=datetime.now(timezone.utc).isoformat())
        self.put(note, kind="note")
        status, out = self.call("GET", "/api/v1/recordings?now=1")
        self.assertEqual(status, 200, out)
        rows = {r["name"]: r for r in out["now"]}
        self.assertEqual(rows["Weekly product sync"]["device"], "phone")
        self.assertEqual(rows["Design review"]["device"], "computer")
        ids = {r["id"] for r in out["now"]}
        self.assertNotIn(ended, ids)
        self.assertNotIn(note, ids)
        self.assertNotIn("recordings", out)
        status, all_ = self.call("GET", "/api/v1/recordings")
        self.assertEqual(status, 200)
        self.assertIn("recordings", all_)
        self.assertNotIn("now", all_)


if __name__ == "__main__":
    unittest.main()
