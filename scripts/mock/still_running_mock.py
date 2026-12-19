"""A task closed while its Agent still runs something (#25811): MOCK_STILL_RUNNING=1.

The hub since #25875 closes a task at once on the owner's own Done or Pass and says in its answer what the task's Agent
keeps running (`still_running`: machine_id, session_id, agent, kinds in the order loop, background, monitor, wake, and
wake_at with wake). This switch adds that to the answers the mock already gives on the two routes the hub says it on: a
PATCH of a to-do with `done: true` and the accept route's plain press, on a to-do with a linked Agent not released (the
first one). The asks route (`…/asks/{ask}/answer`) never says it, as on the hub. Its Agent is said to be monitoring, with a scheduled wake two hours after the next half hour, and its session
lists that monitor as a background task from then on (pushed), so View opens onto it. Everything else answers as before,
so the app's Undo reaches the mock's own PATCH.
"""
import os
from datetime import datetime, timedelta, timezone

HELP = ("MOCK_STILL_RUNNING=1  closing a to-do with a linked Agent (PATCH done, the accept route's plain press) answers "
        "with still_running: its Agent monitoring and a scheduled wake (#25811)")

PLAIN_ONLY = ("option", "response")  # a decision answered, not the plain press that closes it


def wake_at(now=None):
    """Two hours after the next half hour, so a screenshot's time reads round."""
    now = now or datetime.now(timezone.utc)
    base = now.replace(second=0, microsecond=0) + timedelta(minutes=30 - now.minute % 30)
    return (base + timedelta(hours=2)).strftime("%Y-%m-%dT%H:%M:%SZ")


def still_running(todo):
    """What `todo`'s Agent still runs as the hub would say it; None for a to-do with no Agent linked now."""
    agent = next((a for a in todo.get("agents") or [] if a.get("session_id") and not a.get("released_at")
                  and not a.get("dismissed_at")), None)
    if agent is None:
        return None
    return {"machine_id": agent.get("machine_id", ""), "session_id": agent["session_id"],
            "agent": agent.get("title") or todo.get("title", ""), "kinds": ["monitor", "wake"], "wake_at": wake_at()}


MONITOR = {"id": "mon-pr-checks", "kind": "monitor", "description": "Watch the PR's checks", "command": "gh pr checks --watch"}


def register(d):
    d.help(HELP)
    if os.environ.get("MOCK_STILL_RUNNING") != "1":
        return
    hub = d.hub

    def todo(tid):
        return next((t for t in hub.TODOS if t.get("id") == tid), None)

    def monitor(sr):
        """The Agent's session lists the monitor it keeps running, pushed to the apps."""
        s = next((s for s in hub.SESSIONS if s.get("session_id") == sr["session_id"]
                  and s.get("machine_id") == sr["machine_id"]), None)
        if s is None or s.get("background"):
            return
        s["background"] = [dict(MONITOR, started_at=hub.ago(minutes=20))]
        hub.push_machine(sr["machine_id"])

    def say(h, tid):
        """Before the mock's own handler answers: what the to-do's Agent runs now, added to its 2xx answer."""
        t = todo(tid)
        sr = still_running(t) if t is not None and not t.get("done_at") else None
        if sr is None:
            return False
        monitor(sr)
        own, request = h.send_json, h.requestline

        def send_json(obj, status=200, *args, **kw):
            h.__dict__.pop("send_json", None)  # this request only
            if h.requestline == request and 200 <= status < 300 and isinstance(obj, dict):
                obj = dict(obj, still_running=sr)
            return own(obj, status, *args, **kw)

        h.send_json = send_json
        return False  # the mock's own handler answers

    def body(req):
        try:
            b = req.json()
        except ValueError:
            return {}
        return b if isinstance(b, dict) else {}

    def patch(h, req):
        return say(h, req.match["id"]) if body(req).get("done") is True else False

    def plain(h, req):
        b = body(req)
        return say(h, req.match["id"]) if not any(b.get(k) for k in PLAIN_ONLY) else False

    def reset():
        """Every test starts again: the facts card's Pass may be pressed again (mock_hub.py keeps its accepts across
        /mock/reset), and no session keeps the monitor a close gave it."""
        hub.BRIEF_ACCEPTED.clear()
        for s in hub.SESSIONS:
            if any(b.get("id") == MONITOR["id"] for b in s.get("background") or []):
                s["background"] = [b for b in s["background"] if b.get("id") != MONITOR["id"]]

    d.on_reset(reset)
    d.route("PATCH", r"/api/v1/todos/(?P<id>[^/]+)", patch)
    d.route("POST", r"/api/v1/todos/(?P<id>[^/]+)/accept", plain)
    d.route("GET", "/mock/still-running", lambda h, req: h.send_json(
        {t["id"]: still_running(t) for t in hub.TODOS if not t.get("done_at") and still_running(t)}))

