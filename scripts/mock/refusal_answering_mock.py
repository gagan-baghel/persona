"""An upstream refusal whose fallback model keeps answering (#24276): MOCK_MODEL_FALLBACK=answering.

MOCK_MODEL_FALLBACK=1 (mock_hub.py, #2528) is the fallback that then wasn't there (a 404 after the refusal). This value
is the common case: Claude Code moved the session from Opus 5.5 to Opus 5 after a refusal and Opus 5 answers. The review
Agent (a terminal session) and the main conversation (headless) each have a reply on Opus 5.5, then a message, the
refusal record (Item.model_refusal) and the reply on Opus 5; both sessions carry Session.model_fallback, no turn error.
Moved out of mock_hub.py under the switch freeze (scripts/mock/mock_hub_switches.txt).
"""
import os

HELP = ("MOCK_MODEL_FALLBACK=answering  After an upstream refusal Opus 5 answers in place of Opus 5.5, in the review "
        "Agent (terminal) and the main conversation (#24276)")

ORIGINAL = "claude-opus-5-5"
FALLBACK = "claude-opus-5"


def register(d):
    d.help(HELP)
    if os.environ.get("MOCK_MODEL_FALLBACK") != "answering":
        return
    hub = d.hub
    refusal = {
        "subtype": "model_refusal_fallback", "original_model": ORIGINAL, "fallback_model": FALLBACK,
        "category": "frontier_llm", "scope": "session",
        "explanation": "This request was blocked as our automated systems flagged that it may violate the provider's terms "
                       "on developing competing model products. To learn more, visit https://example.com/legal/terms.",
        "text": "Opus 5.5's safeguards flagged this session. Opus 5 is answering instead, or you can edit and retry with "
                "Opus 5.5. Send feedback with /feedback or learn more: https://example.com/help/8106465\n\n"
                "Details: `[frontier_llm]`",
    }
    chats = (
        (hub.REVIEW, "看一下 PR #42 新加的鉴权中间件", "我先读了中间件的入口：请求先过 token 校验，再查会话。",
         "token 过期那段也查一下", "过期判断用的是服务器时间，误差在 30 秒内，没有问题。"),
        (hub.ASK1, "帮我看看 PR #42 的鉴权改动", "改动集中在中间件：先校验 token，再查会话。",
         "过期的 token 会怎么处理？", "过期的 token 会直接返回 401，前端会跳回登录页。"),
    )
    for sid, ask, said, again, answer in chats:
        hub.ITEMS[sid] = hub.ITEMS.get(sid, []) + [
            hub.it("user", "text", 12, text=ask),
            hub.it("assistant", "text", 11, text=said, model=ORIGINAL),
            hub.it("user", "text", 3, text=again),
            hub.it("system", "notice", 2.9, text=refusal["text"], model_refusal=dict(refusal)),
            hub.it("assistant", "text", 2.5, text=answer, model=FALLBACK),
        ]
        for s in hub.SESSIONS + hub.ASSISTANT:
            if s["session_id"] == sid:
                s.update(model_fallback=dict(refusal), status="done", state="idle", last_text=answer,
                         updated_at=hub.ago(minutes=2.5))
