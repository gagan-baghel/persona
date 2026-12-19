"""Unit tests for shared web E2E helpers without requiring a live browser."""
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import io
import json
from pathlib import Path
import sys
import threading
import unittest
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parent))
import web_e2e_common  # noqa: E402


class _Handler(BaseHTTPRequestHandler):
    def do_GET(self):
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.end_headers()
        self.wfile.write(json.dumps({"auth": self.headers.get("Authorization"), "path": self.path}).encode())

    def do_POST(self):
        length = int(self.headers.get("Content-Length") or 0)
        raw = self.rfile.read(length) if length else b"{}"
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.end_headers()
        self.wfile.write(json.dumps({"echo": json.loads(raw), "auth": self.headers.get("Authorization")}).encode())

    def log_message(self, format, *args):  # noqa: A002
        pass


class WebE2ECommonTests(unittest.TestCase):
    def test_ok_prints_expected_prefix(self):
        buf = io.StringIO()
        with patch("sys.stdout", buf):
            web_e2e_common.ok("checked")
        self.assertEqual(buf.getvalue(), "ok  checked\n")

    def test_until_returns_truthy_and_times_out_cleanly(self):
        attempts = [0]

        def probe():
            attempts[0] += 1
            return "ready" if attempts[0] >= 2 else None

        self.assertEqual(web_e2e_common.until(probe, "probe", seconds=1, interval=0.01), "ready")
        with self.assertRaises(AssertionError) as ctx:
            web_e2e_common.until(lambda: False, "never", seconds=0.03, interval=0.01)
        self.assertIn("timed out: never", str(ctx.exception))

    def test_call_and_hub_json_roundtrip(self):
        srv = ThreadingHTTPServer(("127.0.0.1", 0), _Handler)
        thread = threading.Thread(target=srv.serve_forever, daemon=True)
        thread.start()
        try:
            base = f"http://127.0.0.1:{srv.server_port}"
            self.assertEqual(web_e2e_common.hub_json(base, "/ping"), {"auth": None, "path": "/ping"})
            got = web_e2e_common.call(base, "tok-1", "POST", "/items", {"x": 2})
            self.assertEqual(got, {"echo": {"x": 2}, "auth": "Bearer tok-1"})
        finally:
            srv.shutdown()
            srv.server_close()

    def test_fresh_sets_token_and_theme_init_script(self):
        calls = []

        class FakeContext:
            def add_init_script(self, script):
                calls.append(("init", script))

            def new_page(self):
                return FakePage()

        class FakePage:
            def set_default_timeout(self, ms):
                calls.append(("timeout", ms))

        class FakeBrowser:
            def new_context(self, **kwargs):
                calls.append(("context", kwargs))
                return FakeContext()

        _, _ = web_e2e_common.fresh(FakeBrowser(), "secret", {"width": 1280, "height": 800}, scheme="dark")
        self.assertEqual(calls[0][0], "context")
        self.assertEqual(calls[0][1]["color_scheme"], "dark")
        self.assertIn("persona.token", calls[1][1])
        self.assertIn("dark", calls[1][1])
        self.assertEqual(calls[2], ("timeout", 10000))


if __name__ == "__main__":
    unittest.main()
