"""mock_hub.py's MOCK_CODE_INTEL answers the code-intel App API: the status, the five questions from the made-up
repository, the refusals (invalid, forbidden, unavailable, stale) and /mock/code-intel's switches, each change
announced as code_intelligence_changed. Run: python3 -m unittest scripts/mock/test_code_intel_mock.py (or from
scripts/mock)."""
import json
import os
import sys
import unittest

os.environ["MOCK_CODE_INTEL"] = "1"
os.environ["MOCK_CODE_INTEL_LATENCY"] = "0"
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import code_intel_mock as m  # noqa: E402


class Fake:
    """The part of mock_hub.py's handler route() uses."""

    def __init__(self):
        self.json, self.status = None, None

    def send_json(self, obj, status=200):
        self.json, self.status = obj, status


class CodeIntelMock(unittest.TestCase):
    def setUp(self):
        self.sent = []
        m.STATE.update(available=True, warming=False, stale=False, no_server=False, latency=0)

    def ask(self, method, path, body=None, q=None):
        h = Fake()
        raw = json.dumps(body).encode() if body is not None else b""
        self.assertTrue(m.route(h, method, path, q or {}, raw, self.sent.append), path)
        return h

    def test_features(self):
        self.assertEqual(m.features(["a"]), ["a", "code_intelligence"])

    def test_status(self):
        h = self.ask("GET", "/api/v1/machines/m1/code-intel/status")
        self.assertTrue(h.json["available"])
        self.assertEqual(h.json["capabilities"], m.CAPABILITIES)
        m.STATE["available"] = False
        h = self.ask("GET", "/api/v1/machines/m1/code-intel/status")
        self.assertEqual(h.json, {"available": False, "reason": "no_provider"})

    def test_questions(self):
        at = {"path": "/src/demo/main.go", "line": 1, "col": 6, "revision": "1-2"}
        h = self.ask("POST", "/api/v1/machines/m1/code-intel/definition", at)
        self.assertEqual(h.status, 200)
        self.assertEqual(h.json["locations"][0]["rel"], "server.go")
        h = self.ask("POST", "/api/v1/machines/m1/code-intel/references", at)
        self.assertEqual(len(h.json["locations"]), 2)
        h = self.ask("POST", "/api/v1/machines/m1/code-intel/hover", at)
        self.assertTrue(h.json["markdown"])
        h = self.ask("POST", "/api/v1/machines/m1/code-intel/symbols", {"path": "/src/demo/server.go"})
        self.assertEqual(h.json["symbols"][2]["depth"], 1)
        h = self.ask("POST", "/api/v1/machines/m1/code-intel/definition", dict(at, line=3))
        self.assertNotIn("repo", h.json["locations"][0])  # the toolchain's file is outside every repository

    def test_refusals(self):
        h = self.ask("POST", "/api/v1/machines/m1/code-intel/definition", {"path": "main.go", "line": 1, "col": 1})
        self.assertEqual((h.status, h.json["code"]), (400, "invalid"))
        h = self.ask("POST", "/api/v1/machines/m1/code-intel/definition", {"path": "/a.go", "line": 1, "col": 0})
        self.assertEqual((h.status, h.json["code"]), (400, "invalid"))
        h = self.ask("POST", "/api/v1/machines/m1/code-intel/hover", {"path": "/etc/passwd", "line": 1, "col": 1})
        self.assertEqual((h.status, h.json["code"]), (403, "code_intel_forbidden"))
        m.STATE["available"] = False
        h = self.ask("POST", "/api/v1/machines/m1/code-intel/hover", {"path": "/src/a.go", "line": 1, "col": 1})
        self.assertEqual((h.status, h.json["code"]), (404, "code_intel_unavailable"))

    def test_switches(self):
        h = self.ask("GET", "/mock/code-intel", q={"stale": ["1"]})
        self.assertTrue(h.json["stale"])
        self.assertEqual(self.sent, [{"type": "code_intelligence_changed"}])
        h = self.ask("POST", "/api/v1/machines/m1/code-intel/definition", {"path": "/src/a.go", "line": 1, "col": 1, "revision": "x"})
        self.assertEqual((h.status, h.json["code"], h.json["revision"]), (409, "code_intel_stale", m.REVISION_NOW))
        self.ask("GET", "/mock/code-intel", q={"stale": ["0"], "warming": ["1"]})
        h = self.ask("POST", "/api/v1/machines/m1/code-intel/references", {"path": "/src/a.go", "line": 1, "col": 1})
        self.assertEqual(h.json, {"locations": [], "warming": True})
        self.ask("GET", "/mock/code-intel", q={"warming": ["0"], "no_server": ["1"]})
        h = self.ask("POST", "/api/v1/machines/m1/code-intel/symbols", {"path": "/src/a.go"})
        self.assertEqual(h.json, {"symbols": [], "no_server": "go"})

    def test_other_routes_pass(self):
        self.assertFalse(m.route(Fake(), "GET", "/api/v1/machines/m1/files", {}, b"", self.sent.append))


if __name__ == "__main__":
    unittest.main()
