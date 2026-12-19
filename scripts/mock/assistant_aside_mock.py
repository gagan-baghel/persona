"""Assistant side chats (docs/protocol/protocol.md "Assistant side chats"), with MOCK_SIDE_SESSIONS=1.

The hub lists `assistant_aside` while it folds sides (the default MOCK_SIDE_FOLD), and
POST /api/v1/assistant/conversations/{id}/aside makes a read-only side chat of an assistant chat: an assistant row
with origin "aside", its chat as origin_ref and parent_agent_id (so mock_hub's fold puts it in the chat's Side sessions),
whose first message is the question behind the side chat's note and whose reply has come in. No new MOCK_* switch.
"""
import uuid

TITLES = {"zh-Hans": "分支会话", "ja": "子セッション"}


def aside_route(h, req, hub):
    if not hub.SIDE_FOLD:
        return False
    body = req.json()
    parent = next((s for s in hub.ASSISTANT if s["session_id"] == req.match["id"]), None)
    if parent is None or parent.get("origin") == "aside":
        return h.send_json({"error": "This conversation can't have a side chat.", "code": "aside_unsupported"}, 409) or True
    text = (body.get("text") or "").strip()
    if not text:
        return h.send_json({"error": "Write the question for the side chat.", "code": "aside_text_required"}, 400) or True
    new = str(uuid.uuid4())
    title = TITLES.get(body.get("lang"), "Side chat")
    hub.ITEMS[new] = [
        hub.it("user", "text", 0, text='<persona-context kind="context" title="%s">This is a read-only side chat the user '
               'opened beside their assistant conversation.</persona-context>\n\n%s' % (title, text)),
        hub.it("assistant", "text", 0, text="The release Agent is waiting for review; nothing else is blocked. "
               "Send this to the main chat if you want it to follow up."),
    ]
    side = dict(hub.assistant_sess(new, text[:40], 0, "The release Agent is waiting for review."),
                machine_id=parent["machine_id"], origin="aside", origin_ref=parent["session_id"],
                parent_agent_id=parent["session_id"])
    hub.ASSISTANT.insert(0, side)
    hub.push_machine(parent["machine_id"])
    return h.send_json({"session_id": new}) or True


def register(d):
    hub = d.hub
    d.help("MOCK_SIDE_SESSIONS=1  also lists `assistant_aside`: \"Ask on the side…\" on an assistant chat makes a "
           "read-only side chat folded under it (docs/protocol/protocol.md \"Assistant side chats\")")
    d.feature("assistant_aside", when=lambda: bool(hub.SIDE_FOLD))
    d.route("POST", r"/api/v1/assistant/conversations/(?P<id>[^/]+)/aside", lambda h, req: aside_route(h, req, hub))
