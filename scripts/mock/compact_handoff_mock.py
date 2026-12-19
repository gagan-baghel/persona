"""A to-do continued from one Agent to another with a compact handoff, a domain of scripts/mock/mock_domains.py.

With MOCK_COMPACT_HANDOFF=1 the release-notes Agent on the MacBook (RELEASE, "整理发布说明", linked to the to-do
todo_weather) starts with a message that carries a compact handoff, from an earlier Codex session of the same work:
the engine-switch block (server/internal/prompts/agents/engine_handoff_message.md) with `handoff_id` and `todo_id`.
The apps draw a "Handoff" divider above that message; opening it reads the saved record from
GET /api/v1/todos/todo_weather/handoffs (assistantwire.TodoContextHandoff): the summary, the delivery receipt, the
token budget, the source and target models and three source transcript ranges, the middle one omitted. Each range
opens through the session items read the hub already answers (GET /api/v1/sessions/macbook/<earlier>/items with
from_seq / through_seq), so the earlier session's items are numbered 1..10 as the hub numbers a session's own items;
that session is not listed, as a predecessor released from the to-do is not. Whatever another switch put in the
release-notes transcript is replaced. GET /mock/reset puts both transcripts back. Made-up data for screenshots of the
iPhone's compact handoff panel; scripts/mock/test_compact_handoff_mock.py drives it.
"""
import copy
import os

HELP = ("MOCK_COMPACT_HANDOFF=1  the release-notes Agent (macbook) starts from a compact handoff of an earlier Codex "
        "session: its Handoff divider opens the saved record (GET /api/v1/todos/todo_weather/handoffs) with summary, "
        "budget, models and source transcript ranges")
HUB = None  # mock_hub.py's globals (mock_domains.Hub), from register

TODO = "todo_weather"
MACHINE = "macbook"
EARLIER = "019a7c0e-0000-7000-8000-000000001305"  # the Codex session the work started in; not listed
HANDOFF_ID = "hof_release_notes_13"
OPERATION_ID = "5f0c1a2b-0000-4000-8000-000000001305"
SOURCE_MODEL = "gpt-5.5"
TARGET_MODEL = "claude-opus-5-5"

SUMMARY = ("接着整理天气 App 1.3 版的发布说明。\n"
           "已经做完：从 1.2 以来的 14 个提交归成了三类（主屏幕小组件、网络层的重试和测试、夜间模式的图标），"
           "中文初稿在 docs/release-notes/1.3.md。\n"
           "还没做：按功能分三段定稿，再出一份英文版。\n"
           "用户说过：先写中文版，英文版等中文定稿再翻。")
MESSAGE = "接着把 1.3 版的发布说明写完，中英文各一份。"

# The earlier session's items as the record's three ranges cut them: (from_seq, to_seq, omitted).
RANGES = [(1, 4, False), (5, 6, True), (7, 10, False)]
BUDGET = {"limit_tokens": 32000, "reserved_tokens": 6000, "kept_tokens": 21400, "omitted_items": 2}

STATE = {"earlier": [], "release": []}  # the transcripts as made, for /mock/reset


def esc(v):
    """An attribute value as the node's template escapes it."""
    return str(v).replace("&", "&amp;").replace('"', "&quot;").replace("<", "&lt;").replace(">", "&gt;")


def block():
    """The handoff block in front of the release-notes Agent's first message (engine_handoff_message.md)."""
    attrs = ('kind="engine-switch" title="Handoff" from="codex" to="claude" model="%s" handoff_id="%s" todo_id="%s"'
             % (esc(TARGET_MODEL), esc(HANDOFF_ID), esc(TODO)))
    return "<persona-context %s>\n%s\n</persona-context>\n\n" % (attrs, SUMMARY)


def earlier_items():
    """The Codex session's transcript, numbered from 1 like a session's own items."""
    it, tool = HUB.it, HUB.tool
    files = "\n".join(" Sources/Weather/%s | %d +++--" % (f, n) for f, n in (
        ("Widget/HourlyTimeline.swift", 48), ("Widget/RainChance.swift", 21), ("API/Retry.swift", 36),
        ("API/Client.swift", 12), ("Theme/NightIcons.swift", 9)))
    files += "\n 5 files changed, 98 insertions(+), 28 deletions(-)"
    out = ([it("user", "text", 120, text="把 1.3 版的改动整理成发布说明，按功能分段，中英文各一份。")]
           + tool("Bash", {"command": "git log --oneline v1.2..HEAD"},
                  "a1b2c3d 小组件按小时刷新时间线\n9f8e7d6 降雨概率改成百分比\n5c4b3a2 网络层请求失败自动重试\n1d2e3f4 夜间模式的图标换成高对比度版本", 118)
           + [it("assistant", "text", 116, text="从 1.2 到现在有 14 个提交，归成三类：主屏幕小组件、网络层的重试和测试、夜间模式的图标。")]
           + tool("Bash", {"command": "git diff --stat v1.2..HEAD"}, files, 112)
           + [it("user", "text", 100, text="先写中文版，英文版等中文定稿再翻。")]
           + tool("Write", {"file_path": "/Users/me/code/weather/docs/release-notes/1.3.md", "content": "# 天气 1.3\n"},
                  "Wrote docs/release-notes/1.3.md (38 lines)", 96)
           + [it("assistant", "text", 92, text="中文初稿写好了，在 docs/release-notes/1.3.md，按功能分了三段。")])
    for n, x in enumerate(out, 1):
        x["seq"] = n
    return out


def release_items():
    """The release-notes Agent's transcript: the message with the handoff, its work, its answer (the row's
    last_text)."""
    it, tool = HUB.it, HUB.tool
    return ([it("user", "text", 50, text=block() + MESSAGE)]
            + tool("Read", {"file_path": "/Users/me/code/weather/docs/release-notes/1.3.md"},
                   "# 天气 1.3\n\n## 主屏幕小组件\n## 网络层\n## 夜间模式", 40)
            + tool("Write", {"file_path": "/Users/me/code/weather/docs/release-notes/1.3.en.md",
                             "content": "# Weather 1.3\n"}, "Wrote docs/release-notes/1.3.en.md (36 lines)", 20)
            + [it("assistant", "text", 3, text="发布说明整理好了，按功能分了三段，中英文各一份。")])


def source_range(start, end, omitted):
    r = {"machine_id": MACHINE, "session_id": EARLIER, "agent": "codex", "from_seq": start, "to_seq": end,
         "item_count": end - start + 1}
    if omitted:
        r["omitted"] = True
    return r


def record():
    """The saved handoff as GET /api/v1/todos/{id}/handoffs lists it (assistantwire.TodoContextHandoff)."""
    return {
        "id": HANDOFF_ID, "operation_id": OPERATION_ID, "todo_id": TODO,
        "source_machine": MACHINE, "source_session": EARLIER, "source_launcher": "codex", "source_agent": "codex",
        "target_machine": MACHINE, "target_session": HUB.RELEASE, "target_launcher": "claude", "target_agent": "claude",
        "source_ranges": [source_range(*r) for r in RANGES],
        "strategy": "fresh_full_summary", "generator": "deterministic_v2", "summary": SUMMARY, "missing_sources": [],
        "delivery_status": "accepted", "created_at": HUB.ago(minutes=51), "updated_at": HUB.ago(minutes=50),
        "delivered_at": HUB.ago(minutes=50),
        "source_model": SOURCE_MODEL, "target_model": TARGET_MODEL, "budget": dict(BUDGET),
    }


def handoffs(h, req):
    """GET /api/v1/todos/{id}/handoffs (and /tasks/…): the record for todo_weather, none for another known to-do."""
    tid = req.match.group("id")
    if tid == TODO:
        return h.send_json({"handoffs": [record()]})
    if any(t.get("id") == tid for t in HUB.TODOS):
        return h.send_json({"handoffs": []})
    return False


def put_back():
    HUB.ITEMS[EARLIER] = copy.deepcopy(STATE["earlier"])
    HUB.ITEMS[HUB.RELEASE] = copy.deepcopy(STATE["release"])


def register(d):
    global HUB
    HUB = d.hub
    d.help(HELP)
    if os.environ.get("MOCK_COMPACT_HANDOFF") != "1":
        return
    STATE.update(earlier=earlier_items(), release=release_items())
    put_back()
    d.route("GET", r"/api/v1/(?:todos|tasks)/(?P<id>[^/]+)/handoffs", handoffs)
    d.on_reset(put_back)
