"""Short-lived signed file URLs as the hub makes them (#29512, hub/url_sign.go).

MOCK_URL_SIGN=1 lists `url_sign`, so the web asks POST /api/v1/auth/url-sign for its pictures, files and media and puts the
answer in `src` as the hub's own pages do. Each signature lives MOCK_URL_SIGN_TTL seconds (300, the hub's, by default; a
few seconds make a page left open meet expired URLs in a shot run). A GET whose `sig` has expired or was never made answers
401, as the hub does (an expired signature authenticates nothing), and an answer to a signed GET is `private, no-store`.

Without MOCK_URL_SIGN the hub is one from before signed URLs: POST /api/v1/auth/url-sign answers 404 and the web fetches
with its token. (Before this module the mock answered that POST like any unknown one, {"ok": true}; a page that signed
before its hello arrived took it for a broken answer and drew no picture.)
"""
import os
import secrets
import time

HELP = (
    "MOCK_URL_SIGN=1  short-lived signed file URLs (url_sign): pictures and files load from ?sig= URLs as against the hub (#29512)",
    "MOCK_URL_SIGN_TTL=<seconds>  with MOCK_URL_SIGN, how long a signature lives (default 300, the hub's)",
)


def _iso(t):
    return time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(t))


def _no_store(h):
    """The next header block h writes gets Cache-Control: private, no-store (then h writes as before)."""
    plain = h.end_headers

    def end():
        h.send_header("Cache-Control", "private, no-store")
        del h.end_headers
        plain()

    h.end_headers = end


def register(d):
    for line in HELP:
        d.help(line)
    if os.environ.get("MOCK_URL_SIGN", "") != "1":
        d.route("POST", "/api/v1/auth/url-sign", lambda h, req: h.send_json({"error": "not found"}, 404))
        return
    ttl = float(os.environ.get("MOCK_URL_SIGN_TTL", "") or 300)
    issued = {}  # signature -> when it expires (seconds since the epoch)

    def sign(h, req):
        try:
            urls = req.json().get("urls")
        except ValueError:
            urls = None
        if not isinstance(urls, list) or not all(isinstance(u, str) and u.startswith("/api/v1/") for u in urls):
            return h.send_json({"error": "urls: a list of /api/v1/ paths"}, 400)
        expires = time.time() + ttl
        signed = []
        for u in urls:
            sig = "v1." + secrets.token_urlsafe(18)
            issued[sig] = expires
            signed.append(u + ("&" if "?" in u else "?") + "sig=" + sig)
        h.send_json({"urls": signed, "expires_at": _iso(expires)})

    def check(h, req):
        sig = (req.query.get("sig") or [""])[0]
        if not sig:
            return False
        if issued.get(sig, 0) <= time.time():
            return h.send_json({"error": "unauthorized"}, 401)
        _no_store(h)
        return False  # a live signature: the route answers as it does with a token

    d.feature("url_sign")
    d.route("POST", "/api/v1/auth/url-sign", sign)
    d.route("GET", r"/api/v1/.+", check)
