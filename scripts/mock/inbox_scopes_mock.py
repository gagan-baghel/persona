"""Inbox channels and scopes in the mock hub (#21259, docs/assistant/inbox.md "Channels and scopes"), a domain of
scripts/mock/mock_domains.py. With MOCK_INBOX_SCOPES on, a made-up connector `examplechat` lists items from several
channels (a group, a second group, a direct chat, a webhook without a name, and one item with no channel), and a second
made-up connector `otherchat` reuses the id `oc_release` under the same name, so the apps can show that a channel is its
source and its id together, and how two groups of one title are told apart. The scopes are an extension's, made up too:

    MOCK_INBOX_SCOPES=1         two providers: Agents (Reviewer, standing for a made-up Agent session; Release bot) and
                                Projects (one scope covering all of examplechat)
    MOCK_INBOX_SCOPES=one       Agents only
    MOCK_INBOX_SCOPES=empty     no scopes ({"scopes": []}): no switcher
    MOCK_INBOX_SCOPES=old       a hub from before scopes: /api/v1/inbox/scopes is 404 and ?scope= is ignored
    MOCK_INBOX_SCOPES=channels  the channel items only, no scopes

GET /mock/inbox_scopes?state=down|gone|ok[&scope=<id>] takes a scope's provider down (every provider without `scope`):
as the real hub does for a provider it cannot ask, its scopes answer 503 scope_unavailable and /api/v1/inbox/scopes leaves
them out and names it under `unavailable`; or makes a scope answer 404 not_found and leave the list (gone), or puts it
back (ok); then pushes {"type": "inbox"} so the apps read it again. scripts/mock/test_inbox_scopes_mock.py drives it.
"""
import os

MODE = os.environ.get("MOCK_INBOX_SCOPES", "")
HELP = ("MOCK_INBOX_SCOPES=1|one|empty|old|channels  connector items with channels and the Inbox scopes an extension "
        "offers; GET /mock/inbox_scopes?state=down|gone|ok&scope=<id> (#21259)")
HUB = None  # mock_hub.py's globals (mock_domains.Hub), from register

AGENTS = {"provider": "Agents", "provider_id": "example-agents/agents"}
PROJECTS = {"provider": "Projects", "provider_id": "example-projects/projects"}
REVIEWER = "example-agents/agents/agent:reviewer"
RELEASE = "example-agents/agents/agent:release"
EXAMPLE = "example-projects/projects/source:examplechat"
# Each scope: what the list names it, its provider, the session it stands for, and the channels it covers ({source, id};
# no id: every item of that source).
SCOPES = {
    REVIEWER: dict(AGENTS, name="Reviewer", session={"machine_id": "macbook", "session_id": "example-reviewer"},
                   channels=[{"source": "examplechat", "id": "oc_release"}, {"source": "examplechat", "id": "dm_lucy"}]),
    RELEASE: dict(AGENTS, name="Release bot",
                  channels=[{"source": "examplechat", "id": "hook_ci"}, {"source": "otherchat", "id": "oc_release"}]),
    EXAMPLE: dict(PROJECTS, name="Example chat", channels=[{"source": "examplechat"}]),
}
# what /mock/inbox_scopes set: scope id ("*" for all) -> "down" | "gone"
STATE = {}


def offered():
    """The scope ids this mode offers, in the list's order."""
    if MODE == "1":
        return [REVIEWER, RELEASE, EXAMPLE]
    if MODE == "one":
        return [REVIEWER, RELEASE]
    return []


def state_of(sid):
    return STATE.get(sid) or STATE.get("*")


def down(sid):
    """Whether the provider offering the scope can't be asked: `state=down` set for one of its scopes, or for all."""
    pid = SCOPES[sid]["provider_id"]
    return any(state_of(other) == "down" for other in offered() if SCOPES[other]["provider_id"] == pid)


def item(iid, source, title, sender, preview, minutes, tier, kind, channel=None):
    name = {"examplechat": "Example chat", "otherchat": "Other chat"}[source]
    connector = {"thread": iid}
    if channel:
        connector["channel"] = channel
    return {"id": iid, "source": source, "kind": kind, "account": source, "account_name": name, "title": title,
            "sender": sender, "preview": preview, "count": 1, "started_at": HUB.ago(minutes=minutes + 5),
            "updated_at": HUB.ago(minutes=minutes), "tier": tier, "read": False, "connector": connector}


def items():
    """The made-up connectors' items, newest first."""
    release = {"id": "oc_release", "kind": "group", "name": "Release room"}
    return [
        item("examplechat:release-1", "examplechat", "Release room", "Sam", "Can we cut the 2.4 build today?", 6, "action", "group", release),
        item("otherchat:release-1", "otherchat", "Release room", "Ana", "The release notes draft is ready for a look", 9, "action", "group", dict(release)),
        item("examplechat:design-1", "examplechat", "Design review", "Kim", "New mockups for the settings page are up", 14, "action", "group",
             {"id": "oc_design", "kind": "group", "name": "Design review"}),
        item("examplechat:lucy-1", "examplechat", "Lucy", "Lucy", "Are you free at three for a quick call?", 22, "action", "dm",
             {"id": "dm_lucy", "kind": "direct", "name": "Lucy"}),
        item("examplechat:ci-1", "examplechat", "Build failed on main", "CI", "The nightly build failed at the test step", 35, "fyi", "bot",
             {"id": "hook_ci", "kind": "webhook"}),
        item("examplechat:digest-1", "examplechat", "Weekly digest", "Example chat", "Five threads you follow had replies this week", 50, "fyi", "bot"),
    ]


def ids():
    return {x["id"] for x in items()}


def covers(channels, x):
    """The protocol's rule: an entry of the item's source that names its channel, or names none (the whole source)."""
    channel = ((x.get("connector") or {}).get("channel") or {}).get("id")
    return any(c["source"] == x.get("source") and (not c.get("id") or c["id"] == channel) for c in channels)


def scope_list(h, req):
    """GET /api/v1/inbox/scopes: the scopes this mode offers, each with its provider and, where it stands for one, its
    made-up Agent session; a scope set gone is left out, and so is every scope of a provider set down, which is named
    under `unavailable` instead (only when there is one, as the real hub answers)."""
    if MODE == "old":
        return h.send_json({"error": "not found"}, 404)
    out, unavailable = [], []
    for sid in offered():
        s = SCOPES[sid]
        if down(sid):
            provider = {"provider_id": s["provider_id"], "provider": s["provider"]}
            if provider not in unavailable:
                unavailable.append(provider)
            continue
        if state_of(sid) == "gone":
            continue
        entry = {"id": sid, "name": s["name"], "provider": s["provider"], "provider_id": s["provider_id"]}
        if "session" in s:
            entry["session"] = s["session"]
        out.append(entry)
    body = {"scopes": out}
    if unavailable:
        body["unavailable"] = unavailable
    return h.send_json(body)


def scoped_list(h, req):
    """GET /api/v1/inbox?scope=<id>: the list narrowed to the scope, with the scope beside it; anything else is the hub's."""
    sid = (req.query.get("scope") or [""])[0]
    if not sid or MODE == "old":
        return False  # an older hub ignores ?scope and answers its whole list
    if sid not in offered() or state_of(sid) == "gone":
        return h.send_json({"error": "no such Inbox scope", "code": "not_found"}, 404)
    if down(sid):
        return h.send_json({"error": "the extension offering this scope is not answering", "code": "scope_unavailable"}, 503)
    s = SCOPES[sid]
    body = HUB.inbox_list(req.query)
    body["items"] = [x for x in body["items"] if covers(s["channels"], x)]
    body["scope"] = {"id": sid, "name": s["name"], "channels": s["channels"]}
    return h.send_json(body)


def control(h, req):
    """GET /mock/inbox_scopes?state=down|gone|ok[&scope=<id>]: a scope's provider (or every one) unavailable, a scope (or
    every one) gone, or back; then the apps are told to read the Inbox again. Without `state`: what is set."""
    state = (req.query.get("state") or [""])[0]
    sid = (req.query.get("scope") or ["*"])[0] or "*"
    if state in ("down", "gone"):
        STATE[sid] = state
    elif state == "ok":
        if sid == "*":
            STATE.clear()
        else:
            STATE.pop(sid, None)
    elif state:
        return h.send_json({"error": "state is down, gone or ok"}, 400)
    if state:
        HUB.broadcast({"type": "inbox"})
    return h.send_json({"ok": True, "states": dict(STATE)})


def add_items():
    HUB.INBOX[:] = [x for x in HUB.INBOX if x["id"] not in ids()] + items()


def reset():
    STATE.clear()
    add_items()


def register(d):
    global HUB
    HUB = d.hub
    d.help(HELP)
    if MODE not in ("1", "one", "empty", "old", "channels"):
        return
    STATE.clear()
    add_items()
    d.route("GET", "/api/v1/inbox/scopes", scope_list)
    d.route("GET", "/api/v1/inbox", scoped_list)
    d.route("GET", "/mock/inbox_scopes", control)
    d.on_reset(reset)
