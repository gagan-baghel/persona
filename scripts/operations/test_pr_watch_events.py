"""Regression tests for GitHub webhook parsing and HTTP framing in pr_watch_events."""
import hashlib
import hmac
import json
from pathlib import Path
import socket
import sys
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parent))
from pr_watch_common import WatchError
import pr_watch_events


SECRET = "s" * 32
SHA = "a" * 40


def sign(body, secret=SECRET):
    return "sha256=" + hmac.new(secret.encode(), body, hashlib.sha256).hexdigest()


def reserve_free_port():
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as probe:
        probe.bind(("127.0.0.1", 0))
        return probe.getsockname()[1]


def raw_post(port, path, body, headers):
    request_lines = [
        f"POST {path} HTTP/1.1",
        f"Host: 127.0.0.1:{port}",
        f"Content-Length: {len(body)}",
        "Connection: close",
    ]
    for key, value in headers.items():
        request_lines.append(f"{key}: {value}")
    payload = ("\r\n".join(request_lines) + "\r\n\r\n").encode("ascii") + body
    chunks = []
    with socket.create_connection(("127.0.0.1", port), timeout=5) as conn:
        conn.sendall(payload)
        while True:
            chunk = conn.recv(65536)
            if not chunk:
                break
            chunks.append(chunk)
    return b"".join(chunks)


def parse_http_response(raw):
    head, sep, body = raw.partition(b"\r\n\r\n")
    if not sep:
        raise AssertionError(f"missing HTTP header terminator in response: {raw!r}")
    lines = head.decode("iso-8859-1").split("\r\n")
    status_code = int(lines[0].split(" ", 2)[1])
    headers = {}
    for line in lines[1:]:
        name, _, value = line.partition(":")
        headers[name.strip().lower()] = value.strip()
    return status_code, headers, body


class ParsePullRequestTests(unittest.TestCase):
    def test_non_dict_repository_raises_watch_error(self):
        for bad_repo in (None, "example/one", ["example/one"], 123):
            body = json.dumps({
                "action": "opened",
                "repository": bad_repo,
                "pull_request": {"number": 7, "head": {"sha": SHA}},
            }).encode()
            with self.subTest(repository=bad_repo), self.assertRaises(WatchError):
                pr_watch_events.parse_pull_request(body, sign(body), "pull_request", SECRET, {"example/one"})

    def test_non_dict_head_raises_watch_error(self):
        for bad_head in (None, SHA, [SHA], 123):
            body = json.dumps({
                "action": "opened",
                "repository": {"full_name": "example/one"},
                "pull_request": {"number": 7, "head": bad_head},
            }).encode()
            with self.subTest(head=bad_head), self.assertRaises(WatchError):
                pr_watch_events.parse_pull_request(body, sign(body), "pull_request", SECRET, {"example/one"})


class EventsHttpTests(unittest.TestCase):
    def start_events(self):
        enqueued = []
        logs = []
        last_error = None
        for _ in range(5):
            port = reserve_free_port()
            events = pr_watch_events.Events(
                SECRET,
                port,
                {"example/one"},
                lambda repo, number, head, source: enqueued.append((repo, number, head, source)),
                logs.append,
            )
            try:
                events.start()
            except OSError as error:
                last_error = error
                continue
            self.addCleanup(events.close)
            return port, enqueued, logs
        raise AssertionError(f"could not bind loopback webhook server: {last_error}")

    def test_rejected_request_does_not_write_extra_bytes_after_403_body(self):
        port, enqueued, _ = self.start_events()
        body = json.dumps({"action": "opened"}).encode()
        raw = raw_post(
            port,
            "/github",
            body,
            {"X-Hub-Signature-256": "sha256=bad", "X-GitHub-Event": "pull_request"},
        )
        status, headers, response_body = parse_http_response(raw)
        self.assertEqual(status, 403)
        self.assertIn("content-length", headers)
        self.assertEqual(len(response_body), int(headers["content-length"]))
        self.assertEqual(enqueued, [])

    def test_null_repository_or_head_returns_well_framed_403_instead_of_dropping_connection(self):
        port, enqueued, _ = self.start_events()
        payloads = (
            {"action": "opened", "repository": None, "pull_request": {"number": 7, "head": {"sha": SHA}}},
            {"action": "opened", "repository": {"full_name": "example/one"}, "pull_request": {"number": 7, "head": None}},
        )
        for payload in payloads:
            body = json.dumps(payload).encode()
            with self.subTest(payload=payload):
                raw = raw_post(
                    port,
                    "/github",
                    body,
                    {"X-Hub-Signature-256": sign(body), "X-GitHub-Event": "pull_request"},
                )
                status, headers, response_body = parse_http_response(raw)
                self.assertEqual(status, 403)
                self.assertIn("content-length", headers)
                self.assertEqual(len(response_body), int(headers["content-length"]))
        self.assertEqual(enqueued, [])

    def test_valid_pull_request_returns_204_and_enqueues_task(self):
        port, enqueued, _ = self.start_events()
        body = json.dumps({
            "action": "synchronize",
            "repository": {"full_name": "example/one"},
            "pull_request": {"number": 42, "head": {"sha": SHA}, "draft": False},
        }).encode()
        raw = raw_post(
            port,
            "/github",
            body,
            {"X-Hub-Signature-256": sign(body), "X-GitHub-Event": "pull_request"},
        )
        status, _, response_body = parse_http_response(raw)
        self.assertEqual(status, 204)
        self.assertEqual(response_body, b"")
        self.assertEqual(enqueued, [("example/one", 42, SHA, "webhook")])


if __name__ == "__main__":
    unittest.main()
