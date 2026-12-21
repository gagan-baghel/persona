"""The assistant's online meetings at any provider: upcoming, join now, bookings (schema/wire/meetings.schema.json; the
web's Meetings page, docs/web/web.md "Meetings", Online meetings).

MOCK_MEETINGS=1 lists the `meetings_join` feature and answers its routes, with one made-up provider ("feishu"); any other
value names the join mode to start with (MOCK_MEETINGS=waiting). Off, the hub answers as one from before.

  GET    /api/v1/meetings/upcoming?days=&from=  the owner's meetings from now (or `from`) for `days` days (14, at most 38):
                                                 one going on now, a weekday standup, two weekly series (one private), a
                                                 one-off that overlaps one of them and one later; each with booking_id and
                                                 overlaps as the hub marks them. calendar= sets the provider's state:
                                                 ready, empty, needs_grant, grant_pending, unavailable, failed (502
                                                 calendar_failed), off (409 meetings_off), forbidden (403)
  POST   /api/v1/meetings/calendar-grant        a made-up authorization link; ready `grant_after` seconds (3) later
  POST   /api/v1/meetings/join                  by event_id or input (a /j/<9 digits> link or 9 digits, else 400
                                                 invalid_request), then by `join`: joined (a recording by the "lark"
                                                 device), waiting, failed (`reason`, in the request's language, with the
                                                 hub's retryable and action), passcode (2468 joins)
  GET    /api/v1/meetings/joins/{id}            the join as it is now; 404 not_found for one the hub does not follow
  DELETE /api/v1/meetings/joins/{id}            stops a wait (state cancelled; joined with cancel=late: the meeting began first)
  GET    /api/v1/meetings/bookings              the bookings by their next meeting (after bookings_delay seconds)
  POST   /api/v1/meetings/bookings              books an event (repeat once or series) or a typed meeting at `start`
  DELETE /api/v1/meetings/bookings/{id}?repeat=  cancels a booking that covers what repeat says (else 409
                                                 booking_changed; none: 400): the bookings left
  POST   /api/v1/meetings/bookings/{id}/skip    skips a series' next meeting (or the one event_id names)

GET /mock/meetings?calendar=…&join=…&reason=…&delay=<s>&grant_after=<s>&feature=0|1&bookings=none|series|overlap|elsewhere&start=1
&bookings_delay=<s>&titles=long&cancel=late sets the mode (bookings=series books the standup series; overlap adds a
booked one-off that overlaps a booked series meeting; elsewhere books a typed meeting whose join already waits; start=1 starts every waiting meeting; titles=long gives two
meetings long titles that start alike) and answers it with what was asked so far. Each meeting carries the scope of the
booking that covers it (booking_repeat), whether it is first of its overlaps (overlap_first) and the assistant's join of
it (join_state: waiting from 5 minutes before a booked one starts; joined for one joined now). /mock/reset puts the defaults
back. Every refusal has the hub's body, {"error": <its words in the request's language>, "code": <MeetingsErrorCode>}.
"""
import functools
import json
import os
import re
import threading
import time
import uuid
from datetime import datetime, timedelta, timezone
from pathlib import Path
from urllib.request import Request, urlopen

HELP = ("MOCK_MEETINGS=1|<join mode>  the assistant joins and books online meetings at any provider "
        "(/api/v1/meetings/…; GET /mock/meetings?calendar=&join=&bookings=)")
ENV = os.environ.get("MOCK_MEETINGS", "")
HUB = None  # mock_hub.py's globals (mock_domains.Hub), from register

PROVIDER = "feishu"
CALENDARS = ("ready", "empty", "needs_grant", "grant_pending", "unavailable", "failed", "off", "forbidden")
JOINS = ("joined", "waiting", "failed", "passcode")
PRESETS = ("none", "series", "overlap", "elsewhere")
PASSCODE = "2468"
GRANT_LINK = "https://accounts.example.com/oauth/v1/device/verify?user_code=ABCD-EFGH"
# What a failed join offers, as the hub decides it: (retryable, action), and the provider's reason words' key.
OFFERS = {
    "password_required": (True, "passcode"), "password_wrong": (True, "passcode"), "no_permission": (True, "provider_settings"),
    "meeting_not_found": (False, "none"), "not_started_timeout": (False, "none"), "agents_not_allowed": (True, "none"),
    "bot_busy": (True, "none"), "meeting_full": (True, "none"), "join_failed": (True, "none"),
}
REFUSALS = {
    "invalid_request": (400, "err_input"), "forbidden": (403, "forbidden"), "meetings_off": (409, "err_off"),
    "booking_changed": (409, "err_changed"), "unavailable": (503, "err_unavailable"),
    "not_found": (404, "err_not_found"), "calendar_failed": (502, "err_calendar"),
    "calendar_grant_unavailable": (503, "err_grant_unavailable"),
}
LOCK = threading.Lock()
CATALOG = Path(__file__).resolve().parents[2] / "server" / "internal" / "i18n" / "locales"


def defaults():
    return {"feature": True, "calendar": "ready", "join": ENV if ENV in JOINS else "joined", "reason": "agents_not_allowed",
            "delay": 0.0, "grant_after": 3.0, "granted_at": 0.0, "grant_open": False, "bookings_delay": 0.0,
            "titles": "", "cancel": ""}


MODE = defaults()
ASKED = []  # join and booking requests, in order
JOINS_NOW = {}  # join id -> {"state", "title", "give_up_at", "started", "recording"}
BOOKINGS = {}  # booking id -> booking
MADE = []  # the recordings the joins made
JOINED_EVENTS = {}  # event id -> the state of the join asked now for it (waiting, joined)
GEN = [0]  # moves on with every reset: a join answered after a reset (its delay outlived it) changes nothing


@functools.lru_cache(maxsize=None)
def catalog(lang, name):
    return json.loads((CATALOG / lang / name).read_text(encoding="utf-8"))


def lang_of(h):
    tag = (h.headers.get("Accept-Language") or "en").split(",")[0].strip().lower()
    return "zh-Hans" if tag.startswith("zh") else "ja" if tag.startswith("ja") else "en"


def refuse(h, code):
    status, key = REFUSALS[code]
    return h.send_json({"error": catalog(lang_of(h), "hub-meetings.json")[key], "code": code}, status) or True


def reason_words(h, reason):
    words = catalog(lang_of(h), "hub-meeting_join.json")
    return words.get(f"reason_{reason}", words["reason_join_failed"])


def iso(t):
    return t.astimezone(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def local_day(days, hour, minute=0):
    """`days` days after today at hour:minute in this computer's time zone."""
    today = datetime.now().astimezone().replace(hour=0, minute=0, second=0, microsecond=0)
    return (today + timedelta(days=days)).replace(hour=hour, minute=minute)


def calendar(horizon_days=120):
    """The owner's made-up meetings: (event, series) dicts with aware datetimes, from yesterday on."""
    now = datetime.now().astimezone().replace(second=0, microsecond=0)
    slot = now - timedelta(minutes=now.minute % 30)
    out = [{"event_id": "live_customer_call_0", "title": "Customer call", "start": slot, "end": slot + timedelta(hours=1),
            "organizer_name": "Alex Doe", "series": "", "display": "123 456 789"}]
    for d in range(0, horizon_days):
        day = local_day(d, 0)
        if day.weekday() < 5:
            start = local_day(d, 10)
            out.append({"event_id": "standup_%s" % int(start.timestamp()), "title": "Team standup", "start": start,
                        "end": start + timedelta(minutes=15), "is_organizer": True, "series": "standup_0", "display": "234 567 891"})
        if d % 7 == 2:
            start = local_day(d, 14)
            out.append({"event_id": "review_%s" % int(start.timestamp()), "title": "Design review", "start": start,
                        "end": start + timedelta(hours=1), "organizer_name": "Riley Chen", "series": "review_0", "display": "345 678 912"})
        if d % 7 == 1:
            start = local_day(d, 16)
            out.append({"event_id": "oneonone_%s" % int(start.timestamp()), "title": "1:1 with Jordan", "start": start,
                        "end": start + timedelta(minutes=30), "organizer_name": "Jordan Lee", "private": True,
                        "series": "oneonone_0", "display": "456 789 123"})
    out.append({"event_id": "vendor_demo_0", "title": "Vendor demo", "start": local_day(2, 14, 30), "end": local_day(2, 15, 30),
                "organizer_name": "Sam Park", "series": "", "display": "567 891 234"})
    out.append({"event_id": "quarterly_planning_0", "title": "Quarterly planning", "start": local_day(9, 13),
                "end": local_day(9, 15), "is_organizer": True, "series": "", "display": "678 912 345"})
    if MODE.get("titles") == "long":
        prefix = "Cross-team planning review for the spring release and the partner launch"
        out.append({"event_id": "long_a_0", "title": prefix + ": mobile", "start": local_day(1, 11), "end": local_day(1, 12),
                    "organizer_name": "Riley Chen", "series": "", "display": "789 123 456"})
        out.append({"event_id": "long_b_0", "title": prefix + ": web", "start": local_day(1, 12), "end": local_day(1, 13),
                    "organizer_name": "Riley Chen", "series": "", "display": "891 234 567"})
    return sorted(out, key=lambda e: (e["start"], e["event_id"]))


def event_by_id(event_id):
    return next((e for e in calendar() if e["event_id"] == event_id), None)


def covering(e):
    """The booking that covers event e: its own once booking, or its series' (unless it skipped e)."""
    for b in BOOKINGS.values():
        if b.get("event_id") == e["event_id"] or (b["repeat"] == "series" and e["series"] and b.get("series") == e["series"]
                                                  and e["event_id"] not in b["skipped"]):
            return b
    return None


def next_of(b, now):
    """A booking's next meeting: (start, end, event_id) or None."""
    if b.get("typed_start"):
        start = b["typed_start"]
        return (start, start + timedelta(hours=1), "") if start + timedelta(hours=1) > now else None
    for e in calendar():
        if e["end"] <= now:
            continue
        if b["repeat"] == "series" and e["series"] == b["series"] and e["event_id"] not in b["skipped"]:
            return e["start"], e["end"], e["event_id"]
        if b["repeat"] == "once" and e["event_id"] == b.get("event_id"):
            return e["start"], e["end"], e["event_id"]
    return None


def booking_view(b, now):
    out = {"id": b["id"], "provider": PROVIDER, "repeat": b["repeat"], "source": b["source"], "created_at": iso(b["created"])}
    for key in ("title", "meeting_display"):
        if b.get(key):
            out[key] = b[key]
    if b.get("private"):
        out["private"] = True
    nxt = next_of(b, now)
    if nxt:
        out["next"] = {"start": iso(nxt[0]), "end": iso(nxt[1]), **({"event_id": nxt[2]} if nxt[2] else {})}
        if nxt[0] - timedelta(minutes=5) <= now:
            out["next"]["join_id"] = "join-" + b["id"]
            out["next"]["join_state"] = "waiting"
        others = [o for o in BOOKINGS.values() if o["id"] != b["id"]]
        lap = [(o["id"], n) for o in others if (n := next_of(o, now)) and n[0] < nxt[1] and nxt[0] < n[1]]
        if lap:
            out["overlaps"] = [i for i, _ in lap]
            out["overlap_first"] = all((nxt[0], b["seq"]) < (n[0], BOOKINGS[i]["seq"]) for i, n in lap)
    return out


def bookings_view():
    now = datetime.now().astimezone()
    views = [booking_view(b, now) for b in BOOKINGS.values()]
    return sorted(views, key=lambda v: (v.get("next", {}).get("start", "9999"), v["created_at"]))


def occurrence(e, now, booked):
    out = {"provider": PROVIDER, "event_id": e["event_id"], "title": e["title"], "start": iso(e["start"]), "end": iso(e["end"]),
           "meeting_display": e["display"]}
    if e.get("is_organizer"):
        out["is_organizer"] = True
    if e.get("organizer_name"):
        out["organizer_name"] = e["organizer_name"]
    if e["start"] <= now:
        out["in_progress"] = True
    if e.get("private"):
        out["private"] = True
    if e["series"]:
        out["repeating"] = True
    own = covering(e)
    seq = own["seq"] if own else 1 + max([o["seq"] for o in BOOKINGS.values()] or [0])
    if own:
        out["booking_id"] = own["id"]
        out["booking_repeat"] = own["repeat"]
        if e["start"] - timedelta(minutes=5) <= now < e["end"]:
            out["join_state"] = "waiting"
    if JOINED_EVENTS.get(e["event_id"]):
        out["join_state"] = JOINED_EVENTS[e["event_id"]]
    lap, first = [], True
    for other, by in booked:
        if other["event_id"] != e["event_id"] and (not own or by != own["id"]) and other["start"] < e["end"] \
                and e["start"] < other["end"] and by not in lap:
            lap.append(by)
            first = first and (e["start"], seq) < (other["start"], BOOKINGS[by]["seq"])
    if lap:
        out["overlaps"] = lap
        out["overlap_first"] = first
    return out


def calendar_state():
    with LOCK:
        cal = MODE["calendar"]
        if cal in ("needs_grant", "grant_pending") and MODE["granted_at"] and time.time() >= MODE["granted_at"]:
            cal = MODE["calendar"] = "ready"
            MODE["grant_open"] = False
        return cal, cal == "grant_pending" or (cal == "needs_grant" and MODE["grant_open"])


def upcoming(h, req):
    cal, pending = calendar_state()
    if cal == "off":
        return refuse(h, "meetings_off")
    if cal == "forbidden":
        return refuse(h, "forbidden")
    if cal == "failed":
        return refuse(h, "calendar_failed")
    q = {k: v[-1] for k, v in req.query.items()}
    try:
        days = min(38, max(1, int(q.get("days") or 14)))
    except ValueError:
        return refuse(h, "invalid_request")
    now = datetime.now().astimezone().replace(microsecond=0)
    start = now
    if q.get("from"):
        try:
            start = max(now, datetime.fromisoformat(q["from"].replace("Z", "+00:00")))
        except ValueError:
            return refuse(h, "invalid_request")
    until = start + timedelta(days=days)
    out = {"providers": [], "events": [], "until": iso(until)}
    if cal in ("needs_grant", "grant_pending"):
        out["providers"].append({"provider": PROVIDER, "calendar": "needs_grant",
                                 **({"grant_pending": True, "grant_link": GRANT_LINK} if pending else {})})
        return h.send_json(out) or True
    if cal == "unavailable":
        out["providers"].append({"provider": PROVIDER, "calendar": "unavailable"})
        return h.send_json(out) or True
    out["providers"].append({"provider": PROVIDER, "calendar": "ready"})
    if cal == "empty":
        return h.send_json(out) or True
    with LOCK:
        listed = [e for e in calendar() if e["end"] > start and e["start"] < until]
        booked = [(e, b["id"]) for e in listed if (b := covering(e))]
        out["events"] = [occurrence(e, now, booked) for e in listed]
    return h.send_json(out) or True


def calendar_grant(h, req):
    cal = MODE["calendar"]
    if cal in ("off", "forbidden"):
        return refuse(h, "meetings_off" if cal == "off" else "forbidden")
    if cal == "unavailable":
        return refuse(h, "calendar_grant_unavailable")
    with LOCK:
        if not MODE["grant_open"] and cal != "grant_pending":
            MODE["granted_at"] = time.time() + MODE["grant_after"]
        MODE["grant_open"] = True
    return h.send_json({"link": GRANT_LINK}) or True


def number(raw):
    link = re.search(r"/j/(\d{9})(?!\d)", raw or "")
    if link:
        return link.group(1)
    digits = re.sub(r"[\s-]", "", raw or "")
    return digits if re.fullmatch(r"\d{9}", digits) else None


def body_of(req):
    try:
        body = req.json()
    except ValueError:
        return None
    return body if isinstance(body, dict) else None


def make_recording(title):
    """The assistant's meeting recording, uploaded through the mock's own route so it lists as recording now and opens."""
    rid = str(uuid.uuid4())
    now = datetime.now(timezone.utc)
    body = {"revision": int(time.time() * 1000), "started_at": iso(now - timedelta(seconds=40)), "device": "computer", "kind": "meeting",
            "title": title, "language": "en", "complete": False,
            "segments": [{"start": 2, "end": 7, "text": "Thanks everyone for joining, let's start with the release plan."}]}
    request = Request("http://127.0.0.1:%d/api/v1/recordings/%s" % (HUB.PORT, rid), data=json.dumps(body).encode(), method="PUT",
                      headers={"Content-Type": "application/json", "Authorization": "Bearer mock"})
    with urlopen(request, timeout=10):
        pass
    with HUB.RECORDINGS_LOCK:
        HUB.RECORDINGS[rid]["device"] = "lark"
        detail = HUB.KB_DETAIL.get(("recordings", rid))
        if detail:
            detail["meta"]["device"] = "lark"
    with LOCK:
        MADE.append(rid)
    return rid


def join(h, req):
    body = body_of(req)
    if body is None:
        return refuse(h, "invalid_request")
    with LOCK:
        ASKED.append({"join": {k: body[k] for k in ("provider", "event_id", "input", "passcode") if k in body}})
        mode, reason, delay = MODE["join"], MODE["reason"], MODE["delay"]
    if MODE["calendar"] in ("off", "forbidden"):
        return refuse(h, "meetings_off" if MODE["calendar"] == "off" else "forbidden")
    gen = GEN[0]
    if delay:
        time.sleep(delay)
    if gen != GEN[0]:
        return refuse(h, "unavailable")  # the mock was reset meanwhile: this join is of a moment gone
    event = event_by_id(body.get("event_id") or "")
    if body.get("event_id") and not event:
        return refuse(h, "not_found")
    digits = None if event else number(body.get("input"))
    if not event and not digits:
        return refuse(h, "invalid_request")
    title = event["title"] if event else "Meeting %s %s %s" % (digits[:3], digits[3:6], digits[6:])
    if mode == "passcode":
        given = (body.get("passcode") or "").strip()
        if given != PASSCODE:
            reason = "password_wrong" if given else "password_required"
            mode = "failed"
        else:
            mode = "joined"
    if mode == "failed":
        retryable, action = OFFERS.get(reason, (True, "none"))
        return h.send_json({"provider": PROVIDER, "state": "failed", "reason": reason, "message": reason_words(h, reason),
                            "retryable": retryable, "action": action}) or True
    jid = str(uuid.uuid4())
    if mode == "waiting":
        give_up = event["end"] if event else datetime.now().astimezone() + timedelta(hours=2)
        with LOCK:
            JOINS_NOW[jid] = {"state": "waiting", "title": title, "give_up_at": iso(give_up), "started": False,
                              "event": event["event_id"] if event else ""}
            if event:
                JOINED_EVENTS[event["event_id"]] = "waiting"
        return h.send_json({"provider": PROVIDER, "join_id": jid, "state": "waiting", "reason": "not_started",
                            "message": reason_words(h, "not_started"), "give_up_at": iso(give_up)}) or True
    rid = make_recording(title)
    with LOCK:
        JOINS_NOW[jid] = {"state": "joined", "title": title, "recording": rid, "event": event["event_id"] if event else ""}
        if event:
            JOINED_EVENTS[event["event_id"]] = "joined"
    return h.send_json({"provider": PROVIDER, "join_id": jid, "state": "joined", "recording_id": rid}) or True


def read_join(h, req):
    jid = req.match["id"]
    with LOCK:
        j = JOINS_NOW.get(jid)
        start = j and j["state"] == "waiting" and j["started"]
    if not j:
        return refuse(h, "not_found")
    if start:
        rid = make_recording(j["title"])
        with LOCK:
            j.update(state="joined", recording=rid)
    if j["state"] == "joined":
        return h.send_json({"provider": PROVIDER, "join_id": jid, "state": "joined", "recording_id": j["recording"]}) or True
    if j["state"] == "cancelled":
        return h.send_json({"provider": PROVIDER, "join_id": jid, "state": "cancelled"}) or True
    return h.send_json({"provider": PROVIDER, "join_id": jid, "state": "waiting", "reason": "not_started",
                        "message": reason_words(h, "not_started"), "give_up_at": j["give_up_at"]}) or True


def stop_join(h, req):
    jid = req.match["id"]
    with LOCK:
        j = JOINS_NOW.get(jid)
        if not j:
            return refuse(h, "not_found")
        late = MODE["cancel"] == "late" and j["state"] == "waiting"
    if late:  # the meeting began just before the cancel: the assistant is in it
        rid = make_recording(j["title"])
        with LOCK:
            j.update(state="joined", recording=rid)
            if j.get("event"):
                JOINED_EVENTS[j["event"]] = "joined"
        return h.send_json({"provider": PROVIDER, "join_id": jid, "state": "joined", "recording_id": rid}) or True
    with LOCK:
        if j["state"] == "waiting":
            j["state"] = "cancelled"
            JOINED_EVENTS.pop(j.get("event", ""), None)
        state = j["state"]
    return h.send_json({"provider": PROVIDER, "join_id": jid, "state": state}) or True


def add_booking(event=None, repeat="once", source="owner", typed=None, start=None):
    """Books event (or every meeting of its series), or a typed meeting at start; the booking that covers it already when
    there is one."""
    now = datetime.now().astimezone()
    for b in BOOKINGS.values():
        if event and ((repeat == "series" and b["repeat"] == "series" and b.get("series") == event["series"])
                      or (repeat == "once" and covering(event) is b)):
            return b
    b = {"id": "bk_" + uuid.uuid4().hex[:10], "repeat": repeat, "source": source, "created": now, "skipped": set(),
         "seq": 1 + max([o["seq"] for o in BOOKINGS.values()] or [0])}
    if event:
        b.update(title=event["title"], meeting_display=event["display"], private=event.get("private", False))
        if repeat == "series":
            b["series"] = event["series"]
            for oid in [k for k, o in BOOKINGS.items() if o["repeat"] == "once" and event_by_id(o.get("event_id", "")) and
                        event_by_id(o["event_id"])["series"] == event["series"]]:
                del BOOKINGS[oid]  # its once bookings fold into it
        else:
            b["event_id"] = event["event_id"]
    else:
        b.update(meeting_display="%s %s %s" % (typed[:3], typed[3:6], typed[6:]), typed_start=start)
    BOOKINGS[b["id"]] = b
    return b


def post_booking(h, req):
    body = body_of(req)
    if body is None:
        return refuse(h, "invalid_request")
    with LOCK:
        ASKED.append({"book": {k: body[k] for k in ("provider", "event_id", "repeat", "input", "start", "passcode") if k in body}})
    repeat = body.get("repeat") or "once"
    if repeat not in ("once", "series"):
        return refuse(h, "invalid_request")
    with LOCK:
        if body.get("event_id"):
            event = event_by_id(body["event_id"])
            if not event:
                return refuse(h, "not_found")
            if repeat == "series" and not event["series"]:
                return refuse(h, "invalid_request")
            b = add_booking(event, repeat)
        else:
            digits = number(body.get("input"))
            try:
                start = datetime.fromisoformat((body.get("start") or "").replace("Z", "+00:00"))
            except ValueError:
                start = None
            if not digits or not start or repeat != "once" or start + timedelta(hours=1) <= datetime.now().astimezone():
                return refuse(h, "invalid_request")
            b = add_booking(None, "once", typed=digits, start=start)
        view = booking_view(b, datetime.now().astimezone())
    return h.send_json(view) or True


def get_bookings(h, req):
    if MODE["calendar"] in ("off", "forbidden"):
        return refuse(h, "meetings_off" if MODE["calendar"] == "off" else "forbidden")
    if MODE["bookings_delay"]:
        time.sleep(MODE["bookings_delay"])
    with LOCK:
        return h.send_json({"bookings": bookings_view()}) or True


def delete_booking(h, req):
    repeat = (req.query.get("repeat") or [""])[-1]
    if repeat not in ("once", "series"):
        return refuse(h, "invalid_request")
    with LOCK:
        b = BOOKINGS.get(req.match["id"])
        if not b:
            return refuse(h, "not_found")
        if b["repeat"] != repeat:
            return refuse(h, "booking_changed")
        del BOOKINGS[b["id"]]
        return h.send_json({"bookings": bookings_view()}) or True


def skip_booking(h, req):
    body = body_of(req) or {}
    with LOCK:
        b = BOOKINGS.get(req.match["id"])
        if not b:
            return refuse(h, "not_found")
        if b["repeat"] != "series":
            return refuse(h, "invalid_request")
        now = datetime.now().astimezone()
        nxt = next_of(b, now)
        event = body.get("event_id") or (nxt[2] if nxt else "")
        if event:
            b["skipped"].add(event)
        return h.send_json(booking_view(b, now)) or True


def preset(name):
    BOOKINGS.clear()
    if name == "none":
        return
    if name == "elsewhere":
        # A typed meeting booked to start in 3 minutes: its join already waits, so no other join now is offered.
        add_booking(typed="912345678", start=datetime.now().astimezone().replace(second=0, microsecond=0) + timedelta(minutes=3))
        return
    events = calendar()
    now = datetime.now().astimezone()
    standup = next(e for e in events if e["series"] == "standup_0" and e["end"] > now)
    add_booking(standup, "series")
    if name == "overlap":
        review = next(e for e in events if e["series"] == "review_0" and e["end"] > now)
        add_booking(review, "series")
        add_booking(next(e for e in events if e["event_id"] == "vendor_demo_0"), "once", source="chat")


def control(h, req):
    q = {k: v[-1] for k, v in req.query.items()}
    problems = []
    with LOCK:
        for key, allowed in (("calendar", CALENDARS), ("join", JOINS), ("reason", tuple(OFFERS))):
            if key in q:
                if q[key] in allowed:
                    MODE[key] = q[key]
                else:
                    problems.append("%s must be one of %s" % (key, ", ".join(allowed)))
        for key, allowed in (("titles", ("", "long")), ("cancel", ("", "late"))):
            if key in q:
                if q[key] in allowed:
                    MODE[key] = q[key]
                else:
                    problems.append("%s must be one of %s" % (key, ", ".join(a or "''" for a in allowed)))
        for key, most in (("delay", 30.0), ("grant_after", 3600.0), ("bookings_delay", 60.0)):
            if key in q:
                try:
                    MODE[key] = max(0.0, min(most, float(q[key])))
                except ValueError:
                    problems.append("%s must be a number of seconds" % key)
        if "calendar" in q:
            MODE["granted_at"] = time.time() + MODE["grant_after"] if MODE["calendar"] == "grant_pending" else 0.0
            MODE["grant_open"] = False
        if "feature" in q:
            MODE["feature"] = q["feature"] != "0"
        if "bookings" in q:
            if q["bookings"] in PRESETS:
                preset(q["bookings"])
            else:
                problems.append("bookings must be one of %s" % ", ".join(PRESETS))
        if q.get("start") == "1":
            for j in JOINS_NOW.values():
                j["started"] = True
        out = {"mode": {k: v for k, v in MODE.items() if k not in ("granted_at", "grant_open")}, "asked": list(ASKED),
               "joins": {k: v["state"] for k, v in JOINS_NOW.items()}, "bookings": sorted(BOOKINGS)}
    if problems:
        return h.send_json({"error": "; ".join(problems), **out}, 400) or True
    return h.send_json(out) or True


def reset():
    with LOCK:
        GEN[0] += 1
        MODE.clear()
        MODE.update(defaults())
        ASKED.clear()
        JOINS_NOW.clear()
        JOINED_EVENTS.clear()
        BOOKINGS.clear()
        made, MADE[:] = list(MADE), []
    with HUB.RECORDINGS_LOCK:
        for rid in made:
            HUB.RECORDINGS.pop(rid, None)
            HUB.RECORDING_UPLOADED.pop(rid, None)
            HUB.TRANSCRIPTIONS.pop(rid, None)
            HUB.KB_DETAIL.pop(("recordings", rid), None)
        HUB.KB["recordings"] = [e for e in HUB.KB.get("recordings", []) if e.get("id") not in made]


def register(d):
    global HUB
    HUB = d.hub
    d.help(HELP)
    if not ENV:
        return  # a hub from before: no feature, no routes
    d.feature("meetings_join", when=lambda: MODE["feature"])
    d.route("GET", "/api/v1/meetings/upcoming", upcoming)
    d.route("POST", "/api/v1/meetings/calendar-grant", calendar_grant)
    d.route("POST", "/api/v1/meetings/join", join)
    d.route("GET", r"/api/v1/meetings/joins/(?P<id>[^/]+)", read_join)
    d.route("DELETE", r"/api/v1/meetings/joins/(?P<id>[^/]+)", stop_join)
    d.route("GET", "/api/v1/meetings/bookings", get_bookings)
    d.route("POST", "/api/v1/meetings/bookings", post_booking)
    d.route("DELETE", r"/api/v1/meetings/bookings/(?P<id>[^/]+)", delete_booking)
    d.route("POST", r"/api/v1/meetings/bookings/(?P<id>[^/]+)/skip", skip_booking)
    d.route("GET", "/mock/meetings", control)
    d.on_reset(reset)
