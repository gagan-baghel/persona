"""The mock hub's Feishu meeting join (lark_meeting_join_mock.py): the feature and routes only with
MOCK_LARK_MEETING_JOIN; the calendar's states and the grant; a join that is in the meeting (its recording lists as
recorded now by the "lark" device), waits (read again, started, cancelled through the recording stop), or fails in the
request's language with the hub's retryable and action; the refusals' typed bodies; and the number checked as the hub
checks it."""
import time
import unittest

from test_meeting_attendance_mock import Hub, start


class LarkMeetingJoinMockTests(Hub, unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.base, stop = start({"MOCK_LARK_MEETING_JOIN": "1", "MOCK_RECORDINGS_DOWN": "0"})
        cls.addClassCleanup(stop)

    def setUp(self):
        self.call("GET", "/mock/reset")

    def mode(self, query):
        status, out = self.call("GET", "/mock/lark-meeting-join?" + query)
        self.assertEqual(status, 200, out)
        return out

    def test_feature_and_calendar(self):
        status, health = self.call("GET", "/api/v1/health")
        self.assertEqual(status, 200)
        self.assertIn("lark_meeting_join", health.get("features", []))
        status, out = self.call("GET", "/api/v1/meetings/lark/upcoming")
        self.assertEqual((status, out["calendar"]), (200, "ready"))
        self.assertTrue(out["events"][0]["in_progress"])
        self.assertLessEqual(len(out["events"]), 5)
        self.mode("calendar=failed")
        self.assertEqual(self.call("GET", "/api/v1/meetings/lark/upcoming")[1]["code"], "lark_calendar_failed")
        self.mode("calendar=off")
        self.assertEqual(self.call("GET", "/api/v1/meetings/lark/upcoming")[0], 409)
        self.mode("calendar=needs_grant&grant_after=0")
        self.assertEqual(self.call("GET", "/api/v1/meetings/lark/upcoming")[1], {"calendar": "needs_grant", "events": []})
        status, grant = self.call("POST", "/api/v1/meetings/lark/calendar-grant", {})
        self.assertTrue(grant["link"].startswith("https://"))
        self.assertEqual(self.call("GET", "/api/v1/meetings/lark/upcoming")[1]["calendar"], "ready")
        self.mode("feature=0")
        self.assertNotIn("lark_meeting_join", self.call("GET", "/api/v1/health")[1].get("features", []))

    def test_grant_pending_and_unavailable(self):
        self.mode("calendar=needs_grant&grant_after=60")
        link = self.call("POST", "/api/v1/meetings/lark/calendar-grant", {})[1]["link"]
        self.assertEqual(self.call("GET", "/api/v1/meetings/lark/upcoming")[1],
                         {"calendar": "needs_grant", "events": [], "grant_pending": True, "grant_link": link})
        self.assertEqual(self.call("POST", "/api/v1/meetings/lark/calendar-grant", {})[1]["link"], link)
        self.mode("calendar=grant_pending&grant_after=60")
        pending = self.call("GET", "/api/v1/meetings/lark/upcoming")[1]
        self.assertTrue(pending["grant_pending"])
        self.assertEqual(pending["grant_link"], link)
        self.mode("calendar=grant_unavailable")
        self.assertNotIn("grant_pending", self.call("GET", "/api/v1/meetings/lark/upcoming")[1])
        self.assertNotIn("grant_link", self.call("GET", "/api/v1/meetings/lark/upcoming")[1])
        status, out = self.call("POST", "/api/v1/meetings/lark/calendar-grant", {})
        self.assertEqual((status, out["code"]), (503, "lark_calendar_grant_unavailable"))
        self.assertTrue(out["error"])

    def test_refusals_have_the_hubs_body(self):
        for calendar, status, code in (("off", 409, "lark_meeting_join_off"), ("forbidden", 403, "forbidden"),
                                       ("failed", 502, "lark_calendar_failed")):
            self.mode("calendar=" + calendar)
            got, out = self.call("GET", "/api/v1/meetings/lark/upcoming")
            self.assertEqual((got, out["code"]), (status, code))
            self.assertTrue(out["error"].strip())
        self.mode("join=forbidden")
        self.assertEqual(self.call("POST", "/api/v1/meetings/lark/join", {"meeting_no": "123456789"})[1]["code"], "forbidden")
        status, out = self.call("GET", "/api/v1/meetings/lark/join/unknown-id")
        self.assertEqual((status, out["code"]), (404, "join_not_found"))
        status, out = self.call("POST", "/api/v1/meetings/lark/join", {"meeting_no": "123456789", "password": "x" * 65})
        self.assertEqual((status, out["code"]), (400, "invalid_meeting_no"))

    def test_joined_lists_the_bots_recording(self):
        status, out = self.call("POST", "/api/v1/meetings/lark/join", {"meeting_no": "https://vc.feishu.cn/j/123456789"})
        self.assertEqual((status, out["state"]), (200, "joined"))
        now = self.call("GET", "/api/v1/recordings?now=1")[1]["now"]
        self.assertEqual([r["device"] for r in now if r["id"] == out["recording_id"]], ["lark"])
        self.assertEqual(self.mode("")["asked"], [{"meeting_no": "https://vc.feishu.cn/j/123456789"}])

    def test_waiting_then_started_or_cancelled(self):
        self.mode("join=waiting")
        out = self.call("POST", "/api/v1/meetings/lark/join", {"meeting_no": "123 456 789"})[1]
        self.assertEqual((out["state"], out["reason"]), ("waiting", "not_started"))
        self.assertNotIn("retryable", out)
        self.assertNotIn("action", out)
        rid = out["recording_id"]
        self.assertEqual(self.call("GET", "/api/v1/meetings/lark/join/" + rid)[1]["state"], "waiting")
        self.mode("start=1")
        joined = self.call("GET", "/api/v1/meetings/lark/join/" + rid)[1]
        self.assertEqual(joined["state"], "joined")
        self.assertNotEqual(joined["recording_id"], rid)
        other = self.call("POST", "/api/v1/meetings/lark/join", {"meeting_no": "987-654-321"})[1]["recording_id"]
        self.assertEqual(self.call("POST", "/api/v1/recordings/%s/stop" % other, {}), (200, {"state": "ended"}))
        self.assertEqual(self.call("GET", "/api/v1/meetings/lark/join/" + other)[1]["state"], "cancelled")
        self.assertEqual(self.call("GET", "/api/v1/meetings/lark/join/unknown-id")[0], 404)

    def test_failures_and_number(self):
        self.mode("join=failed&reason=agents_not_allowed")
        out = self.call("POST", "/api/v1/meetings/lark/join", {"meeting_no": "123456789"}, {"Accept-Language": "zh-Hans"})[1]
        self.assertEqual((out["state"], out["reason"], out["retryable"], out["action"]), ("failed", "agents_not_allowed", True, "none"))
        self.assertNotIn("recording_id", out)
        self.assertRegex(out["message"], "[\u4e00-\u9fff]")
        for reason, retryable, action in (("no_permission", True, "enable_permissions"), ("meeting_not_found", False, "none"),
                                          ("not_started_timeout", False, "none")):
            self.mode("reason=" + reason)
            out = self.call("POST", "/api/v1/meetings/lark/join", {"meeting_no": "123456789"})[1]
            self.assertEqual((out["retryable"], out["action"]), (retryable, action), reason)
        self.mode("join=password")
        out = self.call("POST", "/api/v1/meetings/lark/join", {"meeting_no": "123456789"})[1]
        self.assertEqual((out["reason"], out["retryable"], out["action"]), ("password_required", True, "password"))
        self.assertEqual(self.call("POST", "/api/v1/meetings/lark/join", {"meeting_no": "123456789", "password": "1"})[1]["reason"], "password_wrong")
        self.assertEqual(self.call("POST", "/api/v1/meetings/lark/join", {"meeting_no": "123456789", "password": "2468"})[1]["state"], "joined")
        status, out = self.call("POST", "/api/v1/meetings/lark/join", {"meeting_no": "12345"})
        self.assertEqual((status, out["code"]), (400, "invalid_meeting_no"))
        self.assertEqual(self.call("GET", "/mock/lark-meeting-join?reason=nope")[0], 400)
        status, out = self.call("POST", "/api/v1/bots/feishu/meetings/configure", {})
        self.assertTrue(out["ok"])
        self.mode("permissions=apply")
        self.assertTrue(self.call("POST", "/api/v1/bots/feishu/meetings/configure", {})[1]["apply_url"].startswith("https://"))


class LarkMeetingJoinOffTests(Hub, unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.base, stop = start({})
        cls.addClassCleanup(stop)

    def test_a_hub_from_before_has_neither_the_feature_nor_the_routes(self):
        self.assertNotIn("lark_meeting_join", self.call("GET", "/api/v1/health")[1].get("features", []))
        status, _ = self.call("GET", "/mock/lark-meeting-join")
        self.assertNotEqual(status, 200)


if __name__ == "__main__":
    unittest.main()
