"""The mock hub's online meetings (meetings_mock.py): the feature and routes only with MOCK_MEETINGS; 14 days of
meetings by default with the series and the one going on; bookings of one meeting and of a series, marked on the meetings
with their overlaps; skip and cancel; a join that is in the meeting, waits (read again, started, stopped) or fails in the
request's language with the hub's retryable and action; a booked join already waiting; the calendar grant; and the
refusals' typed bodies."""
import unittest
from datetime import datetime, timedelta

from test_meeting_attendance_mock import Hub, start


class MeetingsMockTests(Hub, unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.base, stop = start({"MOCK_MEETINGS": "1", "MOCK_RECORDINGS_DOWN": "0"})
        cls.addClassCleanup(stop)

    def setUp(self):
        self.call("GET", "/mock/reset")

    def mode(self, query):
        status, out = self.call("GET", "/mock/meetings?" + query)
        self.assertEqual(status, 200, out)
        return out

    def upcoming(self, query="days=14"):
        status, out = self.call("GET", "/api/v1/meetings/upcoming?" + query)
        self.assertEqual(status, 200, out)
        return out

    def test_feature_and_two_weeks(self):
        self.assertIn("meetings_join", self.call("GET", "/api/v1/health")[1].get("features", []))
        out = self.upcoming()
        self.assertEqual(out["providers"], [{"provider": "feishu", "calendar": "ready"}])
        events = out["events"]
        self.assertTrue(events[0]["in_progress"])
        self.assertGreaterEqual(len({e["start"][:10] for e in events}), 10)
        self.assertTrue(any(e.get("repeating") for e in events))
        until = datetime.fromisoformat(out["until"].replace("Z", "+00:00"))
        self.assertGreater(until - datetime.now().astimezone(), timedelta(days=13))
        later = self.upcoming("days=14&from=" + out["until"])
        self.assertTrue(all(e["end"] > out["until"] for e in later["events"]))
        self.mode("feature=0")
        self.assertNotIn("meetings_join", self.call("GET", "/api/v1/health")[1].get("features", []))

    def test_book_once_and_series_marked_with_overlaps(self):
        events = self.upcoming()["events"]
        demo = next(e for e in events if e["event_id"] == "vendor_demo_0")
        review = next(e for e in events if e.get("repeating") and e["title"] == "Design review" and not e.get("in_progress"))
        status, series = self.call("POST", "/api/v1/meetings/bookings", {"provider": "feishu", "event_id": review["event_id"], "repeat": "series"})
        self.assertEqual((status, series["repeat"], series["source"]), (200, "series", "owner"))
        self.assertEqual(series["next"]["event_id"], review["event_id"])
        marked = {e["event_id"]: e for e in self.upcoming()["events"]}
        self.assertTrue(all(e.get("booking_id") == series["id"] and e.get("booking_repeat") == "series"
                            for e in marked.values() if e["title"] == "Design review"))
        self.assertEqual(marked["vendor_demo_0"].get("overlaps"), [series["id"]])
        self.assertFalse(marked["vendor_demo_0"].get("overlap_first"))
        status, once = self.call("POST", "/api/v1/meetings/bookings", {"provider": "feishu", "event_id": demo["event_id"]})
        self.assertEqual(once["overlaps"], [series["id"]])
        again = self.call("POST", "/api/v1/meetings/bookings", {"provider": "feishu", "event_id": demo["event_id"]})[1]
        self.assertEqual(again["id"], once["id"])
        self.assertEqual(len(self.call("GET", "/api/v1/meetings/bookings")[1]["bookings"]), 2)
        status, out = self.call("POST", "/api/v1/meetings/bookings", {"provider": "feishu", "event_id": demo["event_id"], "repeat": "series"})
        self.assertEqual((status, out["code"]), (400, "invalid_request"))

    def test_skip_and_cancel(self):
        self.mode("bookings=series")
        booking = self.call("GET", "/api/v1/meetings/bookings")[1]["bookings"][0]
        first = booking["next"]["event_id"]
        skipped = self.call("POST", "/api/v1/meetings/bookings/%s/skip" % booking["id"], {})[1]
        self.assertNotEqual(skipped["next"]["event_id"], first)
        self.assertNotIn("booking_id", next(e for e in self.upcoming()["events"] if e["event_id"] == first))
        status, out = self.call("DELETE", "/api/v1/meetings/bookings/" + booking["id"] + "?repeat=once")
        self.assertEqual((status, out["code"]), (409, "booking_changed"))
        status, out = self.call("DELETE", "/api/v1/meetings/bookings/" + booking["id"])
        self.assertEqual((status, out["code"]), (400, "invalid_request"))
        left = self.call("DELETE", "/api/v1/meetings/bookings/" + booking["id"] + "?repeat=series")[1]
        self.assertEqual(left, {"bookings": []})
        status, out = self.call("DELETE", "/api/v1/meetings/bookings/" + booking["id"] + "?repeat=series")
        self.assertEqual((status, out["code"]), (404, "not_found"))

    def test_typed_meeting(self):
        when = (datetime.now().astimezone() + timedelta(days=1)).isoformat()
        status, out = self.call("POST", "/api/v1/meetings/bookings", {"input": "https://meetings.example.com/j/123456789", "start": when})
        self.assertEqual((status, out["meeting_display"]), (200, "123 456 789"))
        status, out = self.call("POST", "/api/v1/meetings/bookings", {"input": "nothing", "start": when})
        self.assertEqual((status, out["code"]), (400, "invalid_request"))
        status, out = self.call("POST", "/api/v1/meetings/join", {"input": "nothing"})
        self.assertEqual((status, out["code"]), (400, "invalid_request"))
        self.assertTrue(out["error"].strip())

    def test_a_booked_join_already_waiting(self):
        self.mode("bookings=elsewhere")
        booking = self.call("GET", "/api/v1/meetings/bookings")[1]["bookings"][0]
        self.assertEqual((booking["meeting_display"], booking["next"]["join_state"]), ("912 345 678", "waiting"))

    def test_join_joined_waiting_and_failed(self):
        live = self.upcoming()["events"][0]
        out = self.call("POST", "/api/v1/meetings/join", {"provider": "feishu", "event_id": live["event_id"]})[1]
        self.assertEqual(out["state"], "joined")
        now = self.call("GET", "/api/v1/recordings?now=1")[1]["now"]
        self.assertIn(out["recording_id"], [r["id"] for r in now])
        self.mode("join=waiting")
        wait = self.call("POST", "/api/v1/meetings/join", {"input": "123 456 789"})[1]
        self.assertEqual((wait["state"], wait["reason"]), ("waiting", "not_started"))
        self.assertEqual(self.call("GET", "/api/v1/meetings/joins/" + wait["join_id"])[1]["state"], "waiting")
        self.mode("start=1")
        self.assertEqual(self.call("GET", "/api/v1/meetings/joins/" + wait["join_id"])[1]["state"], "joined")
        other = self.call("POST", "/api/v1/meetings/join", {"input": "123456789"})[1]
        self.assertEqual(self.call("DELETE", "/api/v1/meetings/joins/" + other["join_id"])[1]["state"], "cancelled")
        self.mode("cancel=late")
        late = self.call("POST", "/api/v1/meetings/join", {"input": "123456789"})[1]
        out = self.call("DELETE", "/api/v1/meetings/joins/" + late["join_id"])[1]
        self.assertEqual(out["state"], "joined")
        self.assertTrue(out["recording_id"])
        self.mode("join=passcode")
        failed = self.call("POST", "/api/v1/meetings/join", {"input": "123456789"})[1]
        self.assertEqual((failed["state"], failed["retryable"], failed["action"]), ("failed", True, "passcode"))
        self.assertEqual(self.call("POST", "/api/v1/meetings/join", {"input": "123456789", "passcode": "2468"})[1]["state"], "joined")
        self.mode("join=failed&reason=no_permission")
        failed = self.call("POST", "/api/v1/meetings/join", {"input": "123456789"}, headers={"Accept-Language": "zh-CN"})[1]
        self.assertEqual(failed["action"], "provider_settings")
        self.assertRegex(failed["message"], r"[一-鿿]")

    def test_grant_and_refusals(self):
        self.mode("calendar=needs_grant&grant_after=0")
        self.assertEqual(self.upcoming()["providers"], [{"provider": "feishu", "calendar": "needs_grant"}])
        link = self.call("POST", "/api/v1/meetings/calendar-grant", {"provider": "feishu"})[1]["link"]
        self.assertTrue(link.startswith("https://"))
        self.assertEqual(self.upcoming()["providers"][0]["calendar"], "ready")
        self.mode("calendar=grant_pending&grant_after=60")
        self.assertEqual(self.upcoming()["providers"][0]["grant_link"], link)
        for calendar, status, code in (("off", 409, "meetings_off"), ("forbidden", 403, "forbidden"), ("failed", 502, "calendar_failed")):
            self.mode("calendar=" + calendar)
            got, out = self.call("GET", "/api/v1/meetings/upcoming")
            self.assertEqual((got, out["code"]), (status, code))
            self.assertTrue(out["error"].strip())
        status, out = self.call("GET", "/api/v1/meetings/joins/unknown")
        self.assertEqual((status, out["code"]), (404, "not_found"))


if __name__ == "__main__":
    unittest.main()
