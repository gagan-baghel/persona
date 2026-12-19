"""MOCK_WEEKLY_REVIEW serves the spec's review with its meeting booked (#19127): Call me now sets its call ringing and
refuses a second, /mock/weekly_review sets the call, and the settings carry call."""
import unittest

from test_meeting_attendance_mock import Hub, start


class WeeklyReviewMockTests(Hub, unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.base, stop = start({"MOCK_WEEKLY_REVIEW": "1"})
        cls.addClassCleanup(stop)

    def test_review_meeting_and_call(self):
        status, out = self.call("GET", "/api/v1/weekly-reviews")
        self.assertEqual(status, 200, out)
        rid = out["reviews"][0]["id"]
        status, review = self.call("GET", "/api/v1/weekly-reviews/" + rid)
        self.assertEqual(review["meeting"]["state"], "booked")
        self.assertGreater(len(review["pages"]), 1)
        status, out = self.call("POST", "/api/v1/weekly-reviews/%s/meeting" % rid, {"choice": "call"})
        self.assertEqual((status, out["meeting"]["call"]), (200, "ringing"))
        status, _ = self.call("POST", "/api/v1/weekly-reviews/%s/meeting" % rid, {"choice": "call"})
        self.assertEqual(status, 409)
        status, out = self.call("GET", "/mock/weekly_review?call=missed")
        self.assertEqual(out["meeting"]["call"], "missed")
        status, settings = self.call("GET", "/api/v1/weekly-review/settings")
        self.assertEqual(settings["call"], "ring")
        status, settings = self.call("PUT", "/api/v1/weekly-review/settings", {**settings, "call": "notify"})
        self.assertEqual(settings["call"], "notify")


if __name__ == "__main__":
    unittest.main()
