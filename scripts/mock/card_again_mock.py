"""A pending card asked again (#24527), a domain of scripts/mock/mock_domains.py.

GET /mock/ask-again?id=<interaction id> pushes the same pending card over the WebSocket again with a later
`created_at`, as the hub does when it asks again (after a restart, or a reconnect's snapshot): the app replaces the card
it shows with the later occurrence, and what the owner does on it next must act on that one. It answers {"id",
"created_at"}, or 404 when no pending card has that id. /mock/reset restores the card as it was. Nothing changes until
it is called, so there is no switch.
"""
from datetime import datetime, timezone

HELP = "GET /mock/ask-again?id=<interaction>  the pending card pushed again with a later created_at (#24527)"


def register(d):
    d.help(HELP)
    asked = {}  # each card asked again: its created_at before, which /mock/reset puts back

    def again(h, req):
        hub = d.hub
        wanted = (req.query.get("id") or [""])[0]
        now = datetime.now(timezone.utc).isoformat().replace("+00:00", "Z")
        with hub.REQUEST_LOCK:
            ix = next((x for x in hub.INTERACTIONS if x["id"] == wanted), None)
            if ix is not None:
                asked.setdefault(wanted, ix.get("created_at"))
                ix["created_at"] = now
                ix = dict(ix)
        if ix is None:
            return h.send_json({"error": "no pending card " + wanted}, 404)
        hub.broadcast({"type": "interaction", "interaction": ix})
        return h.send_json({"id": wanted, "created_at": now})

    def restore():
        with d.hub.REQUEST_LOCK:
            for x in d.hub.INTERACTIONS:
                if x["id"] in asked:
                    x["created_at"] = asked[x["id"]]
            asked.clear()

    d.route("GET", "/mock/ask-again", again)
    d.on_reset(restore)
