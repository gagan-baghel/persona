"""MOCK_MODEL_ROLES moved into scripts/mock/model_roles_mock.py (#30373, #30464) under the switch freeze (#12737).

Pins what the domain registers: the /api/v1/model-roles route (404 off, catalog on), the model_roles feature, the
assistant-state collaboration_roles flag, and the MOCK_TASKS plan/chat fixtures. Run:
python3 scripts/mock/test_model_roles_mock.py
"""
import importlib
import os
import sys
import unittest
from unittest.mock import patch

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import mock_domains  # noqa: E402
import model_roles_mock as mr  # noqa: E402


class Handler:
    def __init__(self, path="/api/v1/model-roles"):
        self.path = path
        self.sent = []

    def send_json(self, obj, status=200, headers=None):
        self.sent.append((status, obj))


def mount(enabled, tasks=False):
    namespace = {
        "ASK1": "main", "REVIEW": "review",
        "MOCK_TASKS": tasks,
        "assistant_state": lambda space="", archived=False: {"machine_id": "server"},
        "TASK_PLANS": {"plan_mock_1": {"tasks": [{"title": "first"}]}},
        "ITEMS": {"main": []},
        "SESSIONS": [{"session_id": "main"}],
        "ago": lambda minutes=0: "ago-%s" % minutes,
        "it": lambda role, kind, ts_min, **kw: {"role": role, "kind": kind, "ts": ts_min, **kw},
        "tool": lambda name, inp, result, ts_min, err=False: [
            {"role": "assistant", "kind": "tool_use", "tool_name": name},
            {"role": "user", "kind": "tool_result", "text": result, "is_error": err},
        ],
    }
    registry = mock_domains.Registry(namespace)
    domain = mock_domains.Domain(registry, "model_roles_mock")
    with patch.dict(os.environ, {"MOCK_MODEL_ROLES": "1"} if enabled else {}, clear=False):
        if not enabled:
            os.environ.pop("MOCK_MODEL_ROLES", None)
        importlib.reload(mr)
        mr.register(domain)
    return registry, namespace


class ModelRolesDomainTests(unittest.TestCase):
    def tearDown(self):
        importlib.reload(mr)

    def test_help_is_always_registered(self):
        registry, _ = mount(False)
        self.assertTrue(any(line.startswith("MOCK_MODEL_ROLES=") for line in registry.help_lines))

    def test_off_route_reproduces_the_builtin_404_and_adds_no_feature(self):
        registry, namespace = mount(False)
        handler = Handler()
        self.assertTrue(registry.http(handler, "GET", "/api/v1/model-roles"))
        self.assertEqual(handler.sent, [(404, {"error": "not found"})])
        self.assertNotIn("model_roles", registry.features([]))
        # The state wrapper and task fixtures are not installed off.
        self.assertEqual(namespace["assistant_state"]("")["machine_id"], "server")
        self.assertNotIn("resolved", namespace["TASK_PLANS"]["plan_mock_1"]["tasks"][0])
        self.assertEqual(namespace["ITEMS"]["main"], [])

    def test_on_serves_the_catalog_and_feature(self):
        registry, _ = mount(True)
        handler = Handler()
        self.assertTrue(registry.http(handler, "GET", "/api/v1/model-roles"))
        status, body = handler.sent[0]
        self.assertEqual(status, 200)
        self.assertEqual(body["revision"], 7)
        self.assertEqual(set(body["roles"]), {"dev", "review", "writing", "supervise"})
        self.assertIn("model_roles", registry.features([]))

    def test_on_flags_collaboration_roles_only_for_the_main_state(self):
        _, namespace = mount(True)
        self.assertTrue(namespace["assistant_state"]("")["collaboration_roles"])
        self.assertNotIn("collaboration_roles", namespace["assistant_state"]("weather"))

    def test_task_fixtures_require_mock_tasks(self):
        _, no_tasks = mount(True, tasks=False)
        self.assertNotIn("resolved", no_tasks["TASK_PLANS"]["plan_mock_1"]["tasks"][0])
        self.assertEqual(no_tasks["ITEMS"]["main"], [])

        _, tasks = mount(True, tasks=True)
        self.assertEqual(tasks["TASK_PLANS"]["plan_mock_1"]["tasks"][0]["resolved"]["preset"], "review")
        names = [i.get("tool_name") for i in tasks["ITEMS"]["main"] if i.get("tool_name")]
        self.assertEqual(names, ["mcp__persona__task_spawn", "mcp__persona__agent_start"])
        session = tasks["SESSIONS"][0]
        self.assertEqual(session["last_text"], "已经交给 Deep review，结果在下面。")
        self.assertEqual(session["rev"], 1)
        # The spawn result keeps the recorded launch display name, as the hub's tool result carries it.
        spawn_result = next(i for i in tasks["ITEMS"]["main"]
                            if i.get("kind") == "tool_result" and "Deep review" in i.get("text", ""))
        self.assertIn("gpt-5.5", spawn_result["text"])


if __name__ == "__main__":
    unittest.main()
