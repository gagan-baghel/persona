"""The mock hub's answers that name files (#25541, reply_files_mock.py): every path an answer names is in the file
table, so the clients find all of them, and each switch value gives the answers it says."""
import importlib
import os
import re
import sys
import unittest

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import reply_files_mock as m  # noqa: E402

PATH = re.compile(r"(/Users/me/[^\s`、。]+\.[a-z]+)")


class Hub:
    def __init__(self):
        self.ITEMS, self.SESSIONS, self.FILES = {}, [], {}

    def it(self, role, kind, ts_min, text=""):
        return {"role": role, "kind": kind, "ts_min": ts_min, "text": text}

    def sess(self, machine, session_id, title, *rest):
        return {"machine_id": machine, "session_id": session_id, "title": title}

    def _png_rgba(self, w, h, pixel):
        return bytes(pixel(0, 0)) + bytes(pixel(w - 1, h - 1))

    def _bar_png(self, w, h):
        return b"chart"

    def mock_pdf(self):
        return b"%PDF"

    def office_docx(self):
        return b"PK docx"

    def _zip(self, files):
        return b"PK zip"


class Registry:
    def __init__(self):
        self.hub, self.helps = Hub(), []

    def help(self, line):
        self.helps.append(line)


def load(mode):
    os.environ["MOCK_REPLY_FILES"] = mode
    try:
        return importlib.reload(m)
    finally:
        os.environ.pop("MOCK_REPLY_FILES", None)


class ReplyFilesMockTest(unittest.TestCase):
    def registered(self, mode):
        d = Registry()
        load(mode).register(d)
        return d

    def test_off_adds_nothing_but_its_help(self):
        d = self.registered("")
        self.assertEqual(len(d.helps), 1)
        self.assertEqual((d.hub.ITEMS, d.hub.SESSIONS, d.hub.FILES), ({}, [], {}))

    def test_every_named_path_is_there(self):
        for mode, answers in (("1", 3), ("more", 2)):
            d = self.registered(mode)
            items = d.hub.ITEMS[m.SESSION]
            replies = [i["text"] for i in items if i["role"] == "assistant"]
            self.assertEqual(len(replies), answers, mode)
            named = {p for text in replies for p in PATH.findall(text)}
            self.assertTrue(named)
            self.assertEqual(named - set(d.hub.FILES), set(), mode)
            self.assertEqual([s["session_id"] for s in d.hub.SESSIONS], [m.SESSION])

    def test_the_cases_it_says(self):
        replies = [i["text"] for i in self.registered("1").hub.ITEMS[m.SESSION] if i["role"] == "assistant"]
        counts = [len(PATH.findall(text)) for text in replies]
        self.assertEqual(counts, [3, 3, 4])
        more = [i["text"] for i in self.registered("more").hub.ITEMS[m.SESSION] if i["role"] == "assistant"]
        self.assertEqual(len(PATH.findall(more[0])), 8)  # the most paths an answer's files take (web replyPaths)


if __name__ == "__main__":
    unittest.main()
