"""Meetings being recorded now (#21156; server/internal/modules/recording/recordings_now.go).

GET /api/v1/recordings?now=1 answers {"now": [{id, name, device, started_at}]}: the meeting recordings with no end and
not complete, not trimmed, started within 12 hours and uploaded within the last 10 minutes, newest first; without
now=1 the reconciliation list answers as before. MOCK_RECORDING_NOW=<title> adds a phone recording a meeting named
<title>, started 12 minutes ago, that keeps uploading (listed until the mock stops).
"""
import os
import time
import uuid
from datetime import datetime, timedelta, timezone

HELP = "MOCK_RECORDING_NOW=<title>  a phone records a meeting named <title> now (GET /api/v1/recordings?now=1)"
HUB = None  # mock_hub.py's globals (mock_domains.Hub), from register
QUIET = 10 * 60  # seconds without an upload after which a meeting is not said to record now
STALE = 12 * 3600
FIXTURE = {"id": ""}


def parse_time(v):
    try:
        return datetime.fromisoformat(str(v).replace("Z", "+00:00")).timestamp()
    except ValueError:
        return 0.0


def recording_now(h, req):
    if req.query.get("now") != ["1"]:
        return False  # the reconciliation list, as before
    now = time.time()
    out = []
    for rid, rec in HUB.RECORDINGS.items():
        if not isinstance(rec, dict) or rec.get("kind") != "meeting" or rec.get("complete") or rec.get("ended_at"):
            continue
        if rid in HUB.RECORDINGS_TRIMMED or now - parse_time(rec.get("started_at")) > STALE:
            continue
        if rid != FIXTURE["id"] and now - HUB.RECORDING_UPLOADED.get(rid, 0) >= QUIET:
            continue
        out.append({"id": rid, "name": HUB.meeting_name(rec), "device": rec.get("device") or "phone", "started_at": rec.get("started_at")})
    out.sort(key=lambda r: parse_time(r["started_at"]), reverse=True)
    return h.send_json({"now": out}) or True


def register(d):
    global HUB
    HUB = d.hub
    d.help(HELP)
    d.route("GET", "/api/v1/recordings", recording_now)
    title = os.environ.get("MOCK_RECORDING_NOW", "")
    if not title:
        return
    rid = str(uuid.uuid4())
    FIXTURE["id"] = rid
    started = (datetime.now(timezone.utc) - timedelta(minutes=12)).strftime("%Y-%m-%dT%H:%M:%SZ")
    HUB.RECORDINGS[rid] = {"revision": 1, "started_at": started, "device": "phone", "kind": "meeting", "title": title,
                           "language": "en-US", "segments": [], "complete": False}
    HUB.RECORDING_UPLOADED[rid] = time.time()
