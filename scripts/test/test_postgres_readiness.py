"""Host-side Postgres readiness regression tests."""
import importlib.util
from pathlib import Path
import socket
import struct
import sys
import tempfile
import threading
import unittest
from unittest.mock import patch

SPEC = importlib.util.spec_from_file_location("ci_postgres", Path(__file__).resolve().parents[1] / "ci/postgres.py")
pg = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(pg)
sys.path.insert(0, str(Path(__file__).resolve().parent))
import file_modes  # noqa: E402


class ReadinessTests(unittest.TestCase):
    def test_port_discovery_once_with_generous_timeout(self):
        with patch.object(pg.subprocess, "check_output", return_value="127.0.0.1:43210\n[::]:43210\n") as run:
            self.assertEqual(pg.mapped_port("fixture"), 43210)
            run.assert_called_once_with(["docker", "port", "fixture", "5432/tcp"], text=True, timeout=30)

    def test_no_loopback_mapping(self):
        with patch.object(pg.subprocess, "check_output", return_value="0.0.0.0:43210\n"):
            with self.assertRaises(ValueError):
                pg.mapped_port("fixture")

    def check_server(self, response, ready):
        with socket.socket() as listener:
            listener.bind(("127.0.0.1", 0))
            listener.listen()
            listener.settimeout(3)
            requests = []

            def serve():
                with listener.accept()[0] as conn:
                    conn.settimeout(3)
                    length = struct.unpack("!I", pg.receive(conn, 4))[0]
                    requests.append(pg.receive(conn, length - 4))
                    for byte in response:
                        conn.sendall(bytes([byte]))
            worker = threading.Thread(target=serve)
            worker.start()
            try:
                self.assertEqual(pg.probe(listener.getsockname()[1], 2), ready)
            finally:
                worker.join(4)
            self.assertFalse(worker.is_alive())
            self.assertEqual(requests, [struct.pack("!I", 196608) + b"user\0persona\0database\0persona_test\0\0"])

    def test_fragmented_authentication(self):
        self.check_server(b"R" + struct.pack("!II", 23, 10), True)

    def test_startup_error_is_not_ready(self):
        self.check_server(b"E" + struct.pack("!I", 4), False)

    def test_retry_connection_errors_and_rejects(self):
        with patch.object(pg, "probe", side_effect=[ConnectionRefusedError(), False, True]) as probe, patch.object(pg.time, "sleep"):
            pg.wait_ready(1234)
            self.assertEqual(probe.call_count, 3)

    def test_timeout(self):
        with patch.object(pg, "probe", return_value=False), patch.object(pg.time, "monotonic", side_effect=[0, 0, 0, 1, 2]), patch.object(pg.time, "sleep"):
            with self.assertRaisesRegex(TimeoutError, "host TCP"):
                pg.wait_ready(1234, timeout=1)

    def test_fixture_output_and_permissions(self):
        with tempfile.TemporaryDirectory() as tmp, patch.object(pg, "mapped_port", return_value=1234), patch.object(pg, "wait_ready") as wait:
            path = Path(tmp) / "database.json"
            pg.main(["fixture", str(path)])
            wait.assert_called_once_with(1234)
            file_modes.assert_mode(self, path, 0o600)
            self.assertEqual(pg.json.loads(path.read_text())["database_url"], "postgres://persona:ci-only@127.0.0.1:1234/persona?sslmode=disable")


if __name__ == "__main__":
    unittest.main()
