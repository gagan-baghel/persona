"""The mock hub's long replies with a table (#21184, reply_table_mock.py): every table is whole (one cell count a row),
the Agents chat's answers are long enough to be drawn in parts, and each switch puts its reply where it says."""
import importlib
import os
import sys
import unittest

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import reply_table_mock as m  # noqa: E402


def tables(text):
    """The cell counts of each table's rows, a list per table."""
    out, current = [], None
    for line in text.split("\n"):
        if line.startswith("|"):
            if current is None:
                current = []
                out.append(current)
            current.append(line.count("|") - 1)
        else:
            current = None
    return out


class Hub:
    ASK1 = "ask1"

    def __init__(self):
        self.ITEMS = {self.ASK1: []}
        self.SESSIONS = []
        self.SAY_PRESETS = {}

    def it(self, role, kind, seq, text=""):
        return {"role": role, "kind": kind, "seq": seq, "text": text}

    def sess(self, machine, session_id, *rest):
        return {"machine_id": machine, "session_id": session_id}


class Domain:
    def __init__(self):
        self.hub = Hub()
        self.helps = []

    def help(self, line):
        self.helps.append(line)


def registered(mode):
    os.environ["MOCK_REPLY_TABLE"] = mode
    try:
        importlib.reload(m)
        d = Domain()
        m.register(d)
        return d
    finally:
        os.environ.pop("MOCK_REPLY_TABLE", None)
        importlib.reload(m)


class ReplyTableMockTest(unittest.TestCase):
    def test_every_table_is_whole(self):
        for name, text in m.PRESETS.items():
            found = tables(text)
            self.assertTrue(found, name)
            for rows in found:
                self.assertEqual(len(set(rows)), 1, "%s: %s" % (name, rows))

    def test_the_agents_answers_are_drawn_in_parts(self):
        # AnswerParts (apple/Packages/PersonaKit/Sources/PersonaKit/AnswerParts.swift): 6,000 bytes or 80 lines.
        for text in (m.REPLY_LONG, m.REPLY_LATE):
            self.assertTrue(len(text.encode()) >= 6000 or len(text.split("\n")) >= 80)

    def test_off_streams_only(self):
        d = registered("")
        self.assertEqual(d.hub.ITEMS, {Hub.ASK1: []})
        self.assertEqual(set(d.hub.SAY_PRESETS), set(m.PRESETS))
        self.assertTrue(d.helps and d.helps[0].startswith("MOCK_REPLY_TABLE="))

    def test_each_switch_puts_its_reply_in_place(self):
        for mode, reply in (("1", m.REPLY_ZH), ("en", m.REPLY_EN), ("wide", m.REPLY_WIDE)):
            items = registered(mode).hub.ITEMS[Hub.ASK1]
            self.assertEqual([x["role"] for x in items], ["user", "assistant"], mode)
            self.assertEqual(items[-1]["text"], reply, mode)
        for mode, reply in (("long", m.REPLY_LONG), ("late", m.REPLY_LATE), ("ask", None)):
            d = registered(mode)
            items = d.hub.ITEMS[m.LONG_SESSION]
            self.assertEqual(items[-1]["text"] if reply else items[0]["role"], reply or "user", mode)
            self.assertEqual(len(items), 2 if reply else 1, mode)
            self.assertEqual([s["session_id"] for s in d.hub.SESSIONS], [m.LONG_SESSION], mode)


if __name__ == "__main__":
    unittest.main()
