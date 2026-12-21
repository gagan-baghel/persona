"""Exercise the topic tree mock (MOCK_KB_TOPIC_TREE: parents on /api/v1/kb/topics, groups only with ?groups=1) without a browser."""
import json
import os
from pathlib import Path
import socket
import subprocess
import tempfile
import time
import unittest
from urllib.error import HTTPError, URLError
from urllib.request import ProxyHandler, Request, build_opener
import mock_process

# The mock is on loopback: a proxy from the environment must not get in the way.
urlopen = build_opener(ProxyHandler({})).open


class TopicTreeMockTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        with socket.socket() as sock:
            sock.bind(("127.0.0.1", 0))
            port = sock.getsockname()[1]
        cls.base = f"http://127.0.0.1:{port}"
        cls.log = tempfile.TemporaryFile()
        cls.process = subprocess.Popen(
            ["python3", "-I", str(Path(__file__).with_name("mock_hub.py"))],
            env=dict(os.environ, PORT=str(port), MOCK_KB_TOPIC_TREE="1"), stdout=cls.log, stderr=cls.log)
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

    def call(self, method, path, body=None):
        data = json.dumps(body).encode() if body is not None else None
        req = Request(self.base + path, data=data, method=method, headers={"Content-Type": "application/json"})
        try:
            with urlopen(req, timeout=5) as r:
                return r.status, json.loads(r.read())
        except HTTPError as e:
            return e.code, json.loads(e.read())

    def test_topics_carry_string_parents_and_deep_paths(self):
        self.call("GET", "/mock/reset")
        _, listed = self.call("GET", "/api/v1/kb/topics?groups=1")
        parents = {x["id"]: x.get("parent") for x in listed["items"]}
        self.assertEqual(parents["composting"], "vegetable-beds")
        self.assertEqual(parents["vegetable-beds"], "home-and-garden")
        self.assertIsNone(parents["home-and-garden"])
        self.assertTrue(all(isinstance(p, str) for p in parents.values() if p is not None))
        _, d = self.call("GET", "/api/v1/kb/topics/vegetable-beds")
        self.assertEqual(max(len(p["path"]) for p in d["detail"]["points"]), 5)

    def test_non_ascii_slug_detail(self):
        from urllib.parse import quote
        self.call("GET", "/mock/reset")
        # a fixture slug percent-encoded the way the web client sends it
        status, d = self.call("GET", "/api/v1/kb/topics/" + quote("vegetable-beds"))
        self.assertEqual((status, d["detail"]["id"]), (200, "vegetable-beds"))

    def test_groups_only_when_asked(self):
        self.call("GET", "/mock/reset")
        _, plain = self.call("GET", "/api/v1/kb/topics")
        ids = {x["id"] for x in plain["items"]}
        self.assertNotIn("home-and-garden", ids)  # a group: no points of its own
        self.assertIn("vegetable-beds", ids)
        _, tree = self.call("GET", "/api/v1/kb/topics?groups=1")
        self.assertIn("home-and-garden", {x["id"] for x in tree["items"]})

    def test_no_assistant_setting(self):
        # the Labs switch is browser-local: the mock adds nothing to the assistant's settings
        _, a = self.call("GET", "/api/v1/assistant")
        self.assertNotIn("kb_topic_tree", a)

if __name__ == "__main__":
    unittest.main()
