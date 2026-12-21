"""Exercise the mock's linked-task progress on an Inbox item (#25267, MOCK_INBOX_TASK_PROGRESS): the first item
carries one confirmed linked task in the state the switch names, /mock/reset keeps it, and without the switch no item
has one."""
import json
import os
from pathlib import Path
import socket
import subprocess
import tempfile
import time
import unittest
from urllib.error import URLError
from urllib.request import ProxyHandler, build_opener
import mock_process

# The mock is on loopback: a proxy from the environment must not get in the way.
urlopen = build_opener(ProxyHandler({})).open


class TaskProgressMockTests(unittest.TestCase):
    mode = "waiting_on_you"

    @classmethod
    def setUpClass(cls):
        with socket.socket() as sock:
            sock.bind(("127.0.0.1", 0))
            port = sock.getsockname()[1]
        cls.base = f"http://127.0.0.1:{port}"
        cls.log = tempfile.TemporaryFile()
        env = dict(os.environ, PORT=str(port))
        env.pop("MOCK_INBOX_TASK_PROGRESS", None)
        if cls.mode:
            env["MOCK_INBOX_TASK_PROGRESS"] = cls.mode
        cls.process = subprocess.Popen(["python3", "-I", str(Path(__file__).with_name("mock_hub.py"))],
                                       env=env, stdout=cls.log, stderr=cls.log)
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

    def linked(self):
        return [(x["id"], t) for x in self.get("/api/v1/inbox")["items"] for t in x.get("linked_tasks") or []]


class WaitingOnYou(TaskProgressMockTests):
    def test_the_first_item_carries_one_confirmed_task_in_that_state(self):
        items = self.get("/api/v1/inbox")["items"]
        linked = self.linked()
        self.assertEqual(len(linked), 1)
        item, task = linked[0]
        self.assertEqual(item, items[0]["id"])
        self.assertEqual(self.get("/mock/inbox_task_progress"), {"state": "waiting_on_you", "item": item})
        self.assertEqual((task["link_state"], task["progress_state"]), ("confirmed", "waiting_on_you"))
        for key in ("id", "title", "phase", "via", "following", "progress_summary", "progress_at"):
            self.assertIn(key, task)

    def test_a_reset_keeps_it(self):
        self.get("/mock/reset")
        self.assertEqual([t["progress_state"] for _, t in self.linked()], ["waiting_on_you"])


class Off(TaskProgressMockTests):
    mode = ""

    def test_no_item_has_a_linked_task(self):
        self.assertEqual(self.linked(), [])


del TaskProgressMockTests

if __name__ == "__main__":
    unittest.main()
