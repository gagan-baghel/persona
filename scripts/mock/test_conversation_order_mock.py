#!/usr/bin/env python3
"""The conversation order mock (scripts/mock/conversation_order_mock.py, #23285): GET names the order only when there is
one, PUT keeps it as the hub normalizes it and refuses an invalid id, `[]` is activity time, another manager has none,
=old answers without it and =fail refuses the write.

    python3 scripts/mock/test_conversation_order_mock.py
"""
import importlib
import json
import os
from pathlib import Path
import sys
import unittest
from unittest.mock import patch

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import mock_domains  # noqa: E402


class Handler:
    def __init__(self, path):
        self.path, self.sent = path, []

    def send_json(self, obj, status=200, headers=None):
        self.sent.append((status, obj))


def mount(mode, other_manager=False):
    """The domain on a made-up hub whose own PUT is not reached (a hand-on is reported as None)."""
    namespace = {
        "assistant_state": lambda space="", archived=False: {"machine_id": "box", "launcher": "claude", "cwd": "", "conversations": []},
        "assistant_for_manager": lambda _h: ({}, 200) if other_manager else None,
    }
    registry = mock_domains.Registry(namespace)
    with patch.dict(os.environ, {"MOCK_CONVERSATION_ORDER": mode}):
        module = importlib.reload(importlib.import_module("conversation_order_mock"))
        module.register(mock_domains.Domain(registry, "conversation_order_mock"))

    def put(body):
        h = Handler("/api/v1/assistant")
        if not registry.http(h, "PUT", "/api/v1/assistant", json.dumps(body).encode()):
            return None
        return h.sent.pop()

    return namespace, put, module


class ConversationOrderMockTests(unittest.TestCase):
    def test_a_write_is_kept_as_the_hub_keeps_it(self):
        hub, put, module = mount("1")
        self.assertNotIn("conversation_order", hub["assistant_state"]())
        status, answer = put({"conversation_order": [" b ", "a", "b", ""]})
        self.assertEqual((status, answer["conversation_order"]), (200, ["b", "a"]))
        self.assertEqual(hub["assistant_state"]()["conversation_order"], ["b", "a"])
        self.assertNotIn("conversation_order", hub["assistant_state"]("health"))
        status, answer = put({"conversation_order": ["a", "bad id"]})
        self.assertEqual(status, 400)
        self.assertEqual(module.STATE["order"], ["b", "a"])
        status, answer = put({"conversation_order": []})
        self.assertEqual(status, 200)
        self.assertNotIn("conversation_order", answer)  # empty: left out, as the hub does
        self.assertIsNone(put({"recent_task_chats": True}))  # another field: the hub's own PUT

    def test_a_seeded_order_and_the_old_and_failing_hubs(self):
        hub, put, _ = mount("c,a")
        self.assertEqual(hub["assistant_state"]()["conversation_order"], ["c", "a"])
        hub, put, _ = mount("old")
        self.assertIsNone(put({"conversation_order": ["a"]}))  # the hub's own PUT, which answers without it
        self.assertNotIn("conversation_order", hub["assistant_state"]())
        _, put, module = mount("fail")
        status, _ = put({"conversation_order": ["a"]})
        self.assertEqual((status, module.STATE["writes"]), (500, 1))

    def test_another_manager_has_no_order(self):
        _, put, module = mount("1", other_manager=True)
        self.assertIsNone(put({"conversation_order": ["a"]}))
        self.assertEqual(module.STATE["order"], [])


if __name__ == "__main__":
    unittest.main()
