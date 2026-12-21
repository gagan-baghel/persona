"""Keeps cookies, tokens and URLs with credentials out of logs, errors and the database."""
import re
from urllib.parse import urlsplit, urlunsplit

# Names whose values are credentials wherever they show up: headers, cookie pairs, query strings, JSON.
SECRET_NAMES = (
    "cookie", "set-cookie", "authorization", "x-tt-passport-csrf-token", "passport_csrf_token", "access_key",
    "token", "sessionid", "sessionid_ss", "sid_tt", "sid_guard", "uid_tt", "uid_tt_ss", "odin_tt", "ttwid",
    "mstoken", "a_bogus", "x-bogus", "csrf", "password", "secret", "ticket", "code_verifier",
)
_NAMES = "|".join(re.escape(n) for n in sorted(SECRET_NAMES, key=len, reverse=True))
_PAIR = re.compile(r"(?i)\b(%s)([\"']?\s*[=:]\s*[\"']?)([^;\s&,\"'}]+)" % _NAMES)
_URL = re.compile(r"(?i)\b(?:https?|wss?)://[^\s\"'<>]+")
_LONG_TOKEN = re.compile(r"\b[A-Za-z0-9_\-]{48,}\b")


def is_secret_name(name):
    n = (name or "").strip().lower()
    return any(s == n or s in n for s in SECRET_NAMES)


def url(u):
    """A URL without userinfo, query or fragment: what may be logged."""
    try:
        p = urlsplit(u)
    except ValueError:
        return "<url>"
    host = p.hostname or ""
    if p.port:
        host = "%s:%d" % (host, p.port)
    return urlunsplit((p.scheme, host, p.path, "", ""))


def text(s, limit=300):
    """s with every credential-looking value, URL query and long token masked, cut to limit characters."""
    if not s:
        return ""
    s = str(s)
    s = _URL.sub(lambda m: url(m.group(0)), s)
    s = _PAIR.sub(lambda m: m.group(1) + m.group(2) + "<redacted>", s)
    s = _LONG_TOKEN.sub("<redacted>", s)
    s = " ".join(s.split())
    return s[:limit]


def error(e):
    """What may be said about an exception: its type, and its own message only when it is one of ours."""
    msg = getattr(e, "safe_message", None)
    if msg:
        return "%s: %s" % (type(e).__name__, text(msg))
    return type(e).__name__
