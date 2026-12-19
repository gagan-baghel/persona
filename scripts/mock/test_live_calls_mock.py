"""The calls going on now in the mock hub (#21320): MOCK_LIVE_CALLS's iPhone call in the main conversation, ending it from
here (marked ending, then gone once the phone hung up), and /mock/live_calls putting it back or taking it off."""
import json
import time
import unittest
from urllib.request import Request, urlopen

from test_meeting_attendance_mock import Hub, start


class LiveCallsMockTests(Hub, unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.base, stop = start({"MOCK_LIVE_CALLS": "1"})
        cls.addClassCleanup(stop)

    def setUp(self):
        self.call("GET", "/mock/live_calls?on=1")

    def calls(self):
        status, out = self.call("GET", "/api/v1/assistant/live-calls")
        self.assertEqual(status, 200, out)
        return out["calls"]

    def test_lists_the_phone_call(self):
        [call] = self.calls()
        self.assertEqual(call["device"], {"id": "dev_phone", "name": "iPhone", "kind": "phone"})
        self.assertEqual((call["kind"], call["machine_id"], call["session_id"]), ("voice", "server", "b2e4d6f8-0000-4000-8000-000000000001"))
        self.assertNotIn("here", call)
        self.assertNotIn("ending", call)

    def test_ending_it_marks_it_then_it_is_gone(self):
        [call] = self.calls()
        with urlopen(Request(self.base + "/api/v1/assistant/live-calls/" + call["id"] + "/end", data=b"", method="POST"), timeout=10) as r:
            self.assertEqual(r.status, 204)
        self.assertTrue(self.calls()[0]["ending"])
        deadline = time.monotonic() + 5
        while self.calls() and time.monotonic() < deadline:
            time.sleep(0.1)  # the phone hangs up HANG_UP_AFTER later
        self.assertEqual(self.calls(), [])
        status, out = self.call("POST", "/api/v1/assistant/live-calls/" + call["id"] + "/end", {})
        self.assertEqual((status, out["code"]), (404, "live_call_not_found"))

    def test_off_and_on(self):
        self.assertEqual(self.call("GET", "/mock/live_calls?on=0")[1], {"calls": []})
        self.assertEqual(self.calls(), [])
        self.call("GET", "/mock/live_calls?on=1")
        self.assertEqual(len(self.calls()), 1)


if __name__ == "__main__":
    unittest.main()
