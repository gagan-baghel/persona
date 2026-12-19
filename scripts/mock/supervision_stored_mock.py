"""Supervision digests the hub stored (#29529), a domain of scripts/mock/mock_domains.py.

MOCK_SUPERVISION_STORED=1: a Persona conversation other than the main one (the dinner plan, ASK3) ends with three
background supervision rounds; the main conversation keeps quiet rounds out of sight. The first two
digests were too long to deliver whole, so the conversation holds what the hub sends instead
(server/internal/assistant/event_payload_relay.go budgetSupervisionEvent): a provenance block with the relay id, the
digest's header, and a one-line system-event summary whose excerpt is the first 512 bytes of the rest. The first
excerpt holds one whole task of two; the second's task line has a field no client reads. The third is a whole digest with
one task's two signals grouped (prompt_context_dedup). =roles also turns on collaboration roles
(GET /api/v1/assistant `collaboration_roles`), so the clients draw each round as the Supervision role's card.
MOCK_SUPERVISION_STORED_ROUND=<n>[,<n>…] keeps only those rounds (1-based), so a phone screen can show one opened round
at the conversation's end. Synthetic text, reserved example names only.
"""
import json
import os

HELP = ("MOCK_SUPERVISION_STORED=1|roles  The dinner-plan Persona conversation ends with stored supervision digests: one that "
        "reads as tasks, one with a task line no client reads, and a grouped digest (#29529); =roles with collaboration roles on")
MODE = os.environ.get("MOCK_SUPERVISION_STORED", "")
ON = MODE in ("1", "roles")
ROUNDS = {int(n) for n in os.environ.get("MOCK_SUPERVISION_STORED_ROUND", "").split(",") if n.strip().isdigit()}

HEADER = ("📋 督办：你派出去的任务有 {count} 个要你处理\n"  # i18n-ignore: the hub's digest frame (assistant/supervise.md)
          "（这是 Persona 的督办消息，不是用户发的。你督办自己派出的任务。）\n"  # i18n-ignore
          '<persona-supervision level="triage" />')
EXCERPT_BYTES = 512


def _report(steps):
    return "   它说：\n" + "\n".join(f"   第 {i} 步完成：示例检查通过，结果写在示例报告里。" for i in range(1, steps + 1))  # i18n-ignore


def _utf8_prefix(text, limit):
    data = text.encode("utf-8")
    if len(data) <= limit:
        return text
    end = limit
    while end > 0 and (data[end] & 0xC0) == 0x80:
        end -= 1
    return data[:end].decode("utf-8")


def stored(relay, event, count, rest):
    """The text the hub delivers for a stored digest: Go's JSON (no spaces; <, > and & escaped)."""
    header = HEADER.format(count=count)
    summary = json.dumps({
        "title": header.split("\n")[0], "source": "supervision", "status": "update",
        "excerpt": _utf8_prefix(rest.strip(), EXCERPT_BYTES), "event_id": event, "expand_event": {"id": event},
    }, ensure_ascii=False, separators=(",", ":"))
    summary = summary.replace("<", "\\u003c").replace(">", "\\u003e").replace("&", "\\u0026")
    provenance = json.dumps({"kind": "supervision", "relay_id": relay}, separators=(",", ":"))
    return f'<persona-context kind="message-source" title="">\n{provenance}\n</persona-context>\n{header}\n\n{summary}'


READABLE = "\n\n".join([
    "1. 任务「整理发布说明」（todo_task_release，signal=idle+report，来源对话：「本周发布」（conv-example-release））："  # i18n-ignore
    "Agent 停下了，但没做完；停下前它主动向你汇报说做完了（同一轮，合成这一条）；在 MacBook session_id=c3d4e5f6\n"  # i18n-ignore
    "   验收标准用 todo_get 取原文\n" + _report(40),
    "2. 任务「补齐网络层的单元测试」（todo_task_tests，signal=stalled）：40 分钟没有进展\n   验收标准：未记录",  # i18n-ignore
])
# A field no client reads yet ("priority" is made up) keeps the whole line from reading as a task.
UNREADABLE = ("1. 任务「整理发布说明」（todo_task_release，signal=report，priority=high）：Agent 主动向你汇报：进度\n"  # i18n-ignore
              "   验收标准用 todo_get 取原文\n" + _report(40))  # i18n-ignore
GROUPED = "\n".join([
    HEADER.format(count=1),
    "",
    "1. 任务「整理发布说明」（todo_task_release，来源对话：「本周发布」（conv-example-release））：",  # i18n-ignore
    "   - signal=idle+report：Agent 停下了，但没做完；停下前它主动向你汇报说做完了（同一轮，合成这一条）；在 MacBook session_id=c3d4e5f6",  # i18n-ignore
    "   验收标准用 todo_get 取原文",  # i18n-ignore
    "   它说：",  # i18n-ignore
    "   发布说明的草稿写好了。",  # i18n-ignore
    "",
    "   - signal=report：Agent 主动向你汇报：进度",  # i18n-ignore
    "",
    "   它说：",  # i18n-ignore
    "   还差最后一节的链接。",  # i18n-ignore
])


def items(hub):
    """Three background rounds: the digest, a check, the round's quiet end."""
    out = []
    rounds = [
        ("relay-mock-stored-1", stored("relay-mock-stored-1", "event_" + "1" * 32, 2, READABLE), "示例任务已核对，等它补完最后一步。"),  # i18n-ignore
        ("relay-mock-stored-2", stored("relay-mock-stored-2", "event_" + "2" * 32, 1, UNREADABLE), "进度已记下。"),  # i18n-ignore
        ("relay-mock-grouped", GROUPED, "两条进展都看过了。"),  # i18n-ignore
    ]
    rounds = [r for n, r in enumerate(rounds, 1) if not ROUNDS or n in ROUNDS]
    for i, (_, text, summary) in enumerate(rounds):
        at = 0.9 - i * 0.25
        out.append(hub.it("user", "text", at, text=text, source={"kind": "supervision"},
                          injected={"kind": "system", "state": "supervise", "level": "triage",
                                    "line": "督办：你派出去的任务要你处理"}))  # i18n-ignore
        out += hub.tool("mcp__persona__supervision_finish", {"visibility": "silent", "summary": summary},
                        json.dumps({"visibility": "silent", "summary": summary}, ensure_ascii=False), at - 0.05)
    return out


def with_roles(hub):
    """GET /api/v1/assistant says collaboration roles are on, as the hub's assistant response does when they are."""
    state = hub.assistant_state
    if getattr(state, "_supervision_roles", False):
        return

    def assistant_state(space="", archived=False):
        return {**state(space, archived), "collaboration_roles": True}

    assistant_state._supervision_roles = True
    hub.assistant_state = assistant_state


def register(d):
    d.help(HELP)
    if not ON:
        return
    hub = d.hub
    hub.ITEMS[hub.ASK3] = hub.ITEMS[hub.ASK3] + items(hub)
    if MODE == "roles":
        with_roles(hub)
