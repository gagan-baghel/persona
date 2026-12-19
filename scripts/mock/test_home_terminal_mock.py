#!/usr/bin/env python3
"""The home space mock (scripts/mock/home_terminal_mock.py, #24421): the listing marks each computer's home space and
the host that keeps it, POST {home} makes the space on first use and reuses or adds a shell as the hub does, the requests
it refuses, the older hub and the older nodes, an Agent in the home space (its session says `space_role: "home"`) beside
herdr's own ordinary "~" workspace, the prompt in the home folder under control (and what is typed kept as it came, so a
Return is seen), its tabs renamed and closed as the node menu asks (#24422), a new tab in a given folder and what a
bracketed paste and Enter do there (Put in terminal, #24423), and /mock/reset.

    python3 -B -m unittest scripts/mock/test_home_terminal_mock.py
"""
import base64
import importlib
import json
import os
from pathlib import Path
import sys
import unittest
from unittest.mock import patch

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import mock_domains  # noqa: E402


class Handler:
    def __init__(self, path):
        self.path, self.sent = path, []

    def send_json(self, obj, status=200, headers=None):
        self.sent.append((status, obj))


class Socket:
    def __init__(self):
        self.connection, self.out = object(), []

    def send(self, obj):
        self.out.append(obj)


def herdr():
    return {"kind": "herdr", "stream": True, "control": True, "new_tab": True,
            "workspaces": [{"id": "w1", "label": "persona", "number": 1}],
            "tabs": [{"id": "w1:t1", "workspace_id": "w1", "label": "shell", "number": 1}],
            "panes": [{"pane": "w1:p1", "terminal": "pane:w1:p1", "tab_id": "w1:t1", "workspace_id": "w1", "title": "zsh"}]}


def sess(mid, sid, title, cwd, status, state, space, sidx, slot, slidx, minutes, last, **kw):
    """mock_hub.py's sess, the fields the domain reads."""
    return {"machine_id": mid, "session_id": sid, "title": title, "cwd": cwd, "space_id": "w%d" % sidx, "space_name": space,
            "slot_id": "w%d:t%d" % (sidx, slidx), "pane_id": "w%d:p%d" % (sidx, slidx), **kw}


def mount(mode, env=None):
    """The domain on a made-up hub: a server with herdr, a MacBook that is offline, a Studio with no terminal host."""
    machines = [{"id": "server", "online": True, "home": "/home/me"}, {"id": "macbook", "online": False, "home": "/Users/me"},
                {"id": "studio", "online": True, "home": "/Users/me"}]
    namespace = {
        "MACHINES": machines,
        "SESSIONS": [],
        "sess": sess,
        "TERMINAL_INPUT": [],
        "NODE_ACTIONS": [],
        "mock_panes": lambda mid: {"hosts": []} if mid == "studio" else {"hosts": [herdr()]},
        "machine_online": lambda mid: any(m["id"] == mid and m["online"] for m in machines),
        "_machine_home": lambda mid: next(m["home"] for m in machines if m["id"] == mid),
    }
    registry = mock_domains.Registry(namespace)
    switches = {"MOCK_HOME_TERMINAL": mode, "MOCK_TERMINAL_PANES": "1", "MOCK_TERMINAL_CONTROL": "1", **(env or {})}
    with patch.dict(os.environ, switches):
        module = importlib.reload(importlib.import_module("home_terminal_mock"))
        module.register(mock_domains.Domain(registry, "home_terminal_mock"))

    def call(method, path, body=None):
        h = Handler(path)
        with patch.dict(os.environ, switches):
            if not registry.http(h, method, path.split("?")[0], json.dumps(body).encode() if body is not None else b""):
                return None
        return h.sent.pop()

    return registry, namespace, call, module


def home_of(listing):
    host = listing["hosts"][0]
    space = next((w for w in host["workspaces"] if w.get("role") == "home"), None)
    return host, space


class HomeTerminalMockTests(unittest.TestCase):
    def test_off_changes_nothing(self):
        registry, _, call, _ = mount("")
        self.assertIsNone(call("GET", "/api/v1/machines/server/panes"))
        self.assertEqual(registry.features(["terminal_panes"]), ["terminal_panes"])
        self.assertTrue(any(line.startswith("MOCK_HOME_TERMINAL=") for line in registry.help_lines))

    def test_the_space_is_made_on_the_first_shell_and_reused(self):
        registry, _, call, module = mount("1")
        self.assertIn("pane_home_space", registry.features([]))
        status, listing = call("GET", "/api/v1/machines/server/panes")
        host, space = home_of(listing)
        self.assertEqual((status, space), (200, None))  # no space yet, but the host says it keeps one
        self.assertTrue(host["abilities"]["home_space"])
        self.assertTrue(host["abilities"]["rename"])  # a node that reports abilities reports them all
        status, first = call("POST", "/api/v1/machines/server/panes", {"home": True, "reuse": True})
        self.assertEqual((status, first), (200, {"pane": "w9:p1", "terminal": "pane:w9:p1", "tab_id": "w9:t1"}))
        _, listing = call("GET", "/api/v1/machines/server/panes")
        _, space = home_of(listing)
        self.assertEqual((space["label"], space["cwd"]), ("Persona ~/", "/home/me"))  # a label herdr never gives itself
        # reuse: the same shell; a new one without it, and reuse then gives the highest-numbered
        self.assertEqual(call("POST", "/api/v1/machines/server/panes", {"home": True, "reuse": True})[1]["terminal"], "pane:w9:p1")
        self.assertEqual(call("POST", "/api/v1/machines/server/panes", {"home": True, "reuse": False})[1]["terminal"], "pane:w9:p2")
        self.assertEqual(call("POST", "/api/v1/machines/server/panes", {"home": True, "reuse": True})[1]["terminal"], "pane:w9:p2")
        _, listing = call("GET", "/api/v1/machines/server/panes")
        host, _ = home_of(listing)
        home_tabs = [t for t in host["tabs"] if t["workspace_id"] == "w9"]
        self.assertEqual([(t["number"], t["label"]) for t in home_tabs], [(1, "shell"), (2, "shell")])
        self.assertEqual(len(module.snapshot()["requests"]), 4)

    def test_refusals(self):
        _, _, call, _ = mount("1")
        status, answer = call("POST", "/api/v1/machines/server/panes", {"home": True, "workspace_id": "w1"})
        self.assertEqual((status, answer["code"]), (400, "bad_request"))
        self.assertEqual(call("POST", "/api/v1/machines/server/panes", {"home": True, "new_space": True})[0], 400)
        self.assertEqual(call("POST", "/api/v1/machines/macbook/panes", {"home": True, "reuse": True})[0], 503)
        self.assertEqual(call("POST", "/api/v1/machines/studio/panes", {"home": True, "reuse": True})[0], 502)
        _, listing = call("GET", "/api/v1/machines/studio/panes")
        self.assertEqual(listing, {"hosts": []})  # no engine: nothing keeps a home space there
        # an ordinary "New terminal" is the hub's own
        self.assertIsNone(call("POST", "/api/v1/machines/server/panes", {"kind": "herdr", "workspace_id": "w1"}))

    def test_seeded_lists_shells_and_an_agent(self):
        _, namespace, call, _ = mount("seeded")
        _, listing = call("GET", "/api/v1/machines/server/panes")
        host, space = home_of(listing)
        self.assertIsNotNone(space)
        panes = [p for p in host["panes"] if p["workspace_id"] == "w9"]
        self.assertEqual([p.get("agent", "") for p in panes], ["", "", "claude"])
        # the Agent's session says it runs in the home space; its space_name is the node's label, never drawn
        agent = next(s for s in namespace["SESSIONS"] if s["session_id"] == panes[2]["session_id"])
        self.assertEqual((agent["machine_id"], agent["space_id"], agent["space_role"], agent["space_name"], agent["pane_id"]),
                         ("server", "w9", "home", "Persona ~/", "w9:p3"))
        # reuse takes the highest-numbered plain shell, never the Agent's tab
        self.assertEqual(call("POST", "/api/v1/machines/server/panes", {"home": True, "reuse": True})[1]["terminal"], "pane:w9:p2")

    def test_herdrs_own_tilde_workspace_is_an_ordinary_one(self):
        for mode in ("1", "node_old"):
            _, namespace, call, _ = mount(mode)
            _, listing = call("GET", "/api/v1/machines/server/panes")
            host = listing["hosts"][0]
            tilde = next(w for w in host["workspaces"] if w["label"] == "~")
            self.assertNotIn("role", tilde)
            pane = next(p for p in host["panes"] if p["workspace_id"] == tilde["id"])
            self.assertEqual(pane["agent"], "claude")
            session = next(s for s in namespace["SESSIONS"] if s["session_id"] == pane["session_id"])
            self.assertEqual((session["space_name"], session["space_id"], "space_role" in session), ("~", tilde["id"], False))
            # only the server has it; a request for a shell never lands there
            self.assertFalse(any(w["label"] == "~" for w in call("GET", "/api/v1/machines/macbook/panes")[1]["hosts"][0]["workspaces"]))

    def test_an_agent_started_in_the_home_space(self):
        registry, namespace, call, module = mount("1")
        call("POST", "/api/v1/machines/server/panes", {"home": True, "reuse": True})
        status, state = call("GET", "/mock/home_terminal?agent=server")
        self.assertEqual((status, state["agents"]), (200, [["server", "4e5f6a7b-0000-4000-8000-000000000902"]]))
        _, listing = call("GET", "/api/v1/machines/server/panes")
        host, space = home_of(listing)
        agent = next(p for p in host["panes"] if p["workspace_id"] == space["id"] and p.get("agent"))
        self.assertEqual((agent["pane"], agent["session_id"]), ("w9:p2", "4e5f6a7b-0000-4000-8000-000000000902"))
        session = next(s for s in namespace["SESSIONS"] if s["session_id"] == agent["session_id"])
        self.assertEqual(session["space_role"], "home")
        # "+" and reuse never give the Agent's tab
        self.assertEqual(call("POST", "/api/v1/machines/server/panes", {"home": True, "reuse": True})[1]["terminal"], "pane:w9:p1")
        self.assertEqual(call("POST", "/api/v1/machines/server/panes", {"home": True, "reuse": False})[1]["terminal"], "pane:w9:p3")
        # a reset takes it away, the ordinary "~" workspace's Agent stays
        registry.reset()
        self.assertEqual(module.snapshot()["agents"], [])
        self.assertEqual([s["space_name"] for s in namespace["SESSIONS"]], ["~"])

    def test_an_older_hub_and_older_nodes(self):
        registry, _, call, _ = mount("old")
        self.assertEqual(registry.features(["terminal_panes", "pane_home_space"]), ["terminal_panes"])
        self.assertIsNone(call("POST", "/api/v1/machines/server/panes", {"home": True}))
        registry, _, call, _ = mount("node_old")
        self.assertIn("pane_home_space", registry.features([]))
        _, listing = call("GET", "/api/v1/machines/server/panes")
        host, space = home_of(listing)
        self.assertEqual((space, "abilities" in host), (None, False))
        status, answer = call("POST", "/api/v1/machines/server/panes", {"home": True, "reuse": True})
        self.assertEqual((status, answer["code"]), (409, "node_outdated"))

    def test_a_home_shell_under_control_shows_the_home_prompt(self):
        registry, namespace, call, _ = mount("1")
        call("POST", "/api/v1/machines/server/panes", {"home": True, "reuse": True})
        ws = Socket()
        self.assertFalse(registry.ws_message(ws, {"type": "terminal_subscribe", "machine_id": "server", "session_id": "pane:w1:p1",
                                                  "control": {"cols": 80, "rows": 24}}))  # another shell: the hub's own
        self.assertTrue(registry.ws_message(ws, {"type": "terminal_subscribe", "machine_id": "server", "session_id": "pane:w9:p1",
                                                 "control": {"cols": 60, "rows": 20}}))
        frame, control = ws.out
        self.assertEqual((frame["type"], frame["cols"], frame["rows"]), ("terminal", 60, 20))
        self.assertIn("~\x1b[0m $ ", base64.b64decode(frame["data"]).decode())
        self.assertEqual(control["state"], "active")
        self.assertTrue(registry.ws_message(ws, {"type": "terminal_input", "machine_id": "server", "session_id": "pane:w9:p1", "text": "ls"}))
        self.assertIn("$ ls", base64.b64decode(ws.out[-1]["data"]).decode())
        self.assertEqual(namespace["TERMINAL_INPUT"][-1]["text"], "ls")
        self.assertFalse(registry.ws_message(ws, {"type": "terminal_input", "machine_id": "server", "session_id": "pane:w1:p1", "text": "x"}))
        self.assertTrue(registry.ws_message(ws, {"type": "terminal_unsubscribe", "machine_id": "server", "session_id": "pane:w9:p1"}))
        self.assertFalse(registry.ws_message(ws, {"type": "terminal_input", "machine_id": "server", "session_id": "pane:w9:p1", "text": "x"}))

    def test_a_pick_typed_without_return_is_kept_as_it_came(self):
        registry, namespace, call, _ = mount("1")
        call("POST", "/api/v1/machines/server/panes", {"home": True, "reuse": True})
        ws = Socket()
        registry.ws_message(ws, {"type": "terminal_subscribe", "machine_id": "server", "session_id": "pane:w9:p1",
                                 "control": {"cols": 80, "rows": 24}})
        # a saved command filled in: on the prompt, and no Return among what reached the terminal
        registry.ws_message(ws, {"type": "terminal_input", "machine_id": "server", "session_id": "pane:w9:p1", "text": "git status"})
        self.assertIn("$ git status", base64.b64decode(ws.out[-1]["data"]).decode())
        self.assertEqual([m["text"] for m in namespace["TERMINAL_INPUT"]], ["git status"])
        self.assertFalse(any("\r" in m.get("text", "") for m in namespace["TERMINAL_INPUT"]))
        # Return runs it: the prompt is empty again, and the "\r" is recorded
        registry.ws_message(ws, {"type": "terminal_input", "machine_id": "server", "session_id": "pane:w9:p1", "text": "\r"})
        self.assertTrue(base64.b64decode(ws.out[-1]["data"]).decode().count("$ ") >= 1)
        self.assertEqual(namespace["TERMINAL_INPUT"][-1]["text"], "\r")

    def test_a_home_tab_is_renamed_and_the_listing_follows(self):
        registry, namespace, call, _ = mount("seeded")
        status, answer = call("POST", "/api/v1/machines/server/tabs/rename", {"tab_id": "w9:t1", "label": "logs"})
        self.assertEqual((status, answer), (200, {}))
        _, listing = call("GET", "/api/v1/machines/server/panes")
        host, _ = home_of(listing)
        self.assertEqual([t["label"] for t in host["tabs"] if t["workspace_id"] == "w9"], ["logs", "build", "claude"])
        self.assertEqual(namespace["NODE_ACTIONS"][-1], {"machine": "server", "route": "tabs/rename", "tab_id": "w9:t1", "label": "logs"})
        # refused as the hub relays a refusal, and the name stays
        for label, code in (("offline", 503), ("unsupported", 502), ("closed", 502), ("", 400), (" \t ", 400), ("x" * 81, 400)):
            self.assertEqual(call("POST", "/api/v1/machines/server/tabs/rename", {"tab_id": "w9:t1", "label": label})[0], code, label)
        _, listing = call("GET", "/api/v1/machines/server/panes")
        host, _ = home_of(listing)
        self.assertEqual(next(t["label"] for t in host["tabs"] if t["id"] == "w9:t1"), "logs")
        # kept as one line, as the node keeps it
        self.assertEqual(call("POST", "/api/v1/machines/server/tabs/rename", {"tab_id": "w9:t2", "label": "  my \t logs\n"})[0], 200)
        _, listing = call("GET", "/api/v1/machines/server/panes")
        host, _ = home_of(listing)
        self.assertEqual(next(t["label"] for t in host["tabs"] if t["id"] == "w9:t2"), "my logs")
        # an offline computer's home tab: refused; another space's tab: the hub's own
        self.assertEqual(call("POST", "/api/v1/machines/macbook/tabs/rename", {"tab_id": "w9:t1", "label": "x"})[0], 503)
        self.assertIsNone(call("POST", "/api/v1/machines/server/tabs/rename", {"tab_id": "w1:t1", "label": "x"}))
        self.assertIsNone(call("POST", "/api/v1/machines/studio/tabs/rename", {"tab_id": "w9:t1", "label": "x"}))

    def test_a_home_tab_is_closed_and_the_listing_follows(self):
        registry, namespace, call, module = mount("seeded")
        _, listing = call("GET", "/api/v1/machines/server/panes")
        host, _ = home_of(listing)
        # the seeded build tab runs npm in front, a shell tab its zsh
        fronts = {p["pane"]: p.get("foreground") for p in host["panes"] if p["workspace_id"] == "w9"}
        self.assertEqual((fronts["w9:p1"], fronts["w9:p2"]), ("zsh", "npm"))
        ws = Socket()
        registry.ws_message(ws, {"type": "terminal_subscribe", "machine_id": "server", "session_id": "pane:w9:p2", "control": {"cols": 80, "rows": 24}})
        self.assertEqual(call("POST", "/api/v1/machines/server/tabs/close", {"tab_id": "w9:t2"}), (200, {}))
        _, listing = call("GET", "/api/v1/machines/server/panes")
        host, _ = home_of(listing)
        self.assertEqual([p["pane"] for p in host["panes"] if p["workspace_id"] == "w9"], ["w9:p1", "w9:p3"])
        self.assertEqual(namespace["NODE_ACTIONS"][-1], {"machine": "server", "route": "tabs/close", "tab_id": "w9:t2"})
        # its stream ends: what is typed there is no longer the home shell's
        self.assertFalse(registry.ws_message(ws, {"type": "terminal_input", "machine_id": "server", "session_id": "pane:w9:p2", "text": "x"}))
        # an Agent's tab goes with its session; a tab no longer there is the hub's own
        agent = module.snapshot()["agents"][0]
        self.assertEqual(call("POST", "/api/v1/machines/server/tabs/close", {"tab_id": "w9:t3"})[0], 200)
        self.assertNotIn(tuple(agent), [tuple(a) for a in module.snapshot()["agents"]])
        self.assertFalse(any(s["session_id"] == agent[1] for s in namespace["SESSIONS"]))
        self.assertIsNone(call("POST", "/api/v1/machines/server/tabs/close", {"tab_id": "w9:t2"}))
        # the next shell is a new tab, never a closed one's number again
        self.assertEqual(call("POST", "/api/v1/machines/server/panes", {"home": True, "reuse": False})[1]["terminal"], "pane:w9:p4")

    def test_a_new_tab_in_a_folder_and_what_is_pasted_there(self):
        registry, namespace, call, module = mount("1")
        status, body = call("POST", "/api/v1/machines/server/panes", {"home": True, "reuse": False, "cwd": "/home/me/persona"})
        self.assertEqual(status, 200)
        sid = body["terminal"]
        _, listing = call("GET", "/api/v1/machines/server/panes")
        host, space = home_of(listing)
        pane = next(p for p in host["panes"] if p["terminal"] == sid)
        self.assertEqual(pane["cwd"], "/home/me/persona")
        # a cwd that is not a full path is ignored: the home folder
        _, other = call("POST", "/api/v1/machines/server/panes", {"home": True, "reuse": False, "cwd": "persona"})
        _, listing = call("GET", "/api/v1/machines/server/panes")
        self.assertEqual(next(p for p in listing["hosts"][0]["panes"] if p["terminal"] == other["terminal"])["cwd"], "/home/me")

        ws = Socket()
        self.assertTrue(registry.ws_message(ws, {"type": "terminal_subscribe", "machine_id": "server", "session_id": sid,
                                                 "control": {"cols": 80, "rows": 24}}))
        self.assertIn("~/persona\x1b[0m $ ", base64.b64decode(ws.out[0]["data"]).decode())
        # one line, no Enter: on the prompt, nothing ran
        registry.ws_message(ws, {"type": "terminal_input", "machine_id": "server", "session_id": sid, "text": "git status"})
        self.assertIn("$ git status", base64.b64decode(ws.out[-1]["data"]).decode())
        self.assertEqual(module.snapshot()["ran"], [])
        # Enter runs it
        registry.ws_message(ws, {"type": "terminal_input", "machine_id": "server", "session_id": sid, "text": "\r"})
        self.assertEqual(module.snapshot()["ran"], [{"machine": "server", "terminal": sid, "line": "git status"}])
        # a bracketed paste of two lines is one edit: its CR is a new line of it, nothing runs, the markers are not drawn
        registry.ws_message(ws, {"type": "terminal_input", "machine_id": "server", "session_id": sid,
                                 "text": "\x1b[200~cd app\rmake\x1b[201~"})
        drawn = base64.b64decode(ws.out[-1]["data"]).decode()
        self.assertIn("$ cd app\x1b[K", drawn)
        self.assertIn("make\x1b[K", drawn)
        self.assertNotIn("200~", drawn)
        self.assertEqual(len(module.snapshot()["ran"]), 1)
        self.assertEqual(namespace["TERMINAL_INPUT"][-1]["text"], "\x1b[200~cd app\rmake\x1b[201~")
        # an arrow key does nothing here; Enter after the paste runs both lines as one
        registry.ws_message(ws, {"type": "terminal_input", "machine_id": "server", "session_id": sid, "text": "\x1b[D\r"})
        self.assertEqual(module.snapshot()["ran"][-1]["line"], "cd app\nmake")
        registry.reset()
        self.assertEqual(module.snapshot()["ran"], [])

    def test_reset_forgets_the_spaces(self):
        registry, _, call, module = mount("1")
        call("POST", "/api/v1/machines/server/panes", {"home": True})
        registry.reset()
        self.assertEqual(module.snapshot(), {"spaces": {}, "requests": [], "agents": [], "ran": []})
        registry, namespace, call, module = mount("seeded")
        call("POST", "/api/v1/machines/server/panes", {"home": True})
        registry.reset()
        self.assertEqual(len(module.snapshot()["spaces"]["server"]["tabs"]), 3)
        # the seeded Agents come back once each, with herdr's own "~" workspace's
        self.assertEqual(sorted((s["machine_id"], s.get("space_role", "")) for s in namespace["SESSIONS"]),
                         [("macbook", "home"), ("server", ""), ("server", "home")])


if __name__ == "__main__":
    unittest.main()
