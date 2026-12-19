"""Unit and end-to-end tests for everyday_screens_mock.py: the two #19554 switches moved out of mock_hub.py under the
switch freeze (#12737).

The registry-level tests pin the fixture rows and the INBOX_OFFERS_OLD injection in isolation; the EndToEnd class starts
mock_hub.py with the real DOMAINS list (which now includes this module) and checks the served to-dos and inbox offers,
including /mock/reset and MOCK_INBOX_OFFERS=old.
"""
import json
import os
import socket
import sys
import unittest
from pathlib import Path
from unittest.mock import patch
from urllib.error import HTTPError
from urllib.request import Request, urlopen

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import everyday_screens_mock as e  # noqa: E402
import mock_domains  # noqa: E402
from test_mock_hub_mesh import Mock  # noqa: E402


def free_port():
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


class FakeHub:
    """The hub globals add_follow_todos touches."""

    def __init__(self):
        from datetime import datetime, timezone
        self.NOW = datetime(2026, 12, 1, 12, 0, tzinfo=timezone.utc)
        self.TODOS_INIT = [{"id": "todo_weather", "title": "天气 App 发 1.3 版"}]
        self.TODOS = []

    @staticmethod
    def ago(days=0, minutes=0, hours=0):
        from datetime import timedelta
        return (FakeHub().NOW - timedelta(days=days, minutes=minutes, hours=hours)).isoformat().replace("+00:00", "Z")


class FollowTodosUnitTests(unittest.TestCase):
    def test_eight_rows_match_the_inline_block_shape_and_dates(self):
        hub = FakeHub()
        e.add_follow_todos(hub)
        ids = [t["id"] for t in hub.TODOS_INIT[1:]]
        self.assertEqual(ids, ["tf_old1", "tf_old2", "tf_old3", "tf_mail1", "tf_mail2",
                               "tf_week", "tf_week2", "tf_soon"])
        by_id = {t["id"]: t for t in hub.TODOS_INIT}
        self.assertEqual(by_id["tf_old1"]["due_date"], "2026-11-15")  # 16 days before 2026-12-01
        self.assertEqual(by_id["tf_soon"]["due_date"], "2026-12-03")  # two days after
        self.assertEqual(by_id["tf_mail1"]["project"], "thesis")
        self.assertEqual(by_id["tf_mail2"]["project"], "lab-admin")
        self.assertEqual(by_id["tf_mail1"]["title"], "Outlook 邮件")
        self.assertEqual(by_id["tf_mail2"]["title"], "Outlook 邮件")
        for row in hub.TODOS_INIT[1:]:
            self.assertIsNone(row["done_at"])
            self.assertEqual(row["spaces"], [])
            self.assertEqual(row["agents"], [])
            self.assertTrue(row["created_at"].endswith("Z"))

    def test_register_adds_rows_only_when_the_switch_is_on_and_always_help(self):
        registry = mock_domains.Registry({})
        domain = mock_domains.Domain(registry, "everyday_screens_mock")
        with patch.dict(os.environ, {}, clear=True):
            e.register(domain)
        self.assertEqual(registry.help_lines, list(e.HELP))
        self.assertNotIn("TODOS_INIT", registry.hub._namespace)
        self.assertFalse(registry.hub.INBOX_OFFERS_OLD)

        namespace = {"TODOS_INIT": [], "TODOS": [], "NOW": FakeHub().NOW, "ago": FakeHub.ago}
        registry2 = mock_domains.Registry(namespace)
        domain2 = mock_domains.Domain(registry2, "everyday_screens_mock")
        with patch.dict(os.environ, {"MOCK_TODO_FOLLOW": "1", "MOCK_INBOX_OFFERS": "old"}, clear=True):
            e.register(domain2)
        self.assertEqual(len(namespace["TODOS_INIT"]), 8)
        self.assertTrue(namespace["INBOX_OFFERS_OLD"])


class InboxOffersInjectionTests(unittest.TestCase):
    def test_register_sets_the_old_flag_from_the_environment(self):
        for value, want in (("old", True), ("1", False), ("", False)):
            namespace = {}
            registry = mock_domains.Registry(namespace)
            domain = mock_domains.Domain(registry, "everyday_screens_mock")
            env = {"MOCK_INBOX_OFFERS": value} if value else {}
            with patch.dict(os.environ, env, clear=True):
                e.register(domain)
            self.assertIs(namespace["INBOX_OFFERS_OLD"], want, value)


class EndToEndTests(unittest.TestCase):
    def hub(self, **env):
        hub = Mock(free_port(), **env)
        self.addCleanup(hub.stop)
        return hub

    def call(self, hub, method, path, body=None):
        data = json.dumps(body).encode() if body is not None else None
        request = Request(hub.base + path, method=method, data=data,
                          headers={"Authorization": "Bearer mock", "Content-Type": "application/json"})
        try:
            with urlopen(request, timeout=10) as response:
                return response.status, json.load(response)
        except HTTPError as ex:
            with ex:
                return ex.code, json.loads(ex.read() or b"null")

    def test_follow_switch_serves_the_eight_rows_and_reset_keeps_them(self):
        hub = self.hub(MOCK_TODO_FOLLOW="1")
        todos = hub.get("/api/v1/todos")["todos"]
        follow = {t["id"]: t for t in todos if t["id"].startswith("tf_")}
        self.assertEqual(sorted(follow), sorted(
            ["tf_old1", "tf_old2", "tf_old3", "tf_mail1", "tf_mail2", "tf_week", "tf_week2", "tf_soon"]))
        self.assertEqual(follow["tf_mail1"]["project"], "thesis")
        self.assertEqual(follow["tf_mail2"]["project"], "lab-admin")
        # The default to-dos are still there (the switch extends, it does not replace).
        self.assertIn("todo_weather", {t["id"] for t in todos})
        hub.get("/mock/reset")
        after = {t["id"] for t in hub.get("/api/v1/todos")["todos"] if t["id"].startswith("tf_")}
        self.assertEqual(after, set(follow))

    def test_without_follow_switch_no_follow_rows(self):
        hub = self.hub()
        ids = {t["id"] for t in hub.get("/api/v1/todos")["todos"]}
        self.assertFalse([i for i in ids if i.startswith("tf_")])

    def test_default_inbox_carries_offers_and_handoff(self):
        hub = self.hub()
        listed = hub.get("/api/v1/inbox")["items"]
        item = next(x for x in listed if x.get("mail") or x.get("lark"))
        self.assertIn("can_reply", item)
        self.assertIn("can_draft", item)
        status, page = self.call(hub, "GET", "/api/v1/inbox/%s" % item["id"])
        self.assertEqual(status, 200)
        handoff = page.get("handoff")
        self.assertIsNotNone(handoff, page)
        self.assertEqual([p["id"] for p in handoff["presets"]], ["summarize", "background", "handle"])
        self.assertIsInstance(handoff["targets"], list)
        self.assertGreaterEqual(handoff["more"], 0)

    def test_old_offers_variant_strips_offers_and_handoff(self):
        hub = self.hub(MOCK_INBOX_OFFERS="old")
        listed = hub.get("/api/v1/inbox")["items"]
        item = next(x for x in listed if x.get("mail") or x.get("lark"))
        self.assertNotIn("can_reply", item)
        self.assertNotIn("can_draft", item)
        status, page = self.call(hub, "GET", "/api/v1/inbox/%s" % item["id"])
        self.assertEqual(status, 200)
        self.assertNotIn("handoff", page)
        self.assertNotIn("can_reply", page)

    def test_help_lists_both_switches(self):
        import subprocess
        env = {k: v for k, v in os.environ.items() if not k.startswith("MOCK_")}
        out = subprocess.run([sys.executable, "-I", str(HERE / "mock_hub.py"), "--help"],
                             env=dict(env, PORT=str(free_port())), capture_output=True, text=True,
                             encoding="utf-8", timeout=120).stdout
        self.assertIn("MOCK_TODO_FOLLOW=1", out)
        self.assertIn("MOCK_INBOX_OFFERS=old", out)


if __name__ == "__main__":
    unittest.main()
