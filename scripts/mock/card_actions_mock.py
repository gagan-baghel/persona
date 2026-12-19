"""A task decision's card as the hub declares it (#24198, #24224; spec/fixtures/card-actions): MOCK_CARD_ACTIONS=1.

Every open to-do's ask gets `card` (`card_class` and the ordered `actions`) as the hub's projection works it out
(server/internal/assistant/todo/projection/decision_card.go): Later, and Don't handle disabled while no decision review
waits; a decision answered on its row (two labelled options) also Ask in main chat while the decision is still the
owner's (open, its review needing them, its round not dismissed) and Write another answer. Without the switch the asks
carry no card, as from a hub before #24198, and the clients keep their own rules.

The network tests' Agent also waits on two cards whose actions changed (#24221): the manager's check on an Agent
repeating one tool (Skip and its two options, no typed answer) and a command its task's supervisor holds (read-only).
"""
import os

HELP = ("MOCK_CARD_ACTIONS=1  every to-do's open ask carries the card the hub declares (card_class and actions: later, "
        "dismiss, ask_in_main, write_other), as decision_card.go works it out; the network tests' Agent also has a "
        "tool-loop check and a card its supervisor holds (#24224)")


def decision_card(todo):
    """The card of `todo`'s open ask, as DecisionCard declares it; None without an ask."""
    ask = todo.get("ask")
    if not ask:
        return None
    review = todo.get("decision_review")
    dismiss = {"key": "dismiss"}
    if not review:
        dismiss["disabled"] = True
    card = {"actions": [{"key": "later"}, dismiss]}
    if ask.get("outcome") != "decide":
        return card
    card["card_class"] = "answer"
    labelled = [o for o in ask.get("options") or [] if (o.get("label") or "").strip()]
    if len(labelled) < 2:
        return card
    sup = todo.get("supervision") or {}
    dismissed = bool(review and review.get("dismissal_id"))
    if todo.get("done_at") is None and sup.get("state") == "needs_user" and not dismissed and ask.get("verdict"):
        card["actions"].append({"key": "ask_in_main"})
    card["actions"].append({"key": "write_other"})
    return card


def register(d):
    d.help(HELP)
    if os.environ.get("MOCK_CARD_ACTIONS") != "1":
        return
    listed = d.hub.sorted_todos

    def with_cards():
        out = listed()
        for todo in out:
            card = decision_card(todo)
            if card is not None:
                todo["ask"]["card"] = card
        return out

    d.hub.sorted_todos = with_cards

    def add_cards():
        hub = d.hub
        have = {x["id"] for x in hub.INTERACTIONS}
        base = {"machine_id": "macbook", "session_id": hub.TESTS, "session_title": "补齐网络层的单元测试",
                "cwd": "/Users/me/code/weather"}
        cards = [
            dict(base, id="ix_tool_loop", kind="question", created_at=hub.ago(minutes=1.5), tool_name="persona_tool_loop",
                 no_hand_back=True, can_cancel=True,
                 questions=[{"question": "这个 Agent 连续 12 次调用了同一个工具（Bash: swift test），要让它停下来吗？",
                             "header": "工具循环", "multi_select": False,
                             "options": [{"label": "停下来", "description": "Agent 收到停止的指示"},
                                         {"label": "让它继续", "description": "这一轮不再提醒"}]}]),
            dict(base, id="ix_held_bash", kind="permission", created_at=hub.ago(minutes=1.2), tool_name="Bash",
                 delegating=True, tool_input={"command": "swift test --parallel", "description": "跑网络层的测试"}),
        ]
        hub.INTERACTIONS.extend(c for c in cards if c["id"] not in have)

    add_cards()
    d.on_reset(add_cards)
