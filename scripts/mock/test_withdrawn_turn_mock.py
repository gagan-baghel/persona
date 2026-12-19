"""MOCK_WITHDRAWN: Interrupt takes back the newest unanswered message, and leaves an answered one alone (#24231)."""
import json
import socket
import time
import unittest
from urllib.request import Request, urlopen
from urllib.error import HTTPError

from test_mock_hub_mesh import Mock

MID = "macbook"
REVIEW = "a1f3c2d4-0000-4000-8000-000000000006"


def free_port():
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


class WithdrawnTurnMockTests(unittest.TestCase):
    def setUp(self):
        self.hub = Mock(free_port(), MOCK_WITHDRAWN="1", MOCK_ECHO_SENT="1", MOCK_ECHO_SECONDS="0.1")
        self.addCleanup(self.hub.stop)

    def post(self, path, body):
        req = Request(self.hub.base + path, data=json.dumps(body).encode(), method="POST",
                      headers={"Content-Type": "application/json"})
        try:
            with urlopen(req, timeout=5) as response:
                return response.status, json.load(response)
        except HTTPError as e:
            with e:
                return e.code, json.loads(e.read() or b"null")

    def page(self):
        return self.hub.get(f"/api/v1/sessions/{MID}/{REVIEW}/items")

    def send(self, text, cid):
        status, _ = self.post(f"/api/v1/sessions/{MID}/{REVIEW}/messages", {"text": text, "client_msg_id": cid})
        self.assertLess(status, 300)
        deadline = time.monotonic() + 5
        while time.monotonic() < deadline:
            if any(x.get("client_msg_id") == cid for x in self.page()["items"]):
                return
            time.sleep(0.05)
        self.fail("the sent message never reached the transcript")

    def test_interrupt_withdraws_the_unanswered_message(self):
        self.send("Can this build the beta?", "cid-withdrawn-1")
        before = self.page()
        status, answer = self.post(f"/api/v1/sessions/{MID}/{REVIEW}/interrupt", {})
        self.assertEqual((status, answer), (200, {"ok": True}))
        after = self.page()
        mine = [x for x in after["items"] if x.get("client_msg_id") == "cid-withdrawn-1"]
        self.assertTrue(mine and all(x.get("withdrawn") for x in mine))
        self.assertEqual([x for x in after["items"] if x.get("withdrawn")], mine, "only that message's items")
        self.assertNotEqual(after["history"], before["history"], "the apps must read the chat again")
        row = next(s for s in self.hub.get("/api/v1/sessions")["sessions"] if s["session_id"] == REVIEW)
        self.assertEqual((row["state"], row["status"]), ("idle", "idle"))

    def test_an_answered_message_is_left_alone(self):
        before = self.page()
        self.assertEqual(self.hub.get_status(f"/mock/withdraw?mid={MID}&sid={REVIEW}")[0], 409)
        status, _ = self.post(f"/api/v1/sessions/{MID}/{REVIEW}/interrupt", {})
        self.assertEqual(status, 200)  # the built-in answer
        after = self.page()
        self.assertFalse(any(x.get("withdrawn") for x in after["items"]))
        self.assertEqual(after["history"], before["history"])

    def test_esc_in_the_terminal(self):
        self.send("One more thing", "cid-withdrawn-2")
        status, answer = self.hub.get_status(f"/mock/withdraw?mid={MID}&sid={REVIEW}")
        self.assertEqual(status, 200)
        self.assertTrue(all(x.get("withdrawn") for x in self.page()["items"] if x.get("client_msg_id") == "cid-withdrawn-2"))
        self.assertEqual(self.hub.get_status(f"/mock/withdraw?mid={MID}&sid=nope")[0], 404)


if __name__ == "__main__":
    unittest.main()
