"""Today's tokens on the fake hub (#23628, scripts/mock/usage_today_mock.py): the days' today, the hours' today and the
pace's today are one sum, as a hub's three answers are; the hour under way counts in part; MOCK_PACE=none drops the pace;
MOCK_USAGE_HOUR puts the hours' times on this machine's clock, so a client's now lands at that hour's half past."""
import time
import unittest

from test_machine_alerts_mock import call, start, stop


def total(row):
    return row["in"] + row["cache_write"] + row["cache_read"] + row["out"]


def today_three(base):
    """(days' today, the hours' today added up, the pace's today or None, the hours answer)."""
    _, days = call(base, "/api/v1/usage/days?days=7")
    _, hours = call(base, "/api/v1/usage/hours?days=7")
    days, hours = days["usage"], hours["usage"]
    last = hours["hours"][-1]
    today = [h for h in hours["hours"] if h["date"] == last["date"]]
    pace = hours.get("pace")
    return total(days["days"][-1]), sum(total(h) for h in today), pace and pace["today"], hours


class UsageTodayAtAFixedHourTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.process, cls.log, cls.base = start({"MOCK_BUSY_TODAY": "1", "MOCK_USAGE_HOUR": "15"})
        cls.addClassCleanup(stop, cls.process, cls.log)

    def test_the_three_todays_are_one_sum(self):
        days, hours, pace, _ = today_three(self.base)
        self.assertGreater(days, 0)
        self.assertEqual(days, hours)
        self.assertEqual(hours, pace)

    def test_the_hour_under_way_counts_in_part(self):
        # the same 15:00 hour, whole once it is over: at half past 16 on a second mock
        process, log, later = start({"MOCK_BUSY_TODAY": "1", "MOCK_USAGE_HOUR": "16"})
        self.addCleanup(stop, process, log)
        _, _, _, now = today_three(self.base)
        _, _, _, after = today_three(later)
        half = now["hours"][-1]
        whole = next(h for h in after["hours"] if (h["date"], h["hour"]) == (half["date"], 15))
        self.assertEqual(half["hour"], 15)
        self.assertGreater(total(whole), 0)
        self.assertAlmostEqual(total(half) / total(whole), 0.5, delta=0.01)

    def test_now_falls_at_half_past_by_this_clock(self):
        _, _, _, answer = today_three(self.base)
        last = answer["hours"][-1]
        # what the Resources curve does: its last hour's start against this device's clock
        now_hour = min(last["hour"] + 1, last["hour"] + max(0, time.time() - last["t"]) / 3600)
        self.assertAlmostEqual(now_hour, 15.5, delta=0.05)
        starts = [h["t"] for h in answer["hours"]]
        self.assertEqual([b - a for a, b in zip(starts, starts[1:])], [3600] * (len(starts) - 1))


class UsageTodayWithoutPaceTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.process, cls.log, cls.base = start({"MOCK_BUSY_TODAY": "1", "MOCK_USAGE_HOUR": "15", "MOCK_PACE": "none"})
        cls.addClassCleanup(stop, cls.process, cls.log)

    def test_no_pace_and_the_days_still_agree_with_the_hours(self):
        days, hours, pace, _ = today_three(self.base)
        self.assertIsNone(pace)
        self.assertEqual(days, hours)


class UsageTodayOnTheClockTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.process, cls.log, cls.base = start({"MOCK_BUSY_TODAY": "1"})
        cls.addClassCleanup(stop, cls.process, cls.log)

    def test_the_three_todays_are_one_sum_now_too(self):
        days, hours, pace, answer = today_three(self.base)
        self.assertEqual(hours, pace)  # one answer, one now
        # the days are read a moment before: the hour under way has grown by that moment's share of it
        self.assertLessEqual(abs(days - hours), max(1, hours // 100))
        self.assertLessEqual(answer["hours"][-1]["t"], time.time())


if __name__ == "__main__":
    unittest.main()
