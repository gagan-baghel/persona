"""Watching for You in the mock hub (#21594; server/internal/assistant/externalsources/external_watches_routes.go),
a domain of scripts/mock/mock_domains.py: GET /api/v1/assistant/watches, POST …/{id}/pause and …/{id}/resume, and
DELETE …/{id}, each change pushed to every socket as assistant_watches, as the hub does.

MOCK_WATCHES=1 lists four made-up watches in the request's language (Accept-Language: en, ja, else zh-Hans, as the
mock's other words): mail from a sender with a keyword (standing, notify), a chat keyword (standing, wake, with the
owner's instruction), a one-time pull request watch that already matched, and a paused feed watch in a space.
MOCK_WATCHES=empty lists none. Pause, resume and delete change them until the mock stops or GET /mock/reset; pausing
the matched one-time watch answers 409 watch_already_completed, an unknown id 404 watch_not_found.
"""
import os
from datetime import datetime, timedelta, timezone
from urllib.parse import unquote

HELP = ("MOCK_WATCHES=1|empty  Watching for You lists four made-up watches in the request's language, pause, resume and "
        "delete change them and push assistant_watches (1), or none (empty) (#21594)")
HUB = None  # mock_hub.py's globals (mock_domains.Hub), from register

# The hub's plain-language labels (server/internal/i18n/locales/*/assistant-external_watches.json) and the fixture's
# own made-up titles and names.
WORDS = {
    "en": {"t1": "Mail from Alice about invoices", "t2": "Billing questions in the team chat",
           "t3": "Checks on the release pull request", "t4": "Price drops on the travel feed",
           "mail": "Mail · Inbox", "lark": "Lark chat · Team chat", "github": "GitHub · example/weather-app · PR #42",
           "sub": "Subscription · feeds.example.com", "from": "From {}", "kw": "Keywords: {}", "any": "Any new update",
           "notify": "Notify me directly", "wake": "Ask Persona to read and follow up",
           "standing": "Always on until turned off", "once": "Once",
           "active": "Watching", "paused": "Paused", "completed": "Triggered", "travel": "Travel",
           "do": "Summarize who asked and what they need"},
    "zh-Hans": {"t1": "Alice 发来的发票邮件", "t2": "团队群里的账单问题",  # i18n-ignore: mock data
                "t3": "发布 PR 的检查结果", "t4": "旅行订阅里的降价",  # i18n-ignore: mock data
                "mail": "邮件 · 收件箱", "lark": "飞书聊天 · 团队群", "github": "GitHub · example/weather-app · PR #42",  # i18n-ignore: mock data
                "sub": "订阅 · feeds.example.com", "from": "发件人：{}", "kw": "关键词：{}", "any": "有新动态时",  # i18n-ignore: mock data
                "notify": "直接发通知", "wake": "让助手读了再跟进",  # i18n-ignore: mock data
                "standing": "一直有效，直到关掉", "once": "只触发一次",  # i18n-ignore: mock data
                "active": "正在盯", "paused": "已暂停", "completed": "已触发", "travel": "旅行",  # i18n-ignore: mock data
                "do": "总结是谁问的、需要什么"},  # i18n-ignore: mock data
    "ja": {"t1": "Aliceからの請求書メール", "t2": "チームチャットの請求に関する質問",  # i18n-ignore: mock data
           "t3": "リリースPRのチェック結果", "t4": "旅行フィードの値下げ情報",  # i18n-ignore: mock data
           "mail": "メール · 受信トレイ", "lark": "Larkチャット · チーム", "github": "GitHub · example/weather-app · PR #42",  # i18n-ignore: mock data
           "sub": "購読 · feeds.example.com", "from": "送信元：{}", "kw": "キーワード：{}",  # i18n-ignore: mock data
           "any": "新しい更新があったとき", "notify": "直接通知する", "wake": "アシスタントが確認して対応する",  # i18n-ignore: mock data
           "standing": "オフにするまでずっと有効", "once": "1 回のみ",  # i18n-ignore: mock data
           "active": "見守り中", "paused": "一時停止", "completed": "通知済み", "travel": "旅行",  # i18n-ignore: mock data
           "do": "誰が何を求めているかをまとめる"},  # i18n-ignore: mock data
}
ORDER = {"active": 0, "paused": 1, "completed": 2}
STATE = {}  # id -> status; register and the reset fill it


def fill():
    STATE.clear()
    if os.environ.get("MOCK_WATCHES") == "1":
        STATE.update({"watch_mock_mail": "active", "watch_mock_chat": "active", "watch_mock_pr": "completed",
                      "watch_mock_feed": "paused"})


def lang(h):
    """The request's language, as the hub reads Accept-Language."""
    first = (h.headers.get("Accept-Language") or "").split(",")[0].strip().lower()
    return "en" if first.startswith("en") else "ja" if first.startswith("ja") else "zh-Hans"


def view(wid, language):
    """One watch as GET /api/v1/assistant/watches lists it (assistantwire.ExternalWatchView)."""
    w = WORDS[language]
    now = datetime.now(timezone.utc)

    def at(hours):
        return (now - timedelta(hours=hours)).strftime("%Y-%m-%dT%H:%M:%SZ")

    base = {
        "watch_mock_mail": dict(title=w["t1"], source="mail", source_label=w["mail"], source_detail=w["mail"].split(" · ")[-1],
                                senders=["Alice"], keywords=["invoice"], on_match="notify", one_shot=False,
                                trigger_count=3, last_triggered_at=at(2)),
        "watch_mock_chat": dict(title=w["t2"], source="lark", source_label=w["lark"], source_detail=w["lark"].split(" · ")[-1],
                                keywords=["billing"], on_match="wake", instruction=w["do"], one_shot=False,
                                trigger_count=1, last_triggered_at=at(26)),
        "watch_mock_pr": dict(title=w["t3"], source="github", source_label=w["github"],
                              source_detail="example/weather-app · PR #42", on_match="notify", one_shot=True,
                              trigger_count=1, last_triggered_at=at(3)),
        "watch_mock_feed": dict(title=w["t4"], source="subscription", source_label=w["sub"], source_detail="feeds.example.com",
                                keywords=["Tokyo"], on_match="notify", one_shot=False, trigger_count=0,
                                space="travel", space_label=w["travel"]),
    }[wid]
    parts = [base["source_label"]]
    if base.get("senders"):
        parts.append(w["from"].format(", ".join(base["senders"])))
    if base.get("keywords"):
        parts.append(w["kw"].format(", ".join(base["keywords"])))
    if len(parts) == 1:
        parts.append(w["any"])
    status = STATE[wid]
    return dict(base, id=wid, match_summary=" · ".join(parts), on_match_label=w[base["on_match"]],
                lifecycle_label=w["once" if base["one_shot"] else "standing"], status=status, status_label=w[status],
                created_at=at(120), updated_at=at(1))


def listing(language):
    views = sorted((view(wid, language) for wid in STATE), key=lambda v: ORDER.get(v["status"], len(ORDER)))
    counts = {k: sum(1 for v in views if v["status"] == k) for k in ORDER}
    counts["total"] = len(views)
    return {"watches": views, "counts": counts}


def push():
    HUB.broadcast({"type": "assistant_watches"})


def route(h, req):
    if req.path == "/api/v1/assistant/watches":
        if req.method != "GET":
            return h.send_json({"error": "method not allowed"}, 405) or True
        return h.send_json(listing(lang(h))) or True
    wid, action = unquote(req.match[1]), req.match[2]
    if wid not in STATE:
        return h.send_json({"error": "watch_not_found", "code": "watch_not_found"}, 404) or True
    if req.method == "DELETE" and not action:
        del STATE[wid]
        push()
        h.send_response(204)
        h.end_headers()
        return True
    if req.method != "POST" or not action:
        return h.send_json({"error": "method not allowed"}, 405) or True
    if action == "/pause":
        if STATE[wid] == "completed":
            return h.send_json({"error": "watch_already_completed", "code": "watch_already_completed"}, 409) or True
        changed = STATE[wid] != "paused"
        STATE[wid] = "paused"
    else:
        changed = STATE[wid] != "active"
        STATE[wid] = "active"
    if changed:
        push()
    return h.send_json({"watch": view(wid, lang(h))}) or True


def register(d):
    global HUB
    HUB = d.hub
    d.help(HELP)
    if not os.environ.get("MOCK_WATCHES"):
        return
    fill()
    d.on_reset(fill)
    d.route(("GET", "POST", "DELETE"), r"/api/v1/assistant/watches(?:/([^/]+)(/pause|/resume)?)?", route)
