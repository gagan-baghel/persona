"""The mock hub's composer state hooks and WebSocket opt-ins for manager changes and session live updates."""
import socket
import unittest
from test_mock_hub_mesh import Mock
from test_todo_view_mock import Socket


class ComposerStateMockTests(unittest.TestCase):
    def setUp(self):
        with socket.socket() as sock:
            sock.bind(("127.0.0.1", 0))
            port = sock.getsockname()[1]
        self.hub = Mock(port, MOCK_AGENTS="1", MOCK_LIVE_STATUS="1")
        self.addCleanup(self.hub.stop)
        self.mid = "macbook"
        self.sid = "a1f3c2d4-0000-4000-8000-000000000001"

    def session(self):
        return next(s for s in self.hub.get("/api/v1/sessions")["sessions"]
                    if (s["machine_id"], s["session_id"]) == (self.mid, self.sid))

    def connect(self, query, *features):
        ws = Socket(self.hub.port, query)
        self.addCleanup(ws.close)
        ws.send({"type": "client_hello", "features": ["app_ping", *features]})
        self.assertIsNotNone(ws.message(lambda m: m["type"] == "client_hello_ack", seconds=3))
        return ws

    def test_a_session_turns_view_only_and_back(self):
        before = self.session()
        changed = self.hub.get(f"/mock/session_send?mid={self.mid}&sid={self.sid}&send=0")["session"]
        self.assertFalse(changed["capabilities"]["send"])
        self.assertTrue(changed["capabilities"]["read"])
        self.assertGreater(changed["rev"], before["rev"])
        self.assertFalse(self.session()["capabilities"]["send"])
        back = self.hub.get(f"/mock/session_send?mid={self.mid}&sid={self.sid}&send=1")["session"]
        self.assertEqual(back.get("capabilities"), before.get("capabilities"), "the capabilities it had before")

    def test_a_manager_goes_offline_and_comes_back(self):
        roster = {m["id"]: m for m in self.hub.get("/api/v1/managers")["managers"]}
        self.assertTrue(roster["m-3fa21c"]["online"])
        self.assertFalse(self.hub.get("/mock/manager_online?id=m-3fa21c&online=0")["manager"]["online"])
        roster = {m["id"]: m for m in self.hub.get("/api/v1/managers")["managers"]}
        self.assertFalse(roster["m-3fa21c"]["online"])
        self.assertEqual(self.session()["state"], "unknown", "its computer's sessions, while their manager is offline")
        self.assertTrue(self.hub.get("/mock/manager_online?id=m-3fa21c&online=1")["manager"]["online"])
        self.assertNotEqual(self.session()["state"], "unknown")

    def test_manager_changes_reach_clients_that_opt_in(self):
        def is_managers(message):
            return message["type"] == "managers"

        url_only = self.connect("?features=sessions_delta,extension_operations,managers")
        hello_only = self.connect("?features=sessions_delta", "managers")
        quiet = self.connect("?features=sessions_delta")
        managers = {"type": "managers"}
        for online in (0, 1):
            with self.subTest(online=online):
                self.hub.get(f"/mock/manager_online?id=m-3fa21c&online={online}")
                self.assertEqual(url_only.message(is_managers, seconds=3), managers, "URL opt-in after client_hello")
                self.assertEqual(hello_only.message(is_managers, seconds=3), managers, "client_hello opt-in")
                # The hook sends its pushes before replying to HTTP, so any roster event precedes this pong.
                pong = {"type": "pong", "id": f"manager-online-{online}"}
                quiet.send({**pong, "type": "ping"})
                self.assertEqual(quiet.message(lambda m: is_managers(m) or m == pong, seconds=3), pong)

    def test_session_live_accepts_client_hello_opt_in(self):
        ws = self.connect("?features=sessions_delta", "session_live")
        ws.send({"type": "subscribe", "machine_id": self.mid, "session_id": self.sid})
        live = ws.message(lambda m: m["type"] == "live", seconds=3)
        self.assertIsNotNone(live)
        self.assertEqual((live["machine_id"], live["session_id"]), (self.mid, self.sid))

    def test_bad_requests(self):
        for path in ("/mock/session_send?mid=macbook&sid=nope&send=0", "/mock/session_send?mid=macbook&sid=x",
                     "/mock/manager_online?id=nope&online=1", "/mock/manager_online?id=m-3fa21c&online=2"):
            with self.assertRaises(Exception, msg=path):
                self.hub.get(path)


if __name__ == "__main__":
    unittest.main()
