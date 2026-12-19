"""The mock hub's reply translation (#20662, reply_translation_mock.py): the reply's blocks give it back exactly, a
translation comes block by block through held polls and ends in done, a cancel lets it go (404 translation_gone after),
=stall stops partway, =old answers the whole translation, and with the switch off nothing streams."""
import json
import os
import sys
import time
import unittest
from urllib.error import HTTPError
from urllib.request import Request, urlopen

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import reply_translation_mock as m  # noqa: E402
from test_desktops_mock import free_port  # noqa: E402
from test_mock_hub_mesh import Mock  # noqa: E402


def post(hub, body):
    req = Request(hub.base + "/api/v1/translate/message", data=json.dumps(body).encode(), method="POST",
                  headers={"Content-Type": "application/json", "Authorization": "Bearer mock"})
    try:
        with urlopen(req, timeout=5) as response:
            return response.status, json.load(response)
    except HTTPError as e:
        with e:
            return e.code, json.loads(e.read() or b"null")


def start(hub):
    return post(hub, {"text": m.REPLY, "target": "zh-Hans", "stream": True})


def drain(hub, jid, after, until, seconds=10):
    """Polls from `after` until an event of type `until` comes (or `seconds`); every event in order."""
    events, deadline = [], time.monotonic() + seconds
    while time.monotonic() < deadline:
        status, answer = post(hub, {"id": jid, "after": after})
        assert status == 200, answer
        events += answer["events"]
        after = answer["next"]
        if any(e["type"] == until for e in answer["events"]):
            break
    return events, after


class ReplyTranslationMockTests(unittest.TestCase):
    def hub(self, **env):
        hub = Mock(free_port(), **env)
        self.addCleanup(hub.stop)
        return hub

    def test_the_blocks_give_the_reply_back(self):
        blocks, suffix, translations = m.layout(m.REPLY)
        self.assertEqual("".join(b["prefix"] + b["source"] for b in blocks) + suffix, m.REPLY)
        self.assertEqual(set(translations), {b["id"] for b in blocks})
        other = "First paragraph.\n\n```\ncode stays\n```\n\nLast one."
        blocks, suffix, translations = m.layout(other)
        self.assertEqual("".join(b["prefix"] + b["source"] for b in blocks) + suffix, other)
        self.assertEqual([b["source"] for b in blocks], ["First paragraph.", "Last one."])

    def test_a_translation_streams_and_ends(self):
        hub = self.hub(MOCK_REPLY_TRANSLATE="1")
        status, answer = start(hub)
        self.assertEqual(status, 200)
        self.assertEqual(answer["events"][0]["type"], "start")
        self.assertEqual(len(answer["events"][0]["blocks"]), len(m.PARTS))
        events, _ = drain(hub, answer["id"], answer["next"], "done")
        ends = {e["id"]: e["text"] for e in events if e["type"] == "end"}
        self.assertEqual(ends["1"], "设置发布检查清单")
        self.assertEqual(len(ends), len(m.PARTS))
        self.assertEqual(events[-1]["type"], "done")

    def test_a_cancel_lets_it_go(self):
        hub = self.hub(MOCK_REPLY_TRANSLATE="1")
        _, answer = start(hub)
        status, _ = post(hub, {"id": answer["id"], "cancel": True})
        self.assertEqual(status, 200)
        status, gone = post(hub, {"id": answer["id"], "after": 0})
        self.assertEqual((status, gone.get("code")), (404, "translation_gone"))
        self.assertEqual(hub.get("/mock/reply_translate")["cancels"], 1)

    def test_stall_stops_partway(self):
        hub = self.hub(MOCK_REPLY_TRANSLATE="stall")
        _, answer = start(hub)
        events, after = drain(hub, answer["id"], answer["next"], "never", seconds=4)
        self.assertEqual(sum(e["type"] == "end" for e in events), m.STALL_AFTER)
        self.assertTrue(any(e["type"] == "delta" and e["id"] == str(m.STALL_AFTER + 1) for e in events))
        self.assertFalse(any(e["type"] == "done" for e in events))

    def test_old_answers_the_whole_translation(self):
        hub = self.hub(MOCK_REPLY_TRANSLATE="old")
        status, answer = start(hub)
        self.assertEqual(status, 200)
        self.assertNotIn("id", answer)
        self.assertTrue(answer["text"].startswith("## 设置发布检查清单"))

    def test_off_leaves_the_route_out(self):
        hub = self.hub()
        _, answer = start(hub)
        self.assertNotIn("events", answer or {})


if __name__ == "__main__":
    unittest.main()
