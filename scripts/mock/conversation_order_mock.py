"""The user's own order of the Assistant's conversations (#12017, #23285; docs/design/DESIGN_SYSTEM.md "Arranging
conversations in place"): GET /api/v1/assistant names `conversation_order` when there is one (the hub leaves an empty
one out), and PUT takes it as the hub's profile_write.go does: ids trimmed, empty and repeated ones dropped, an invalid
one refused with 400 and nothing changed, `[]` back to activity time. Another manager's assistant has no order here.

MOCK_CONVERSATION_ORDER=1 keeps what the clients write, empty at first; =<id>,<id>,... starts with that order (those
conversations listed first); =old is a hub from before it: no order on GET, and a PUT answers without one, which a
client must not take for a saved move; =fail refuses every write that sends an order (500). GET /mock/conversation_order
says the order now and how many writes came.
"""
import os
import re

MODE = os.environ.get("MOCK_CONVERSATION_ORDER", "")
HELP = ("MOCK_CONVERSATION_ORDER=1|<id>,<id>,...|old|fail  the Assistant's own conversation order (#23285): kept from "
        "PUT /api/v1/assistant (=1), started with those ids, a hub from before it (=old), every write refused (=fail)")
SESSION_ID = re.compile(r"^[A-Za-z0-9._-]{1,128}$")  # the hub's validSessionID
STATE = {"order": [], "writes": 0}


def seed():
    named = [] if MODE in ("1", "old", "fail") else MODE.split(",")
    STATE.update(order=normalize(named) or [], writes=0)


def normalize(ids):
    """The order as the hub keeps it, or None for one the hub refuses."""
    if not isinstance(ids, list):
        return None
    out = []
    for raw in ids:
        if not isinstance(raw, str):
            return None
        one = raw.strip()
        if not one:
            continue
        if not SESSION_ID.match(one):
            return None
        if one not in out:
            out.append(one)
    return out


def wrap(hub):
    """GET /api/v1/assistant (and the answer to any PUT) names the order, as the hub's assistant response does."""
    state = hub.assistant_state
    if getattr(state, "_conversation_order", False):
        return

    def assistant_state(space="", archived=False):
        out = state(space, archived)
        out.pop("conversation_order", None)
        if not space and STATE["order"] and MODE != "old":
            out["conversation_order"] = list(STATE["order"])
        return out

    assistant_state._conversation_order = True
    hub.assistant_state = assistant_state


def put(d, h, req):
    hub = d.hub
    if hub.assistant_for_manager(h) is not None:
        return False  # another manager's assistant: no order here
    try:
        body = req.json()
    except ValueError:
        return False
    if not isinstance(body, dict) or "conversation_order" not in body:
        return False
    STATE["writes"] += 1
    if MODE == "fail":
        return h.send_json({"error": "the mock refuses conversation order writes (MOCK_CONVERSATION_ORDER=fail)"}, 500)
    if MODE == "old":
        return False  # the hub's own PUT, which does not know the field
    order = normalize(body["conversation_order"])
    if order is None:
        return h.send_json({"error": "invalid conversation id in manual order", "code": "bad_request"}, 400)
    STATE["order"] = order
    if set(body) - {"conversation_order"}:
        return False  # the other fields as the hub's own PUT answers them (with the order in its answer)
    return h.send_json(hub.assistant_state())


def register(d):
    d.help(HELP)
    if not MODE:
        return
    seed()
    wrap(d.hub)
    d.route("PUT", r"/api/v1/assistant", lambda h, req: put(d, h, req))
    d.route("GET", r"/mock/conversation_order", lambda h, req: h.send_json(dict(STATE)))
    d.on_reset(seed)
