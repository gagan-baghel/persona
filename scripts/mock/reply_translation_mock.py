"""A reply translated block by block as the model writes it (#20662; the hub's side is #20453, docs/protocol/protocol.md
the `/api/v1/translate/message` `stream` row), for the apps' Translate under a reply.

MOCK_REPLY_TRANSLATE=1: Persona's conversation ends with an English reply (a heading, a paragraph with code and a link, a
nested list, a quote, a table and a code block), and an Agents chat of its own on the MacBook has the same reply. The
replies carry `text_lang` as the hub sets it (#21695): another Agents chat ends with a Chinese reply ("zh"), which an app
in Chinese offers Translate for only in its menus.
POST /api/v1/translate/message answers as the assistant manager does: `{text, target, stream: true}` with the reply's
blocks at once; `{id, after}` with what the "model" wrote since the cursor (a few characters every 40 ms after 300 ms),
held until there is something or for 1.5 s; `{id, cancel: true}` stops it, and an unknown or stopped id is 404
`translation_gone`. That reply translates into Chinese; any other text one block per plain paragraph, "【译】" first.
=stall: the model stops partway (four blocks done, the fifth's first words) and the polls hold, so a screenshot catches a
translation still coming. =old: an older hub, which ignores `stream` and answers the whole translation, `{text}`.
GET /mock/reply_translate: what was asked (`starts`, `polls`, `cancels`). Made-up content.
"""
import os
import re
import threading
import time
import uuid

MODE = os.environ.get("MOCK_REPLY_TRANSLATE", "")
HELP = ("MOCK_REPLY_TRANSLATE=1|stall|old  An English reply in Persona's conversation and an Agents chat, translated "
        "block by block by POST /api/v1/translate/message (stall: stops partway; old: the whole translation) (#20662)")

SESSION = "a1f3c2d4-0000-4000-8000-000000020662"
QUESTION = "How do I release this?"
# A reply already in Chinese, with English terms in it (#21695): the hub marks it "zh".
SESSION_ZH = "a1f3c2d4-0000-4000-8000-000000021695"
QUESTION_ZH = "发布前还要做什么？"  # i18n-ignore: made-up chat content
REPLY_ZH = ("发布前先在分支上跑一遍 `npm run build`，确认所有 test 都通过，再请一位 reviewer 看一下改动。\n\n"  # i18n-ignore: made-up chat content
            "- 小改动只需要一位 reviewer。\n- 构建失败就推迟到下周四。\n\n做完我会把截图发给你。")  # i18n-ignore: made-up chat content

# (kind, prefix, source, translation, cont): every prefix + source, then SUFFIX, give the reply back exactly.
PARTS = [
    ("heading", "## ", "Set up the release checklist", "设置发布检查清单", "   "),
    ("paragraph", "\n\n", "Run `npm run build` first, then open [the deploy guide](https://example.com/deploy) and follow its steps.",
     "先运行 `npm run build`，然后打开[部署指南](https://example.com/deploy)并按步骤操作。", None),
    ("item", "\n\n- ", "Check that **every test** passes on the branch.", "确认分支上**所有测试**都通过。", "  "),
    ("item", "\n- ", "Ask a reviewer to read the change.", "请一位评审读一下改动。", "  "),
    ("item", "\n  - ", "Small changes need one reviewer.", "小改动只需要一位评审。", "    "),
    ("quote", "\n\n> ", "Ship on Thursday unless the build is red.", "除非构建失败，否则周四发布。", "> "),
    ("cell", "\n\n| ", "Step", "步骤", None),
    ("cell", " | ", "Owner", "负责人", None),
    ("cell", " |\n|---|---|\n| ", "Build", "构建", None),
    ("cell", " | ", "Release team", "发布小组", None),
]
SUFFIX = " |\n\n```sh\nnpm run build && npm test\n```\n"
REPLY = "".join(prefix + source for _, prefix, source, _, _ in PARTS) + SUFFIX

FIRST_TOKEN = 0.3  # seconds before the model's first words
PACE = 0.04  # seconds between pieces
PIECE = 3  # characters a piece
HOLD = 1.5  # the longest a poll is held
STALL_AFTER = 4  # =stall: blocks done before the model stops

_lock = threading.Lock()
_jobs = {}
_asked = {"starts": 0, "polls": 0, "cancels": 0}


def layout(text):
    """The blocks of text, the suffix, and each block's translation."""
    if text == REPLY:
        blocks, translations = [], {}
        for i, (kind, prefix, source, translation, cont) in enumerate(PARTS):
            block = {"id": str(i + 1), "kind": kind, "prefix": prefix, "source": source}
            if cont:
                block["cont"] = cont
            blocks.append(block)
            translations[block["id"]] = translation
        return blocks, SUFFIX, translations
    # Plain paragraphs only: code, tables, headings, lists and quotes stay in the prefixes, untranslated.
    blocks, translations, last = [], {}, 0
    for m in re.finditer(r"[^\n](?:[^\n]|\n(?!\n))*", text):
        source = m.group(0).rstrip()
        if not source or source.lstrip().startswith(("```", "|", "#", "-", "*", ">", "$", "<")) or source.startswith("    "):
            continue
        block = {"id": str(len(blocks) + 1), "kind": "paragraph", "prefix": text[last:m.start()], "source": source}
        blocks.append(block)
        translations[block["id"]] = "【译】" + source
        last = m.start() + len(source)
    return blocks, text[last:], translations


def pieces(blocks, translations):
    """What the model writes, in order: each block's translation in pieces, then its end."""
    out = []
    for n, block in enumerate(blocks):
        text = translations[block["id"]]
        chunks = [text[i:i + PIECE] for i in range(0, len(text), PIECE)]
        if MODE == "stall" and n >= STALL_AFTER:
            out += [{"type": "delta", "id": block["id"], "text": c} for c in chunks[:2]]
            return out, False
        out += [{"type": "delta", "id": block["id"], "text": c} for c in chunks]
        out.append({"type": "end", "id": block["id"], "text": text})
    return out, True


def _take(job):
    """Moves what the model wrote by now into the job's events."""
    written = int((time.time() - job["started"] - FIRST_TOKEN) / PACE) + 1
    while job["taken"] < min(written, len(job["pieces"])):
        job["events"].append(job["pieces"][job["taken"]])
        job["taken"] += 1
    if job["finishes"] and job["taken"] == len(job["pieces"]) and job["events"][-1]["type"] != "done":
        job["events"].append({"type": "done"})


def translate_message(h, req):
    try:
        body = req.json()
    except ValueError:
        return h.send_json({"error": "bad request"}, 400)
    jid = body.get("id")
    if jid:
        with _lock:
            job = _jobs.get(jid)
            if job is None:
                return h.send_json({"error": "That translation has ended. Ask for it again.", "code": "translation_gone"}, 404)
            if body.get("cancel"):
                _asked["cancels"] += 1
                del _jobs[jid]
                return h.send_json({"id": jid, "events": [], "next": int(body.get("after") or 0)})
            _asked["polls"] += 1
        after = int(body.get("after") or 0)
        until = time.time() + HOLD
        while True:
            with _lock:
                _take(job)
                if len(job["events"]) > after or time.time() >= until or jid not in _jobs:
                    events, nxt = job["events"][after:], len(job["events"])
                    break
            time.sleep(0.015)
        return h.send_json({"id": jid, "events": events, "next": nxt})
    text, target = body.get("text") or "", body.get("target") or "zh-Hans"
    if not text.strip():
        return h.send_json({"error": "The reply is empty."}, 400)
    blocks, suffix, translations = layout(text)
    if MODE == "old" or not body.get("stream"):
        whole = "".join(b["prefix"] + translations[b["id"]] for b in blocks) + suffix
        return h.send_json({"text": whole})
    jid = uuid.uuid4().hex
    script, finishes = pieces(blocks, translations)
    start = {"type": "start", "target": target, "blocks": blocks, "suffix": suffix}
    with _lock:
        _asked["starts"] += 1
        _jobs[jid] = {"events": [start], "pieces": script, "finishes": finishes, "taken": 0, "started": time.time()}
        if not blocks:
            _jobs[jid]["events"].append({"type": "done"})
        events = list(_jobs[jid]["events"])
    return h.send_json({"id": jid, "events": events, "next": len(events)})


def register(d):
    d.help(HELP)
    if not MODE:
        return
    hub = d.hub
    hub.ITEMS[hub.ASK1] = hub.ITEMS[hub.ASK1] + [hub.it("user", "text", 2, text=QUESTION), hub.it("assistant", "text", 1, text=REPLY, text_lang="en")]
    hub.ITEMS[SESSION] = [hub.it("user", "text", 6, text=QUESTION), hub.it("assistant", "text", 5, text=REPLY, text_lang="en")]
    hub.SESSIONS.append(hub.sess("macbook", SESSION, "Release checklist", "/Users/me/code/weather", "done", "unread", "weather", 1,
                                 "reply-tr", 23, 5, "Ship on Thursday unless the build is red."))
    hub.ITEMS[SESSION_ZH] = [hub.it("user", "text", 8, text=QUESTION_ZH), hub.it("assistant", "text", 7, text=REPLY_ZH, text_lang="zh")]
    hub.SESSIONS.append(hub.sess("macbook", SESSION_ZH, "发布前检查", "/Users/me/code/weather", "done", "read", "weather", 1,  # i18n-ignore: made-up chat content
                                 "reply-zh", 24, 7, "做完我会把截图发给你。"))  # i18n-ignore: made-up chat content
    d.route("POST", "/api/v1/translate/message", translate_message)
    d.route("GET", "/mock/reply_translate", lambda h, req: h.send_json(dict(_asked, running=len(_jobs))))

    def reset():
        with _lock:
            _jobs.clear()
            _asked.update(starts=0, polls=0, cancels=0)

    d.on_reset(reset)
