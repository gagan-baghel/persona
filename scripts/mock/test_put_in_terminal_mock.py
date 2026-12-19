"""The mock hub's replies with commands (Put in terminal, #24423, put_in_terminal_mock.py): the reply has one block of
each kind the acceptance needs, the switch puts it in Persona's conversation and an Agents chat in a folder on the
server, and off it only adds the streamed preset.

    python3 -B -m unittest scripts/mock/test_put_in_terminal_mock.py
"""
import importlib
import os
import re
import sys
import unittest

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import put_in_terminal_mock as m  # noqa: E402


class Hub:
    ASK1 = "ask1"

    def __init__(self):
        self.ITEMS = {self.ASK1: [{"role": "assistant", "text": "earlier"}]}
        self.SESSIONS = []
        self.SAY_PRESETS = {}

    def it(self, role, kind, seq, text=""):
        return {"role": role, "kind": kind, "seq": seq, "text": text}

    def sess(self, machine, session_id, title, cwd, *rest):
        return {"machine_id": machine, "session_id": session_id, "title": title, "cwd": cwd}


class Domain:
    def __init__(self):
        self.hub = Hub()
        self.helps = []

    def help(self, line):
        self.helps.append(line)


def registered(mode):
    os.environ["MOCK_PUT_IN_TERMINAL"] = mode
    try:
        importlib.reload(m)
        d = Domain()
        m.register(d)
        return d
    finally:
        os.environ.pop("MOCK_PUT_IN_TERMINAL", None)
        importlib.reload(m)


def fences(text):
    return re.findall(r"^```(\w*)\n(.*?)^```", text, re.M | re.S)


class PutInTerminalMockTest(unittest.TestCase):
    def test_the_reply_has_each_kind_of_block(self):
        blocks = dict(fences(m.REPLY))
        self.assertEqual(list(blocks), ["bash", "console", "zsh", "python"])
        lines = [line for line in blocks["console"].splitlines() if line.strip()]
        self.assertEqual([line for line in lines if line.startswith("$ ")], ["$ cd docs", "$ npm run dev"])
        self.assertTrue(any(not line.startswith("$ ") for line in lines))  # output, which is not typed
        self.assertGreater(len(blocks["zsh"].splitlines()), 1)
        self.assertEqual([lang for lang, _ in fences(m.STREAMED)], ["bash"])

    def test_off_streams_only(self):
        d = registered("")
        self.assertEqual(d.hub.ITEMS, Hub().ITEMS)
        self.assertEqual(d.hub.SESSIONS, [])
        self.assertEqual(d.hub.SAY_PRESETS, {"put_in_terminal": m.STREAMED})
        self.assertTrue(d.helps[0].startswith("MOCK_PUT_IN_TERMINAL="))

    def test_on_persona_and_an_agent_in_a_folder_on_the_server(self):
        d = registered("1")
        self.assertEqual([i["text"] for i in d.hub.ITEMS[Hub.ASK1][-2:]], [m.QUESTION, m.REPLY])
        self.assertEqual(d.hub.ITEMS[Hub.ASK1][0]["text"], "earlier")
        self.assertEqual(d.hub.ITEMS[m.AGENT_SESSION][-1]["text"], m.REPLY)
        self.assertEqual(d.hub.SESSIONS, [{"machine_id": "server", "session_id": m.AGENT_SESSION, "title": "Run the docs site",
                                           "cwd": "/home/me/persona"}])


if __name__ == "__main__":
    unittest.main()
