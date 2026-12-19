"""Stopping a meeting from any device through the hub (#22551; server/internal/modules/recording/meeting_stop.go,
docs/assistant/meeting-minutes.md "Stopping a meeting from anywhere").

POST /api/v1/recordings/{id}/stop, full credentials only. A recorder whose audio socket has started gets {"type": "stop"}
and the answer is {"state": "stopping"}; it ends itself, or the hub ends it MOCK_STOP_GRACE seconds later (30 by
default). With no socket the hub ends it at once: {"state": "ended"}. A meeting the hub ended is complete, takes no
new audio socket (recording_stopped), and every later upload counts as complete and answers "stop": true. A meeting
already over answers ended.

The reminders while a meeting records (#22603, meeting_guard.go): the assistant's settings `meeting_quiet_minutes` (20),
`meeting_limit_minutes` (180) and `meeting_quiet_auto_end` (false), checked as the hub checks them (400
bad_meeting_guard); POST /api/v1/recordings/{id}/keep {"reason"} → {"kept"} (Keep Recording); and, the mock's own,
POST /mock/meeting_reminder {"id"?, "reason", "minutes"} sends the reminder frame on a recording's audio socket (the only
one open when no id) → {"sent": bool}.
"""
import json
import os
import threading
from datetime import datetime, timedelta, timezone

HELP = "MOCK_STOP_GRACE=<seconds>  how long a recorder told to stop has before the hub ends it (default 30)"
GUARD = {"meeting_quiet_minutes": (5, 240, 20), "meeting_limit_minutes": (30, 720, 180)}  # (min, max, default); 0 is off
KEPT = {}  # recording id -> reasons kept
HUB = None  # mock_hub.py's globals (mock_domains.Hub), from register
STOPPED = {}  # recording id -> when the hub ended it (ISO)


def grace():
    try:
        return max(0.0, float(os.environ.get("MOCK_STOP_GRACE", "30")))
    except ValueError:
        return 30.0


def over(rec):
    return bool(rec.get("complete") or rec.get("ended_at"))


def hub_end(rid):
    """The hub ends meeting rid (called with RECORDINGS_LOCK held): complete, ended now, its socket told."""
    rec = HUB.RECORDINGS.get(rid)
    if not isinstance(rec, dict) or over(rec) or rid in STOPPED:
        return
    now = datetime.now(timezone.utc)
    STOPPED[rid] = now.strftime("%Y-%m-%dT%H:%M:%SZ")
    try:
        started = datetime.fromisoformat(str(rec.get("started_at")).replace("Z", "+00:00"))
    except ValueError:
        started = now
    duration = max(float(rec.get("duration") or 0), (now - started).total_seconds())
    rec.update(complete=True, ended_at=(started + timedelta(seconds=duration)).strftime("%Y-%m-%dT%H:%M:%SZ"), duration=duration)
    t = HUB.TRANSCRIPTIONS.get(rid)
    if t and t.get("socket"):
        t["socket"]["fail"]("recording_stopped")
        t["socket"] = None


def stop(h, req):
    rid = req.match[1].lower()
    if HUB.transcription_forbidden(h):
        return h.send_json({"code": "forbidden", "error": "forbidden"}, 403) or True
    with HUB.RECORDINGS_LOCK:
        if rid in HUB.RECORDINGS_DELETED:
            return h.send_json({"code": "recording_deleted"}, 410) or True
        rec = HUB.RECORDINGS.get(rid)
        if not isinstance(rec, dict):
            return h.send_json({"code": "recording_not_found"}, 404) or True
        if rec.get("kind") != "meeting":
            return h.send_json({"code": "not_meeting"}, 409) or True
        if over(rec) or rid in STOPPED:
            return h.send_json({"state": "ended"}) or True
        sock = (HUB.TRANSCRIPTIONS.get(rid) or {}).get("socket")
        if sock and sock.get("started") and sock.get("open"):
            try:
                sock["send"]({"type": "stop"})
            except OSError:
                sock = None
        if sock and sock.get("started") and sock.get("open"):
            def later():
                with HUB.RECORDINGS_LOCK:
                    hub_end(rid)
            timer = threading.Timer(grace(), later)
            timer.daemon = True
            timer.start()
            return h.send_json({"state": "stopping"}) or True
        hub_end(rid)
    return h.send_json({"state": "ended"}) or True


def upload(h, req):
    """A stopped meeting's upload: complete whatever it says, and its 200 says stop."""
    rid = req.match[1].lower()
    if rid not in STOPPED:
        return False
    try:
        body = json.loads(h.last_body or b"{}")
    except ValueError:
        return False
    if not isinstance(body, dict):
        return False
    body["complete"] = True
    body.setdefault("ended_at", (HUB.RECORDINGS.get(rid) or {}).get("ended_at") or STOPPED[rid])
    h.last_body = json.dumps(body).encode()
    plain = h.send_json

    def send(obj, status=200, *a, **kw):
        if status == 200 and isinstance(obj, dict) and obj.get("status") == "stored":
            obj = dict(obj, stop=True)
        return plain(obj, status, *a, **kw)

    h.send_json = send
    try:
        return HUB.recordings_route(h, "PUT", req.path)
    finally:
        h.send_json = plain


def guard_settings(h, req):
    """PUT /api/v1/assistant: the reminder settings, checked and kept; the rest goes on to mock_hub.py."""
    try:
        body = json.loads(h.last_body or b"{}")
    except ValueError:
        return False
    if not isinstance(body, dict) or not any(k in body for k in (*GUARD, "meeting_quiet_auto_end")):
        return False
    for key, (low, high, _) in GUARD.items():
        if key in body and (type(body[key]) is not int or not (body[key] == 0 or low <= body[key] <= high)):
            return h.send_json({"code": "bad_meeting_guard", "error": "%s must be 0 or %d–%d" % (key, low, high)}, 400) or True
    if "meeting_quiet_auto_end" in body and type(body["meeting_quiet_auto_end"]) is not bool:
        return h.send_json({"code": "bad_meeting_guard", "error": "meeting_quiet_auto_end must be true or false"}, 400) or True
    if HUB.transcription_forbidden(h):
        return h.send_json({"code": "forbidden", "error": "forbidden"}, 403) or True
    for key in (*GUARD, "meeting_quiet_auto_end"):
        if key in body:
            HUB.ASSISTANT_CONFIG[key] = body.pop(key)
    h.last_body = json.dumps(body).encode()
    return False


def keep(h, req):
    rid = req.match[1].lower()
    if HUB.transcription_forbidden(h):
        return h.send_json({"code": "forbidden", "error": "forbidden"}, 403) or True
    if rid not in HUB.RECORDINGS:
        return h.send_json({"code": "recording_not_found"}, 404) or True
    try:
        reason = json.loads(h.last_body or b"{}").get("reason")
    except (ValueError, AttributeError):
        reason = None
    if reason not in ("quiet", "long"):
        return h.send_json({"code": "bad_reminder"}, 400) or True
    sock = (HUB.TRANSCRIPTIONS.get(rid) or {}).get("socket")
    kept = bool(sock and sock.get("open") and rid not in STOPPED)
    if kept:
        KEPT.setdefault(rid, set()).add(reason)
    return h.send_json({"kept": kept}) or True


def remind(h, req):
    """POST /mock/meeting_reminder: the reminder frame on a recording's audio socket, for the clients' tests and shots."""
    try:
        body = json.loads(h.last_body or b"{}")
    except ValueError:
        body = {}
    reason, minutes = body.get("reason", "quiet"), body.get("minutes", 20)
    with HUB.RECORDINGS_LOCK:
        open_ = {rid: t["socket"] for rid, t in HUB.TRANSCRIPTIONS.items() if t.get("socket") and t["socket"].get("open")}
        rid = str(body.get("id") or (next(iter(open_)) if len(open_) == 1 else "")).lower()
        sock = open_.get(rid)
        if sock:
            sock["send"]({"type": "reminder", "reason": reason, "minutes": minutes})
    return h.send_json({"sent": bool(sock), "id": rid}) or True


def reset():
    STOPPED.clear()
    KEPT.clear()


def register(d):
    global HUB
    HUB = d.hub
    d.help(HELP)
    d.route("POST", r"/api/v1/recordings/([^/]+)/stop", stop)
    d.route("PUT", r"/api/v1/recordings/([^/]+)", upload)
    d.route("POST", r"/api/v1/recordings/([^/]+)/keep", keep)
    d.route("PUT", r"/api/v1/assistant", guard_settings)
    d.route("POST", r"/mock/meeting_reminder", remind)
    for key, (_, _, default) in GUARD.items():
        HUB.ASSISTANT_CONFIG.setdefault(key, default)
    HUB.ASSISTANT_CONFIG.setdefault("meeting_quiet_auto_end", False)
    d.on_reset(reset)
    # A stopped meeting's audio socket (a new one, and the next frame on one still open) is refused with
    # recording_stopped, as the hub's: the mock's refusals come as the first frame after the upgrade.
    plain = HUB.transcription_refusal
    HUB.transcription_refusal = lambda rid: "recording_stopped" if rid in STOPPED else plain(rid)
