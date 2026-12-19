"""An idle Agent whose prompt cache has most likely expired, for the line over its composer (#18249).

MOCK_PROMPT_CACHE=1: the PR review Agent (macbook) is idle on Claude Opus 5.5 with a 320k-token context and an hour's
cache that expired twenty minutes ago (Session.prompt_cache), so its chat shows the line with about how much more the
next message costs at the catalog's price. =five: the cache lived five minutes. =unreported: its record did not say.
=noprice: it runs a model the catalog has no price for, so the line says only the tokens. =soon: the cache is still
warm and expires MOCK_PROMPT_CACHE_IN seconds (default 120) after the mock starts, so the same chat shows no line first
and then the line by itself at that time, with the chat left open.
"""
import os

MODE = os.environ.get("MOCK_PROMPT_CACHE", "")
SOON_SECONDS = float(os.environ.get("MOCK_PROMPT_CACHE_IN", "120"))
HELP = ("MOCK_PROMPT_CACHE=1|five|unreported|noprice|soon  The PR review Agent idles past its prompt cache with a 320k "
        "context: the expired cache line over its composer (#18249); =soon expires it MOCK_PROMPT_CACHE_IN seconds "
        "(default 120) after the mock starts")
TTL = {"five": "five_minutes", "unreported": "unreported"}


def register(d):
    d.help(HELP)
    if not MODE:
        return
    hub = d.hub
    expires = hub.later(minutes=SOON_SECONDS / 60) if MODE == "soon" else hub.ago(minutes=20)
    for s in hub.SESSIONS:
        if s["session_id"] == hub.REVIEW:
            s.update(model="acme-coder-2" if MODE == "noprice" else "claude-opus-5-5", context_tokens=320_000,
                     context_window=1_000_000,
                     prompt_cache={"expires_at": expires, "ttl": TTL.get(MODE, "one_hour"), "rewrite_tokens": 320_000})
