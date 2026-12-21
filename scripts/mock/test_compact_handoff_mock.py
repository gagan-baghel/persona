"""Exercise the mock's compact to-do handoff (MOCK_COMPACT_HANDOFF): the release-notes Agent's first message carries
the engine-switch block naming a saved handoff, the to-do's handoffs list that record with its summary, budget, models
and source ranges, each range opens to its items through the session items read, and without the switch the hub
answers as before."""
import json
import os
from pathlib import Path
import re
import socket
import subprocess
import tempfile
import time
import unittest
from urllib.error import HTTPError, URLError
from urllib.parse import urlencode
from urllib.request import ProxyHandler, build_opener
import mock_process

# The mock is on loopback: a proxy from the environment must not get in the way.
urlopen = build_opener(ProxyHandler({})).open

RELEASE = "a1f3c2d4-0000-4000-8000-000000000008"  # the release-notes Agent on the MacBook
BLOCK = re.compile(r"<persona-context ([^>]*)>\n(.*?)\n</persona-context>\n\n(.*)", re.S)
ATTR = re.compile(r'(\w+)="([^"]*)"')  # as the apps' ContextRef reads a block's attributes


class CompactHandoffMockTests(unittest.TestCase):
    mode = "1"

    @classmethod
    def setUpClass(cls):
        with socket.socket() as sock:
            sock.bind(("127.0.0.1", 0))
            port = sock.getsockname()[1]
        cls.base = f"http://127.0.0.1:{port}"
        cls.log = tempfile.TemporaryFile()
        cls.process = subprocess.Popen(
            ["python3", "-I", str(Path(__file__).with_name("mock_hub.py"))],
            env=dict(os.environ, PORT=str(port), MOCK_COMPACT_HANDOFF=cls.mode), stdout=cls.log, stderr=cls.log)
        cls.addClassCleanup(cls.stop)
        for _ in range(60):
            if cls.process.poll() is not None:
                raise RuntimeError("mock hub exited before startup")
            try:
                with urlopen(cls.base + "/api/v1/health", timeout=1):
                    return
            except (URLError, TimeoutError):
                time.sleep(0.1)
        raise RuntimeError("mock hub startup timed out")

    @classmethod
    def stop(cls):
        mock_process.stop(cls.process)
        cls.log.close()

    def get(self, path):
        with urlopen(self.base + path, timeout=3) as response:
            return json.load(response)

    def items(self, session, **query):
        path = f"/api/v1/sessions/macbook/{session}/items"
        return self.get(path + ("?" + urlencode(query) if query else ""))["items"]

    def handoff(self):
        """The release-notes Agent's first message split as the apps split it: attributes, the handoff text, the
        message."""
        first = self.items(RELEASE)[0]
        self.assertEqual((first["role"], first["kind"]), ("user", "text"))
        m = BLOCK.fullmatch(first["text"])
        self.assertIsNotNone(m, first["text"])
        return dict(ATTR.findall(m.group(1))), m.group(2), m.group(3)


class WithHandoff(CompactHandoffMockTests):
    def test_the_message_names_the_saved_handoff(self):
        attrs, text, message = self.handoff()
        # what EngineHandoff needs for a compact reference: the engines, handoff_id and todo_id
        self.assertEqual((attrs["kind"], attrs["from"], attrs["to"]), ("engine-switch", "codex", "claude"))
        self.assertTrue(message)
        records = self.get(f"/api/v1/todos/{attrs['todo_id']}/handoffs")["handoffs"]
        record = next(r for r in records if r["id"] == attrs["handoff_id"])
        self.assertEqual((record["target_machine"], record["target_session"]), ("macbook", RELEASE))
        self.assertEqual(record["summary"], text)  # the block holds the saved summary
        self.assertEqual(record["delivery_status"], "accepted")
        self.assertTrue(record["source_model"] and record["target_model"])
        self.assertEqual(record["target_model"], attrs["model"])
        budget = record["budget"]
        self.assertGreater(budget["limit_tokens"], 0)
        self.assertLessEqual(budget["kept_tokens"] + budget["reserved_tokens"], budget["limit_tokens"])
        self.assertEqual(self.get(f"/api/v1/tasks/{attrs['todo_id']}/handoffs")["handoffs"], records)
        # the session's row ends where its transcript does
        row = next(s for s in self.get("/api/v1/sessions")["sessions"] if s["session_id"] == RELEASE)
        self.assertEqual(self.items(RELEASE)[-1]["text"], row["last_text"])

    def test_each_source_range_opens_to_its_items(self):
        attrs, _, _ = self.handoff()
        record = self.get(f"/api/v1/todos/{attrs['todo_id']}/handoffs")["handoffs"][0]
        ranges = record["source_ranges"]
        self.assertGreaterEqual(len(ranges), 2)
        omitted = 0
        for r in ranges:
            # the read CompactHandoffSourceView makes (APIClient.todoHandoffSource), at most 20 items a page
            through = r["from_seq"] + min(19, r["to_seq"] - r["from_seq"])
            got = self.items(r["session_id"], from_seq=r["from_seq"], through_seq=through, lazy_images=1)
            self.assertEqual([x["seq"] for x in got], list(range(r["from_seq"], r["to_seq"] + 1)))
            self.assertEqual(len(got), r["item_count"])
            self.assertTrue(all(x.get("text") or x.get("tool_name") for x in got))  # each shows a line
            omitted += r["item_count"] if r.get("omitted") else 0
        self.assertEqual(omitted, record["budget"]["omitted_items"])

    def test_other_todos_have_none_and_reset_keeps_it(self):
        self.assertEqual(self.get("/api/v1/todos/todo_blog/handoffs"), {"handoffs": []})
        with self.assertRaises(HTTPError) as e:
            self.get("/api/v1/todos/todo_missing/handoffs")
        e.exception.close()
        before = self.items(RELEASE)
        with urlopen(self.base + "/mock/reset", timeout=3):
            pass
        self.assertEqual(self.items(RELEASE), before)
        self.assertEqual(len(self.get("/api/v1/todos/todo_weather/handoffs")["handoffs"]), 1)


class WithoutTheSwitch(CompactHandoffMockTests):
    mode = ""

    def test_the_hub_answers_as_before(self):
        self.assertFalse(any("engine-switch" in (x.get("text") or "") for x in self.items(RELEASE)))
        with self.assertRaises(HTTPError) as e:
            self.get("/api/v1/todos/todo_weather/handoffs")
        self.assertEqual(e.exception.code, 404)
        e.exception.close()


del CompactHandoffMockTests

if __name__ == "__main__":
    unittest.main()
