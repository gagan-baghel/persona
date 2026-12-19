"""POST /api/v1/recordings/{id}/stop (#22551): a recorder with its audio socket up is told to stop, one that ignores it
is ended by the hub after MOCK_STOP_GRACE, one with no socket at once; a stopped meeting refuses its audio socket and
answers stop on later uploads; only full credentials may stop."""
import time
import unittest
import uuid
from datetime import datetime, timedelta, timezone

from test_meeting_attendance_mock import start
from test_meeting_transcription_mock import Transcription, websocket


class RecordingStopMockTests(Transcription, unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.base, stop = start({"MOCK_EXTENSIONS": "1", "MOCK_STOP_GRACE": "0.3"})
        cls.addClassCleanup(stop)

    def setUp(self):
        self.call("POST", "/mock/meeting_attendance", {"on": True, "kb_read_only": False})
        self.call("POST", "/mock/meeting_conversation", {"on": True, "room": "ok"})
        self.call("POST", "/mock/meeting_live_view", {"on": True})
        self.mode(on=True, ready=True, upstream="ok", fatal="", line_seconds=4, final_seconds=0.1)

    def upload(self, rid, **fields):  # started five minutes ago, so it records now (GET …?now=1)
        time.sleep(0.002)  # each upload's revision (its milliseconds) above the last
        started = (datetime.now(timezone.utc) - timedelta(minutes=5)).strftime("%Y-%m-%dT%H:%M:%SZ")
        return super().upload(rid, **{"started_at": started, **fields})

    def stop(self, rid, status=200, **headers):
        got, out = self.call("POST", f"/api/v1/recordings/{rid}/stop", headers=headers or None)
        self.assertEqual(got, status, out)
        return out

    def now_ids(self):
        return {r["id"] for r in self.call("GET", "/api/v1/recordings?now=1")[1]["now"]}

    def test_a_recorder_is_told_and_ends_itself(self):
        rid = self.recording()
        ws = self.socket(rid)
        self.pcm(ws, 1)
        self.assertEqual(self.stop(rid)["state"], "stopping")
        self.assertIsNotNone(ws("stop"))
        self.end(ws, 1.0)
        status, out = self.upload(rid, transcription="hub", complete=True, ended_at="2026-12-04T10:00:00Z")
        self.assertEqual(status, 200)
        self.assertNotIn("stop", out)
        self.assertEqual(self.stop(rid)["state"], "ended")

    def test_one_that_ignores_it_is_ended_by_the_hub(self):
        rid = self.recording()
        ws = self.socket(rid)
        self.pcm(ws, 1)
        self.assertEqual(self.stop(rid)["state"], "stopping")
        self.assertIsNotNone(ws("stop"))
        time.sleep(0.6)  # MOCK_STOP_GRACE
        self.pcm(ws, 0.2)
        self.assertEqual(ws("error")["code"], "recording_stopped")
        self.assertNotIn(rid, self.now_ids())
        again = websocket(self, f"/api/v1/recordings/{rid}/audio")
        again.send({"type": "start", "at": 0, "timeline": {}})
        self.assertEqual(again("error")["code"], "recording_stopped")
        status, out = self.upload(rid, transcription="hub")
        self.assertEqual((status, out.get("stop")), (200, True))
        self.assertTrue(self.call("GET", "/mock/recordings")[1]["recordings"][rid]["complete"])

    def test_no_socket_ends_at_once(self):
        rid = str(uuid.uuid4())
        self.upload(rid, transcription="device")
        self.assertIn(rid, self.now_ids())
        self.assertEqual(self.stop(rid)["state"], "ended")
        self.assertNotIn(rid, self.now_ids())
        status, out = self.upload(rid, transcription="device")
        self.assertEqual((status, out.get("stop")), (200, True))

    def test_refusals(self):
        rid = self.recording()
        self.stop(rid, 403, **{"X-Mock-Role": "answer"})
        self.stop(rid, 403, **{"X-Mock-Role": "extension"})
        self.assertEqual(self.stop(str(uuid.uuid4()), 404)["code"], "recording_not_found")
        note = str(uuid.uuid4())
        self.upload(note, kind="note")
        self.assertEqual(self.stop(note, 409)["code"], "not_meeting")
        self.assertIn(rid, self.now_ids())

    def test_reminders(self):
        cfg = self.call("GET", "/api/v1/assistant")[1]
        self.assertEqual((cfg["meeting_quiet_minutes"], cfg["meeting_limit_minutes"], cfg["meeting_quiet_auto_end"]), (20, 180, False))
        for body in ({"meeting_quiet_minutes": 4}, {"meeting_limit_minutes": 721}, {"meeting_quiet_auto_end": "yes"}):
            status, out = self.call("PUT", "/api/v1/assistant", body)
            self.assertEqual((status, out.get("code")), (400, "bad_meeting_guard"), body)
        status, _ = self.call("PUT", "/api/v1/assistant", {"meeting_quiet_minutes": 0, "meeting_quiet_auto_end": True})
        self.assertEqual(status, 200)
        cfg = self.call("GET", "/api/v1/assistant")[1]
        self.assertEqual((cfg["meeting_quiet_minutes"], cfg["meeting_quiet_auto_end"]), (0, True))
        self.call("PUT", "/api/v1/assistant", {"meeting_quiet_minutes": 20, "meeting_quiet_auto_end": False})
        rid = self.recording()
        ws = self.socket(rid)
        status, out = self.call("POST", "/mock/meeting_reminder", {"id": rid, "reason": "quiet", "minutes": 20})
        self.assertTrue(out["sent"])
        self.assertEqual(ws("reminder"), {"type": "reminder", "reason": "quiet", "minutes": 20})
        self.assertEqual(self.call("POST", f"/api/v1/recordings/{rid}/keep", {"reason": "quiet"})[1], {"kept": True})
        self.assertEqual(self.call("POST", f"/api/v1/recordings/{rid}/keep", {"reason": "loud"})[0], 400)


if __name__ == "__main__":
    unittest.main()
