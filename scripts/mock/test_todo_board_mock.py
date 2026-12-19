"""MOCK_TODO_BOARD (todo_board_mock.py, #19376): GET /api/v1/todos carries the todos_v2 board of the mock's to-dos with
`due`, the open to-dos overdue / due today / later in the assistant's zone by the hub's rules; old leaves `due` out.
Without the switch the list carries no board."""
import socket
import unittest
from datetime import datetime, timezone
from zoneinfo import ZoneInfo

import todo_board_mock as tb
from test_mock_hub_mesh import Mock


def free_port():
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


class DueRulesTests(unittest.TestCase):
    """The rules on fixed rows at a fixed moment, in two zones: the same rows the hub's duegroups test reads."""

    ROWS = [
        {"id": "undated-new"},
        {"id": "day-dec5", "due_date": "2026-12-05"},
        {"id": "day-dec6", "due_date": "2026-12-06"},
        {"id": "at-2200z", "due_at": "2026-12-05T22:00:00Z"},
        {"id": "at-0100z", "due_at": "2026-12-06T01:00:00Z"},
        {"id": "at-1000z", "due_at": "2026-12-05T10:00:00Z"},
        {"id": "day-dec3", "due_date": "2026-12-03"},
        {"id": "closed-dec5", "due_date": "2026-12-05", "done_at": "2026-12-05T08:00:00Z"},
        {"id": "day-dec9", "due_date": "2026-12-09"},
        {"id": "undated-old"},
    ]
    NOW = datetime(2026, 12, 5, 20, 0, tzinfo=timezone.utc)

    def buckets(self, due):
        self.assertEqual([g["key"] for g in due["groups"]], ["overdue", "due_today", "later"])
        for g in due["groups"]:
            self.assertEqual(g["total_count"], len(g["todo_ids"]))
            self.assertEqual(g["visible_count"], len(g["todo_ids"]))
        return {g["key"]: g["todo_ids"] for g in due["groups"]}

    def test_utc(self):
        due = tb.due(self.ROWS, self.NOW, timezone.utc, "UTC")
        self.assertEqual(self.buckets(due), {
            "overdue": ["at-1000z", "day-dec3"],
            "due_today": ["day-dec5", "at-2200z"],
            "later": ["day-dec6", "at-0100z", "day-dec9", "undated-new", "undated-old"],
        })
        self.assertEqual(datetime.fromisoformat(due["next_boundary"]), datetime(2026, 12, 5, 22, 0, tzinfo=timezone.utc))
        self.assertEqual(due["zone"], "UTC")

    def test_shanghai(self):
        due = tb.due(self.ROWS, self.NOW, ZoneInfo("Asia/Shanghai"), "Asia/Shanghai")
        self.assertEqual(self.buckets(due), {
            "overdue": ["day-dec5", "at-1000z", "day-dec3"],
            "due_today": ["day-dec6", "at-2200z", "at-0100z"],
            "later": ["day-dec9", "undated-new", "undated-old"],
        })
        self.assertEqual(due["next_boundary"], "2026-12-06T06:00:00+08:00")


class TodoBoardMockTests(unittest.TestCase):
    def hub(self, **env):
        hub = Mock(free_port(), **env)
        self.addCleanup(hub.stop)
        return hub

    def test_the_board_has_every_open_to_do_in_one_bucket(self):
        hub = self.hub(MOCK_TODO_BOARD="1")
        answer = hub.get("/api/v1/todos")
        board = answer["board"]
        listed = [e["todo_id"] for g in board["status_groups"] for e in g["entries"]]
        self.assertEqual(sorted(listed), sorted(t["id"] for t in answer["todos"]))
        open_ids = [e["todo_id"] for g in board["status_groups"] if g["key"] in tb.OPEN for e in g["entries"]]
        self.assertEqual(board["counts"]["open_total"], len(open_ids))
        bucketed = [tid for g in board["due"]["groups"] for tid in g["todo_ids"]]
        self.assertEqual(sorted(bucketed), sorted(open_ids))
        self.assertEqual(board["due"]["zone"], "Asia/Shanghai")
        by_id = {t["id"]: t for t in answer["todos"]}
        later = next(g for g in board["due"]["groups"] if g["key"] == "later")["todo_ids"]
        undated = [tid for tid in later if not (by_id[tid].get("due_at") or by_id[tid].get("due_date"))]
        self.assertTrue(undated and later[-len(undated):] == undated, "the undated go last in later")

    def test_old_sends_no_due_and_without_the_switch_no_board(self):
        self.assertNotIn("due", self.hub(MOCK_TODO_BOARD="old").get("/api/v1/todos")["board"])
        self.assertNotIn("board", self.hub().get("/api/v1/todos"))


if __name__ == "__main__":
    unittest.main()
