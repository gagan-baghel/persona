"""An urgent call ringing the web in the mock hub (#20818, docs/assistant/urgent-call.md "Who rings"), a domain of
scripts/mock/mock_domains.py. MOCK_URGENT_RING=1: Settings › Notifications shows Urgent calls › Ring computers too
(ring_computers in the settings), and GET /mock/urgent_ring?state=ringing|answered|declined|missed|cancelled[&kind=review]
sets the call `call_ring` and tells every open page what the manager would (urgent_call with its state), so the web
shows the incoming call, its end, or "Answered on another device". GET /api/v1/assistant/calls/call_ring reads it, and a
POST …/call_ring/state answers as the manager does: the first answer has it, a later one gets 409. A review call
(kind=review, #19127) names the review (MOCK_WEEKLY_REVIEW's, ?review=<id> for another) and its ten minutes
(max_seconds), as the hub's GET does.
"""
import os

HUB = None  # mock_hub.py's globals (mock_domains.Hub), from register
RING = {}


def ring_call():
    if not RING:
        base = HUB.URGENT_CALL
        RING.update(dict(base, id="call_ring", title="云账单扣费失控", state="ringing", attempt=1, kind="urgent",
                         created_at=HUB.ago(minutes=0), rang_at=HUB.ago(minutes=0)))
    return RING


def tell(state):
    c = ring_call()
    HUB.broadcast({"type": "urgent_call", "id": c["id"], "state": state, "conversation": c["conversation_id"]})


def control(h, req):
    c = ring_call()
    state = (req.query.get("state") or ["ringing"])[0]
    kind = (req.query.get("kind") or ["urgent"])[0]
    c.update(state=state, kind=kind, title="本周回顾 · 约 6 分钟" if kind == "review" else "云账单扣费失控")
    if kind == "review":
        c.update(review=(req.query.get("review") or ["2026-W49"])[0], max_seconds=600)
    else:
        c.pop("review", None)
        c.pop("max_seconds", None)
    tell(state)
    return h.send_json({"call": c})


def read(h, req):
    return h.send_json(ring_call())


def report(h, req):
    c = ring_call()
    want = (req.json() or {}).get("state", "")
    if want == "answered" and c["state"] != "ringing":
        return h.send_json({"error": "state", "code": "state"}, 409)
    c["state"] = want
    tell(want)
    return h.send_json(c)


def register(d):
    global HUB
    HUB = d.hub
    d.help("MOCK_URGENT_RING=1  an urgent call that rings the web: GET /mock/urgent_ring?state=ringing|answered|declined|missed|cancelled[&kind=review] (call_ring), and Urgent calls › Ring computers too in Settings › Notifications")
    if os.environ.get("MOCK_URGENT_RING") != "1":
        return
    HUB.URGENT["settings"]["ring_computers"] = True
    d.route("GET", "/mock/urgent_ring", control)
    d.route("GET", r"/api/v1/assistant/calls/call_ring", read)
    d.route("POST", r"/api/v1/assistant/calls/call_ring/state", report)
    d.on_reset(lambda: RING.clear())
