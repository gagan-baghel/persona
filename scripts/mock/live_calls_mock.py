"""The calls going on now on the owner's devices (#21320; server/internal/assistant/livecalls/live_calls.go), a
domain of scripts/mock/mock_domains.py.

GET /api/v1/assistant/live-calls answers {"calls": [...]}, as the manager lists them for a device that is not on any of
them (here false). MOCK_LIVE_CALLS=1 puts the owner's iPhone on a call in the main conversation, started three minutes
ago. POST /api/v1/assistant/live-calls/{id}/end does what the manager and the phone would: the call is marked ending
and the live_calls message names it in end, and two seconds later, the phone having hung up, it is gone (another
live_calls). GET /mock/live_calls?on=1|0 puts the call back or takes it off, telling every open page.
"""
import os
import threading

HELP = "MOCK_LIVE_CALLS=1  the owner's iPhone is on a call in the main conversation (GET /api/v1/assistant/live-calls; GET /mock/live_calls?on=1|0)"
HUB = None  # mock_hub.py's globals (mock_domains.Hub), from register
CALLS = []
HANG_UP_AFTER = 2.0  # seconds the phone takes to hang up once asked


def phone_call():
    return {"id": "voice-mockphone", "kind": "voice", "device": {"id": "dev_phone", "name": "iPhone", "kind": "phone"},
            "machine_id": HUB.ASSISTANT_CONFIG["machine_id"], "session_id": HUB.ASSISTANT_CONFIG["main"],
            "started_at": HUB.ago(minutes=3)}


def tell(end=None):
    msg = {"type": "live_calls"}
    if end:
        msg["end"] = end
    HUB.broadcast(msg)


def listed(h, req):
    return h.send_json({"calls": CALLS})


def end(h, req):
    cid = req.match["id"]
    call = next((c for c in CALLS if c["id"] == cid), None)
    if call is None:
        return h.send_json({"error": "This call isn't going on anymore.", "code": "live_call_not_found"}, 404)
    call["ending"] = True
    tell([cid])

    def hung_up():
        CALLS[:] = [c for c in CALLS if c["id"] != cid]
        tell()

    threading.Timer(HANG_UP_AFTER, hung_up).start()
    h.send_response(204)
    h.end_headers()
    return True


def control(h, req):
    on = (req.query.get("on") or ["1"])[0] == "1"
    CALLS[:] = [phone_call()] if on else []
    tell()
    return h.send_json({"calls": CALLS})


def reset():
    CALLS[:] = [phone_call()] if os.environ.get("MOCK_LIVE_CALLS") else []


def register(d):
    global HUB
    HUB = d.hub
    d.help(HELP)
    d.route("GET", "/api/v1/assistant/live-calls", listed)
    d.route("POST", r"/api/v1/assistant/live-calls/(?P<id>[^/]+)/end", end)
    d.route("GET", "/mock/live_calls", control)
    d.on_reset(reset)
    reset()
