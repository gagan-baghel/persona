"""Auto Rename on request (#32843): the `agent_autoname` feature and POST /api/v1/sessions/{mid}/{sid}/autoname
(docs/protocol/protocol.md "Naming an Agent on request") over the mock's Agent sessions.

MOCK_AGENT_AUTONAME=1 answers after a short wait with a made-up name, published through the sessions push before the
answer as the hub does; `slow` holds the answer 20 s (to look at "Renaming…"); any of the route's error codes
(`no_dialogue`, `model_failed`, `renamed_meanwhile`, …) refuses with that code. GET /mock/agent-autoname?mode=<mode>
switches at runtime; /mock/reset puts the titles back.
"""

import os
import time

MODE = os.environ.get("MOCK_AGENT_AUTONAME", "")

# The words the hub sends in the request's language (server/internal/i18n/locales/*/assistant-agent_naming.json).
ERRORS = {
    "no_dialogue": (409, False, {
        "zh": "这个 Agent 还没有对话内容，暂时起不了名字",  # i18n-ignore: the hub's own words, mirrored for the mock
        "en": "This agent has no conversation to name it from yet",
        "ja": "このAgentにはまだ名前の元になる会話がありません",
    }),
    "model_failed": (502, True, {
        "zh": "连不上命名用的模型，请重试",  # i18n-ignore: the hub's own words, mirrored for the mock
        "en": "The naming model could not be reached. Try again",
        "ja": "名前付け用のモデルに接続できませんでした。もう一度お試しください",
    }),
    "renamed_meanwhile": (409, False, {
        "zh": "起名期间这个 Agent 已被改名，已保留新改的名字",  # i18n-ignore: the hub's own words, mirrored for the mock
        "en": "This agent was renamed while its name was being written. The new name was kept",
        "ja": "名前を生成している間にこのAgentの名前が変更されました。変更後の名前をそのまま使います",
    }),
    "model_not_configured": (409, False, {
        "zh": "还没有可用于命名的模型：在 设置 › 模型配置 为「信息筛选」选一个",  # i18n-ignore: the hub's own words
        "en": "No model is set up for naming. Choose one for Sorting in Settings › Model configuration",
        "ja": "名前付けに使えるモデルがありません。設定 › モデル構成で「仕分け」のモデルを選んでください",
    }),
}

# What the model "answers" for the mock's Agents; anything else gets its title with a prefix.
NAMES = {
    "a1f3c2d4-0000-4000-8000-000000000001": "天气小组件：主屏幕三种尺寸",  # i18n-ignore: mock data
    "a1f3c2d4-0000-4000-8000-000000000002": "网络层单元测试补齐",  # i18n-ignore: mock data
    "a1f3c2d4-0000-4000-8000-000000000003": "博客迁移 Astro：图片与旧链接",  # i18n-ignore: mock data
    "a1f3c2d4-0000-4000-8000-000000000004": "/orders 慢查询排查",  # i18n-ignore: mock data
    "a1f3c2d4-0000-4000-8000-000000000005": "HEIC 照片同步与转码",  # i18n-ignore: mock data
    "a1f3c2d4-0000-4000-8000-000000000006": "审查 PR #42：登录重定向",  # i18n-ignore: mock data
    "a1f3c2d4-0000-4000-8000-000000000007": "菜谱网站全文搜索",  # i18n-ignore: mock data
    "a1f3c2d4-0000-4000-8000-000000000008": "整理 2.4 版发布说明",  # i18n-ignore: mock data
}


def register(d):
    d.help("MOCK_AGENT_AUTONAME=1|slow|<error code>  Auto Rename on request, POST …/autoname (#32843)")
    if not MODE:
        return
    hub = d.hub
    state = {"mode": MODE, "titles": {}}
    d.feature("agent_autoname")

    def reset():
        for s in hub.SESSIONS:
            if s["session_id"] in state["titles"]:
                s["title"] = state["titles"][s["session_id"]]
        state["titles"].clear()
        state["mode"] = MODE

    d.on_reset(reset)

    def switch(h, req):
        mode = (req.query.get("mode") or [""])[0]
        if mode not in ("1", "slow") and mode not in ERRORS:
            return h.send_json({"error": "mode is 1, slow or one of " + ", ".join(ERRORS)}, 400)
        state["mode"] = mode
        return h.send_json({"mode": mode})

    def lang(h):
        tag = (h.headers.get("Accept-Language") or "").lower()
        return "en" if tag.startswith("en") else "ja" if tag.startswith("ja") else "zh"

    def autoname(h, req):
        mid, sid = req.match["mid"], req.match["sid"]
        s = next((x for x in hub.SESSIONS if x["machine_id"] == mid and x["session_id"] == sid), None)
        if s is None:
            return h.send_json({"error": "not found", "code": "not_found", "retryable": False}, 404)
        if s.get("assistant"):
            return h.send_json({"error": "Persona names its own conversations. Auto Rename is for agents",
                                "code": "assistant_session", "retryable": False}, 400)
        mode = state["mode"]
        time.sleep(20 if mode == "slow" else 1.5)
        if mode in ERRORS:
            status, retryable, words = ERRORS[mode]
            return h.send_json({"error": words[lang(h)], "code": mode, "retryable": retryable}, status)
        title = NAMES.get(sid) or "Named · " + (s.get("title") or sid[:8])
        changed = s.get("title") != title
        state["titles"].setdefault(sid, s.get("title"))
        s["title"] = title
        hub.push_machine(mid)  # every client gets the name before the answer, as from the hub
        return h.send_json({"ok": True, "title": title, "title_source": "auto", "changed": changed})

    d.route("GET", "/mock/agent-autoname", switch)
    d.route("POST", r"/api/v1/sessions/(?P<mid>[^/]+)/(?P<sid>[^/]+)/autoname", autoname)
