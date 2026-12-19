"""The weekly review for the web's pages (#19127, docs/assistant/weekly-review.md).

MOCK_WEEKLY_REVIEW=1 lists module.weekly-review and serves the spec's review (spec/fixtures/weekly-review/cases.json,
"ready, one page of every kind") with its meeting booked tomorrow at 15:30: GET /api/v1/weekly-reviews and …/{id},
POST …/{id}/meeting (a time books it, the document, skip, or call: Call me now sets its call ringing), and GET / PUT
/api/v1/weekly-review/settings (on, with call). GET /mock/weekly_review?call=<ringing|answered|missed|ended|notified|>
sets the booked time's call (empty: none yet).
"""
import copy
import json
import os
from datetime import datetime, timedelta

HELP = "MOCK_WEEKLY_REVIEW=1  a ready weekly review with its meeting booked (GET /mock/weekly_review?call=<state>)"
CASES = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "..", "spec", "fixtures", "weekly-review", "cases.json")
CALLS = ("ringing", "answered", "missed", "ended", "notified")
STATE = {"review": None, "settings": None}


def fixture(prefix):
    with open(CASES, encoding="utf-8") as f:
        cases = json.load(f)["cases"]
    return copy.deepcopy(next(c["expected"]["value"] for c in cases if c["name"].startswith(prefix)))


def tomorrow_at(hour, minute):
    t = (datetime.now().astimezone() + timedelta(days=1)).replace(hour=hour, minute=minute, second=0, microsecond=0)
    return t.isoformat(timespec="seconds")


def fresh():
    review = fixture("ready, one page of every kind")
    slots = [tomorrow_at(10, 0), tomorrow_at(14, 0), tomorrow_at(16, 30)]
    review["meeting"] = {"state": "booked", "at": tomorrow_at(15, 30), "todo_id": "todo_0a1b2c3d4e5f6a7b", "minutes": 30, "slots": slots}
    settings = fixture("settings: the defaults")
    settings.update(enabled=True, call="ring")
    STATE.update(review=review, settings=settings)


def summary(r):
    return {k: r[k] for k in ("id", "state", "from", "to", "version", "title", "updated_at") if k in r}


def get_reviews(h, req):
    return h.send_json({"reviews": [summary(STATE["review"])]}) or True


def get_review(h, req):
    if req.match["id"] != STATE["review"]["id"]:
        return h.send_json({"error": "no such review"}, 404) or True
    return h.send_json(STATE["review"]) or True


def pick(h, req):
    r = STATE["review"]
    if req.match["id"] != r["id"]:
        return h.send_json({"error": "no such review"}, 404) or True
    try:
        body = req.json()
    except ValueError:
        return h.send_json({"error": "bad body"}, 400) or True
    m = r["meeting"]
    choice = body.get("choice")
    if choice == "call":
        if m.get("state") != "booked" or m.get("call") in ("ringing", "answered"):
            return h.send_json({"error": "A call rings or is on, or no meeting is booked.", "code": "busy"}, 409) or True
        m["call"] = "ringing"
    elif choice == "slot" and body.get("at"):
        r["meeting"] = {**m, "state": "booked", "at": body["at"]}
        r["meeting"].pop("call", None)
    elif choice in ("document", "skip"):
        r["meeting"] = {"state": "document" if choice == "document" else "skipped", "minutes": m.get("minutes", 30), "slots": m.get("slots", [])}
    else:
        return h.send_json({"error": "bad choice"}, 400) or True
    return h.send_json(r) or True


def get_settings(h, req):
    return h.send_json(STATE["settings"]) or True


def put_settings(h, req):
    try:
        body = req.json()
    except ValueError:
        return h.send_json({"error": "bad body"}, 400) or True
    STATE["settings"] = {**STATE["settings"], **body}
    return h.send_json(STATE["settings"]) or True


def set_call(h, req):
    call = (req.query.get("call") or [""])[0]
    m = STATE["review"]["meeting"]
    if call in CALLS:
        m["call"] = call
    else:
        m.pop("call", None)
    return h.send_json({"meeting": m}) or True


def register(d):
    d.help(HELP)
    if os.environ.get("MOCK_WEEKLY_REVIEW") != "1":
        return
    fresh()
    d.feature("module.weekly-review")
    d.route("GET", "/api/v1/weekly-reviews", get_reviews)
    d.route("GET", r"/api/v1/weekly-reviews/(?P<id>[^/]+)", get_review)
    d.route("POST", r"/api/v1/weekly-reviews/(?P<id>[^/]+)/meeting", pick)
    d.route("GET", "/api/v1/weekly-review/settings", get_settings)
    d.route("PUT", "/api/v1/weekly-review/settings", put_settings)
    d.route("GET", "/mock/weekly_review", set_call)
    d.on_reset(fresh)
