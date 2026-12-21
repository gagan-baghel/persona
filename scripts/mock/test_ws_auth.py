"""The mock hub answers the web's WebSocket sign-in as the hub does (#27877, ws_auth.py): it names `persona` when the
upgrade offers it and never the `persona-auth.` credential, and it reads the token from that credential."""
import base64
import json
from email.message import Message
import os
from pathlib import Path
import socket
import subprocess
import sys
import tempfile
import time
import unittest
from urllib.error import URLError
from urllib.request import urlopen

sys.path.insert(0, str(Path(__file__).resolve().parent))
import sync_case  # noqa: E402
import ws_auth  # noqa: E402
import mock_process  # noqa: E402


def headers(*values):
    msg = Message()
    for value in values:
        msg["Sec-WebSocket-Protocol"] = value
    return msg


def credential(token):
    return ws_auth.AUTH_PREFIX + base64.urlsafe_b64encode(token.encode()).decode().rstrip("=")


class Handler:
    def __init__(self, msg, path="/api/v1/ws"):
        self.headers, self.path, self.sent = msg, path, []

    def send_header(self, name, value):
        self.sent.append((name, value))


class ParseTests(unittest.TestCase):
    def test_reads_the_token_from_the_credential_in_one_header_or_several(self):
        self.assertEqual(ws_auth.token(headers("persona, " + credential("mock-ipad"))), "mock-ipad")
        self.assertEqual(ws_auth.token(headers("persona", credential("mock?>~"))), "mock?>~")  # base64url: - for +
        self.assertEqual(ws_auth.token(headers("persona")), "")
        self.assertEqual(ws_auth.token(headers()), "")
        self.assertEqual(ws_auth.token(headers("persona, persona-auth.%%%")), "")

    def test_answers_persona_only_when_offered_and_never_the_credential(self):
        offered = Handler(headers("persona, " + credential("mock")))
        ws_auth.answer(offered)
        self.assertEqual(offered.sent, [("Sec-WebSocket-Protocol", "persona")])
        for msg in (headers(), headers("binary")):
            plain = Handler(msg)
            ws_auth.answer(plain)
            self.assertEqual(plain.sent, [])

    def test_a_case_reads_the_device_token_from_the_credential(self):
        self.assertEqual(sync_case.token_of(Handler(headers("persona, " + credential("mock-ipad")))), "mock-ipad")
        self.assertEqual(sync_case.token_of(Handler(headers(), "/api/v1/ws?token=mock-mac")), "mock-mac")


class HandshakeTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        with socket.socket() as sock:
            sock.bind(("127.0.0.1", 0))
            cls.port = sock.getsockname()[1]
        cls.log = tempfile.TemporaryFile()
        cls.process = subprocess.Popen(["python3", "-I", str(Path(__file__).with_name("mock_hub.py"))],
                                       env=dict(os.environ, PORT=str(cls.port)), stdout=cls.log, stderr=cls.log)
        cls.addClassCleanup(cls.stop)
        deadline = time.monotonic() + 60
        while time.monotonic() < deadline:
            if cls.process.poll() is not None:
                raise RuntimeError("mock hub exited before startup")
            try:
                with urlopen(f"http://127.0.0.1:{cls.port}/api/v1/health", timeout=1):
                    return
            except (URLError, TimeoutError, ConnectionError):
                time.sleep(0.1)
        raise RuntimeError("mock hub startup timed out")

    @classmethod
    def stop(cls):
        mock_process.stop(cls.process)
        cls.log.close()

    def upgrade(self, protocols=None):
        """The status line and headers of the answer to a /api/v1/ws upgrade offering `protocols`."""
        conn = socket.create_connection(("127.0.0.1", self.port), timeout=5)
        self.addCleanup(conn.close)
        reader = conn.makefile("rb")
        self.addCleanup(reader.close)
        offer = f"Sec-WebSocket-Protocol: {protocols}\r\n" if protocols else ""
        conn.sendall((f"GET /api/v1/ws HTTP/1.1\r\nHost: 127.0.0.1\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n"
                      f"Sec-WebSocket-Key: {base64.b64encode(os.urandom(16)).decode()}\r\nSec-WebSocket-Version: 13\r\n"
                      f"{offer}\r\n").encode())
        lines = []
        while (line := reader.readline()) not in (b"\r\n", b""):
            lines.append(line.decode().strip())
        return lines

    def test_the_web_sign_in_gets_persona_back_and_not_its_credential(self):
        lines = self.upgrade("persona, " + credential("mock"))
        self.assertIn("101", lines[0])
        self.assertIn("Sec-WebSocket-Protocol: persona", lines)
        self.assertFalse([line for line in lines if ws_auth.AUTH_PREFIX in line], lines)

    def test_an_upgrade_without_subprotocols_gets_none(self):
        lines = self.upgrade()
        self.assertIn("101", lines[0])
        self.assertFalse([line for line in lines if line.lower().startswith("sec-websocket-protocol")], lines)


class PairTokenGateTests(unittest.TestCase):
    """The desktop smoke runs the mock with MOCK_PAIR_TOKEN; the pre-handler token_refused gate must accept the
    persona-auth subprotocol credential too (#28192). Before the fix the upgrade was 401'd before the WS handler."""

    PAIR = "jp_ws_gate_test_pair"

    @classmethod
    def setUpClass(cls):
        with socket.socket() as sock:
            sock.bind(("127.0.0.1", 0))
            cls.port = sock.getsockname()[1]
        cls.log = tempfile.TemporaryFile()
        env = dict(os.environ, PORT=str(cls.port), MOCK_PAIR_TOKEN=cls.PAIR, MOCK_PAIR_GRACE="60")
        cls.process = subprocess.Popen(["python3", "-I", str(Path(__file__).with_name("mock_hub.py"))],
                                       env=env, stdout=cls.log, stderr=cls.log)
        cls.addClassCleanup(cls.stop)
        deadline = time.monotonic() + 60
        while time.monotonic() < deadline:
            if cls.process.poll() is not None:
                raise RuntimeError("mock hub exited before startup")
            try:
                with urlopen(f"http://127.0.0.1:{cls.port}/api/v1/health", timeout=1):
                    return
            except (URLError, TimeoutError, ConnectionError):
                time.sleep(0.1)
        raise RuntimeError("mock hub startup timed out")

    @classmethod
    def stop(cls):
        mock_process.stop(cls.process)
        cls.log.close()

    def upgrade(self, protocols, path="/api/v1/ws"):
        conn = socket.create_connection(("127.0.0.1", self.port), timeout=5)
        self.addCleanup(conn.close)
        reader = conn.makefile("rb")
        self.addCleanup(reader.close)
        conn.sendall((f"GET {path} HTTP/1.1\r\nHost: 127.0.0.1\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n"
                      f"Sec-WebSocket-Key: {base64.b64encode(os.urandom(16)).decode()}\r\nSec-WebSocket-Version: 13\r\n"
                      f"Sec-WebSocket-Protocol: {protocols}\r\n\r\n").encode())
        lines = []
        while (line := reader.readline()) not in (b"\r\n", b""):
            lines.append(line.decode().strip())
        return lines

    def test_the_pair_token_in_the_subprotocol_passes_the_gate_and_upgrades(self):
        lines = self.upgrade("persona, " + credential(self.PAIR))
        self.assertIn("101", lines[0], lines)
        self.assertIn("Sec-WebSocket-Protocol: persona", lines)

    def test_an_upgrade_without_any_credential_is_still_refused(self):
        lines = self.upgrade("persona")
        self.assertIn("401", lines[0], lines)

    def test_the_query_token_keeps_working_as_before(self):
        # Legacy fixture sockets still authenticate via ?token=; the gate must not regress that path.
        conn = socket.create_connection(("127.0.0.1", self.port), timeout=5)
        self.addCleanup(conn.close)
        reader = conn.makefile("rb")
        self.addCleanup(reader.close)
        conn.sendall((f"GET /api/v1/ws?token={self.PAIR} HTTP/1.1\r\nHost: 127.0.0.1\r\nUpgrade: websocket\r\n"
                      "Connection: Upgrade\r\n"
                      f"Sec-WebSocket-Key: {base64.b64encode(os.urandom(16)).decode()}\r\nSec-WebSocket-Version: 13\r\n\r\n").encode())
        lines = []
        while (line := reader.readline()) not in (b"\r\n", b""):
            lines.append(line.decode().strip())
        self.assertIn("101", lines[0], lines)


class RefusedBodyKeepAliveTests(unittest.TestCase):
    """A 401 from the pre-handler gate must not leave a POST body on the wire and desync the next keep-alive request
    (#28495: the Windows hub-prefix-parent smoke glued the anonymous browser-login start body to the next GET)."""

    PAIR = "jp_keepalive_body_test_pair"

    @classmethod
    def setUpClass(cls):
        with socket.socket() as sock:
            sock.bind(("127.0.0.1", 0))
            cls.port = sock.getsockname()[1]
        cls.log = tempfile.TemporaryFile()
        env = dict(os.environ, PORT=str(cls.port), MOCK_PAIR_TOKEN=cls.PAIR, MOCK_PAIR_GRACE="60")
        cls.process = subprocess.Popen(["python3", "-I", str(Path(__file__).with_name("mock_hub.py"))],
                                       env=env, stdout=cls.log, stderr=cls.log)
        cls.addClassCleanup(cls.stop)
        deadline = time.monotonic() + 60
        while time.monotonic() < deadline:
            if cls.process.poll() is not None:
                raise RuntimeError("mock hub exited before startup")
            try:
                with urlopen(f"http://127.0.0.1:{cls.port}/api/v1/health", timeout=1):
                    return
            except (URLError, TimeoutError, ConnectionError):
                time.sleep(0.1)
        raise RuntimeError("mock hub startup timed out")

    @classmethod
    def stop(cls):
        mock_process.stop(cls.process)
        cls.log.close()

    def _read_response(self, reader):
        status = reader.readline().decode().strip()
        length = 0
        while (line := reader.readline()) not in (b"\r\n", b""):
            if line.lower().startswith(b"content-length:"):
                length = int(line.split(b":", 1)[1].strip())
        body = reader.read(length) if length else b""
        return status, body

    def test_refused_body_post_does_not_desync_the_next_request(self):
        body = json.dumps({"name": "Web (Chrome · Windows · Dec 10)"}, ensure_ascii=False).encode("utf-8")
        conn = socket.create_connection(("127.0.0.1", self.port), timeout=5)
        self.addCleanup(conn.close)
        reader = conn.makefile("rb")
        self.addCleanup(reader.close)
        # The anonymous browser-login start carries no Authorization and a UTF-8 name with multibyte separators.
        conn.sendall(
            b"POST /api/v1/auth/browser-login/start HTTP/1.1\r\nHost: 127.0.0.1\r\n"
            b"Content-Type: application/json\r\n" + f"Content-Length: {len(body)}\r\n".encode() +
            b"Connection: keep-alive\r\n\r\n" + body)
        status1, resp1 = self._read_response(reader)
        self.assertIn("401", status1, status1)
        # A valid GET on the SAME connection must parse as a fresh request, not as the glued body.
        conn.sendall(
            f"GET /api/v1/machines HTTP/1.1\r\nHost: 127.0.0.1\r\nAuthorization: Bearer {self.PAIR}\r\n"
            "Connection: close\r\n\r\n".encode())
        status2, resp2 = self._read_response(reader)
        self.assertIn("200", status2, f"second response was {status2}: {resp2[:200]!r}")
        self.assertIn(b"machines", resp2)
        self.assertNotIn(b"Bad request syntax", resp2)


if __name__ == "__main__":
    unittest.main()
