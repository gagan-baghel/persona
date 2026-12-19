"""The mock hub's stored supervision digests (supervision_stored_mock.py, #29529): the hub's delivery of a digest it
stored, one that reads as tasks and one that does not, and a grouped digest, in a Persona conversation other than the main
one only with the switch on.

    python3 -B -m unittest scripts/mock/test_supervision_stored_mock.py
"""
import importlib
import json
import os
import sys
import unittest

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import supervision_stored_mock as m  # noqa: E402

PROVENANCE = '<persona-context kind="message-source" title="">\n'


class Hub:
    ASK3 = "dinner-plan"

    def __init__(self):
        self.ITEMS = {self.ASK3: []}

    def assistant_state(self, space="", archived=False):
        return {"machine_id": "server"}

    def it(self, role, kind, at, **kw):
        return {"role": role, "kind": kind, "at": at, **kw}

    def tool(self, name, inp, result, at):
        return [self.it("assistant", "tool_use", at, tool_name=name, tool_input=inp),
                self.it("user", "tool_result", at, text=result)]


class Domain:
    def __init__(self):
        self.hub = Hub()
        self.helps = []

    def help(self, line):
        self.helps.append(line)


def registered(mode, rounds=None):
    if rounds:
        os.environ["MOCK_SUPERVISION_STORED_ROUND"] = rounds
    if mode is None:
        os.environ.pop("MOCK_SUPERVISION_STORED", None)
    else:
        os.environ["MOCK_SUPERVISION_STORED"] = mode
    try:
        importlib.reload(m)
        d = Domain()
        m.register(d)
        return d
    finally:
        os.environ.pop("MOCK_SUPERVISION_STORED", None)
        os.environ.pop("MOCK_SUPERVISION_STORED_ROUND", None)
        importlib.reload(m)


def summary_of(text):
    return json.loads(text.rsplit("\n", 1)[1])


class SupervisionStoredMockTest(unittest.TestCase):
    def inputs(self):
        return [i for i in registered("1").hub.ITEMS[Hub.ASK3] if i["role"] == "user" and i["kind"] == "text"]

    def test_off_adds_nothing_and_still_helps(self):
        d = registered(None)
        self.assertEqual(d.hub.ITEMS[Hub.ASK3], [])
        self.assertEqual(len(d.helps), 1)
        self.assertTrue(d.helps[0].startswith("MOCK_SUPERVISION_STORED=1"))

    def test_stored_digests_are_what_the_hub_delivers(self):
        readable, unreadable, _ = self.inputs()
        for item in (readable, unreadable):
            text = item["text"]
            self.assertTrue(text.startswith(PROVENANCE))
            self.assertIn('"relay_id":"relay-mock-stored-', text)
            self.assertIn('\n<persona-supervision level="triage" />\n\n{"title":"📋 督办：', text)
            summary = summary_of(text)
            self.assertEqual(summary["source"], "supervision")
            self.assertEqual(summary["expand_event"], {"id": summary["event_id"]})
            self.assertLessEqual(len(summary["excerpt"].encode("utf-8")), m.EXCERPT_BYTES)
            self.assertGreater(len(summary["excerpt"].encode("utf-8")), m.EXCERPT_BYTES - 4)
            self.assertEqual(item["source"], {"kind": "supervision"})
            self.assertEqual(item["injected"]["state"], "supervise")
        self.assertIn("有 2 个要你处理", readable["text"])
        self.assertTrue(summary_of(readable["text"])["excerpt"].startswith("1. 任务「整理发布说明」（todo_task_release，signal=idle+report"))
        self.assertIn("\n2. 任务", m.READABLE)
        self.assertNotIn("\n2. 任务", summary_of(readable["text"])["excerpt"])
        self.assertIn("priority=high", summary_of(unreadable["text"])["excerpt"])

    def test_the_grouped_digest_is_whole(self):
        grouped = self.inputs()[2]["text"]
        self.assertNotIn("event_id", grouped)
        self.assertIn("（todo_task_release，来源对话：", grouped)
        self.assertEqual(grouped.count("\n   - signal="), 2)

    def test_roles_adds_the_same_rounds_and_turns_collaboration_roles_on(self):
        self.assertEqual(len(registered("roles").hub.ITEMS[Hub.ASK3]), len(registered("1").hub.ITEMS[Hub.ASK3]))
        self.assertTrue(registered("roles").hub.assistant_state()["collaboration_roles"])
        self.assertNotIn("collaboration_roles", registered("1").hub.assistant_state())

    def test_a_round_alone(self):
        texts = [i["text"] for i in registered("1", "2").hub.ITEMS[Hub.ASK3] if i["kind"] == "text"]
        self.assertEqual(len(texts), 1)
        self.assertIn("priority=high", texts[0])

    def test_each_round_ends_quietly(self):
        items = registered("1").hub.ITEMS[Hub.ASK3]
        finishes = [i for i in items if i.get("tool_name") == "mcp__persona__supervision_finish"]
        self.assertEqual(len(finishes), 3)
        self.assertTrue(all(f["tool_input"]["visibility"] == "silent" for f in finishes))


if __name__ == "__main__":
    unittest.main()
