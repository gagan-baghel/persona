"""A message Claude Code took back before answering it (#24231), a domain of scripts/mock/mock_domains.py.

Esc on a turn Claude has not answered yet makes Claude Code take the turn back: the message stays in its transcript with
nothing after it, and its words go back into Claude's input box. The node sees both and marks the message's items
`withdrawn` (proto.Item.Withdrawn); the session is idle again, and the transcript's history token moves, so the apps
read the chat again (docs/protocol/protocol.md "Withdrawn messages").

MOCK_WITHDRAWN=1:
  POST /api/v1/sessions/{mid}/{sid}/interrupt   (Interrupt in an app) on a session whose newest message of the owner's
      has nothing after it: that message's items become withdrawn, the session goes idle, the history token moves.
      A message with anything after it (a reply, the "interrupted" notice) is left alone and the request goes on to
      the built-in answer, as before.
  GET /mock/withdraw?mid=&sid=   the same without an interrupt request (Esc pressed in the terminal). 409 when the
      newest message has something after it, 404 for an unknown session.
"""
import os
from datetime import datetime, timezone

ON = os.environ.get("MOCK_WITHDRAWN") == "1"
HELP = "MOCK_WITHDRAWN=1  Interrupt (or GET /mock/withdraw) takes back the newest unanswered message, as Claude Code does on Esc (#24231)"
SESSION_PATH = r"/api/v1/sessions/([^/]+)/([^/]+)/interrupt"


def line_of(item):
    """The transcript line an item came from: its id before '#'."""
    return (item.get("id") or "").split("#")[0]


def unanswered(items):
    """The line of the newest message of the owner's when nothing but that message's own items follows it, else None."""
    last = next((i for i in range(len(items) - 1, -1, -1)
                 if items[i].get("role") == "user" and items[i].get("kind") == "text"
                 and not items[i].get("queued") and not items[i].get("wake")), None)
    if last is None or items[last].get("withdrawn"):
        return None
    line = line_of(items[last])
    if not line or any(line_of(x) != line for x in items[last + 1:]):
        return None
    return line


def withdraw(hub, mid, sid):
    """Marks the newest unanswered message of the session withdrawn. Returns (answer, status)."""
    session = next((s for s in hub.SESSIONS + hub.ASSISTANT if s["machine_id"] == mid and s["session_id"] == sid), None)
    if session is None:
        return {"error": "Session not found"}, 404
    items = hub.ITEMS.get(sid, [])
    line = unanswered(items)
    if line is None:
        return {"error": "The newest message has a reply or a notice after it"}, 409
    for x in items:
        if line_of(x) == line:
            x["withdrawn"] = True
    n = sum(1 for x in items if x.get("withdrawn"))
    token = hub.HISTORY_NOW["token"].split(".w")[0] + ".w%d" % n
    hub.HISTORY_NOW["token"] = token
    now = datetime.now(timezone.utc).isoformat().replace("+00:00", "Z")
    session.update(state="idle", status="idle", updated_at=now, state_since=now, rev=(session.get("rev") or 0) + 1)
    hub.push_machine(mid)
    last = items[-1]["seq"] if items else 0
    for out, subs in list(hub.LIVE):  # the token moved: the apps read the chat again
        if sid in subs:
            try:
                out({"type": "items", "machine_id": mid, "session_id": sid, "items": [], "history": token,
                     "from_seq": last, "to_seq": last})
            except OSError:
                pass
    return {"ok": True, "withdrawn": line}, 200


def register(d):
    d.help(HELP)
    if not ON:
        return

    def on_interrupt(h, req):
        mid, sid = req.match.group(1), req.match.group(2)
        answer, status = withdraw(d.hub, mid, sid)
        if status != 200:
            return False  # answered, or unknown: the built-in answer, as before
        return h.send_json({"ok": True}, 200)

    def on_withdraw(h, req):
        mid, sid = req.query.get("mid", [""])[0], req.query.get("sid", [""])[0]
        answer, status = withdraw(d.hub, mid, sid)
        return h.send_json(answer, status)

    d.route("POST", SESSION_PATH, on_interrupt)
    d.route("GET", r"/mock/withdraw", on_withdraw)
