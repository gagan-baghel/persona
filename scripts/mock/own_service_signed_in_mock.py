"""Which computers' Claude Code has a sign-in of its own, for MOCK_OWN_SERVICE_SKIP (mock_hub.py, OWN_SERVICE_SIGNED_IN).

MOCK_OWN_SERVICE_SIGNED_IN=<id>[,<id>…] names them in place of the MacBook alone. With `server`, the assistant's own
computer, the main chat's new-conversation model menu (GET /api/v1/machines/server/launchers?purpose=assistant, with
MOCK_MODEL_DEFAULTS=1) lists DeepSeek under Unavailable here with the hub's reason, as New Agent's list does on the
MacBook. Unset: the MacBook alone, as before.
"""
import os

SIGNED_IN = tuple(filter(None, os.environ.get("MOCK_OWN_SERVICE_SIGNED_IN", "").split(",")))


def register(d):
    d.help("MOCK_OWN_SERVICE_SIGNED_IN=<id>[,<id>…]  with MOCK_OWN_SERVICE_SKIP=1: the computers signed in on their own")
    if SIGNED_IN:
        d.hub.OWN_SERVICE_SIGNED_IN = SIGNED_IN
