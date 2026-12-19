"""The WebSocket sign-in the web sends since #27877 (web/src/lib/ws-auth.ts), as the hub reads it
(extractWSSubprotocolToken in server/internal/hub/url_sign.go): `Sec-WebSocket-Protocol: persona, persona-auth.<token as
base64url>`, which keeps the device token off the URL. The hub accepts with `persona` and never echoes the credential. A
browser drops an upgrade whose answer names none of the protocols it offered, so a mock that leaves the header out is a
hub the web cannot reach. Standard library only.
"""
import base64

SUBPROTOCOL = "persona"
AUTH_PREFIX = "persona-auth."


def offered(headers):
    """The subprotocols an upgrade request offers, in order (one header or several, comma-separated)."""
    return [p.strip() for value in headers.get_all("Sec-WebSocket-Protocol") or [] for p in value.split(",") if p.strip()]


def token(headers):
    """The token in the `persona-auth.` subprotocol, or "" when there is none or it is not base64url text."""
    for proto in offered(headers):
        if proto.startswith(AUTH_PREFIX):
            rest = proto[len(AUTH_PREFIX):]
            try:
                return base64.urlsafe_b64decode(rest + "=" * (-len(rest) % 4)).decode()
            except (ValueError, UnicodeDecodeError):
                return ""
    return ""


def answer(handler):
    """After `send_response(101)`: name `persona` when the upgrade offered it, as the hub does; nothing otherwise."""
    if SUBPROTOCOL in offered(handler.headers):
        handler.send_header("Sec-WebSocket-Protocol", SUBPROTOCOL)
