"""An extension's side panel page (placement side_panel, #29519), a domain of scripts/mock/mock_domains.py.

MOCK_EXTENSION_SIDE_PANEL=1 (with MOCK_EXTENSIONS=1): a made-up reader extension, "Example Reader", with a Library
page in the sidebar (nav_page) and a Reading page (side_panel) the web opens beside any page. The Reading page turns
the pages of a short made-up text with Next and Previous, the page it is on kept in its state, so a check can move to
another page of the app and see the panel still at the page it turned to. The Library page takes .txt and .epub files
(contributes.ui[].upload, #29546): its Import button uploads them in chunks and lists them on the shelf. All text is
invented.
"""
import json
import os
import secrets

HELP = ("MOCK_EXTENSION_SIDE_PANEL=1  (with MOCK_EXTENSIONS=1) A made-up reader extension (#29519): a Library "
        "nav_page and a Reading side_panel page the web opens beside any page; Next and Previous turn its pages, "
        "the page kept in its state; the Library's Import takes .txt and .epub files of up to 1 MB (#29546)")
UPLOAD = {"accept": [".txt", ".epub"], "max_bytes": 1 << 20, "max_files": 3}
CHUNK = 64 << 10
_UPLOADS = {}  # id -> {"name", "size", "data"}
_IMPORTED = []  # (name, size)
MODE = os.environ.get("MOCK_EXTENSION_SIDE_PANEL") == "1"
EXT = "example-reader"
NAME = "Example Reader"

# A made-up text, one paragraph per page.
PAGES = [
    "The lighthouse keeper woke before the gulls. She climbed the ninety steps with a lantern, counting them as her "
    "mother had, and stopped at the forty-fourth where the wall was warm from the sun of the day before.",
    "Below, the harbour was still asleep. Two boats leaned against each other like tired horses, and a rope slapped "
    "against a mast in no hurry at all.",
    "At the top she wiped the great lens with a cloth kept only for that, and the light, which had turned all night "
    "for nobody, turned once more for her.",
    "Then she sat on the iron floor with her tea and wrote in the log: calm sea, wind from the west, one ship far "
    "out, going somewhere else.",
]


def _page(n):
    n = max(0, min(n, len(PAGES) - 1))
    return n, PAGES[n]


def _state(raw):
    try:
        return int(json.loads(raw or "{}").get("page", 0))
    except (ValueError, TypeError, AttributeError):
        return 0


def _reading(n):
    n, text = _page(n)
    nav = []
    if n > 0:
        nav.append({"type": "button", "title": "Previous", "action": {"id": "prev"}})
    if n < len(PAGES) - 1:
        nav.append({"type": "button", "title": "Next", "action": {"id": "next"}})
    return {
        "title": "The Lighthouse",
        "state": json.dumps({"page": n}),
        "sections": [
            {"key": "text", "items": [
                {"type": "text", "text": f"Chapter 1 · page {n + 1} of {len(PAGES)}", "style": "caption"},
                {"type": "markdown", "text": text},
                {"type": "progress", "label": "Read", "ratio": (n + 1) / len(PAGES)},
            ]},
            {"key": "nav", "items": nav},
        ],
    }


def _library():
    rows = [{"type": "row", "key": "lighthouse", "title": "The Lighthouse", "subtitle": "A made-up story · page 1 of 4",
             "icon": "doc"}]
    rows += [{"type": "row", "key": "imp-" + name, "title": name, "subtitle": f"Imported · {size} bytes", "icon": "doc"}
             for name, size in _IMPORTED]
    return {"title": "Library", "sections": [
        {"title": "Reading now", "items": rows + [
            {"type": "text", "text": "Open the reader beside any page with the side panel button above."}]},
        {"key": "import", "items": [{"type": "button", "title": "Import books", "action": {"id": "import", "upload": True}}]},
    ]}


def reading(handler, req):
    body = json.loads(req.body) if req.body else {}
    n = _state(body.get("state"))
    action = body.get("action")
    if action == "next":
        n += 1
    elif action == "prev":
        n -= 1
    handler.send_json({"view": _reading(n)})
    return True


def library(handler, req):
    body = json.loads(req.body) if req.body else {}
    if body.get("action") == "import":
        ids = body.get("uploads") or []
        if not ids:
            handler.send_json({"toast": "Import books from Persona on the web"})
            return True
        taken = [_UPLOADS.pop(i, None) for i in ids]
        if any(u is None or len(u["data"]) != u["size"] for u in taken):
            handler.send_json({"error": "no such upload", "code": "not_found"}, 404)
            return True
        _IMPORTED.extend((u["name"], u["size"]) for u in taken)
        handler.send_json({"view": _library(), "toast": f"Imported {len(taken)} book(s)"})
        return True
    handler.send_json({"view": _library()})
    return True


def start_upload(handler, req):
    body = json.loads(req.body) if req.body else {}
    name, size = str(body.get("name", "")), int(body.get("size", -1))
    if not any(name.lower().endswith(a) for a in UPLOAD["accept"]):
        handler.send_json({"error": "Library takes only .txt, .epub files", "code": "upload_type"}, 415)
        return True
    if size < 0 or size > UPLOAD["max_bytes"]:
        handler.send_json({"error": "too large", "code": "upload_too_large"}, 413)
        return True
    uid = "up_" + secrets.token_hex(12)
    _UPLOADS[uid] = {"name": name, "size": size, "data": b""}
    handler.send_json({"id": uid, "name": name, "chunk_bytes": CHUNK})
    return True


def put_chunk(handler, req):
    u = _UPLOADS.get(req.match["upload"])
    if u is None:
        handler.send_json({"error": "no such upload", "code": "not_found"}, 404)
        return True
    offset = int((req.query.get("offset") or ["-1"])[0])
    if offset != len(u["data"]):
        handler.send_json({"error": "wrong offset", "code": "upload_offset"}, 409)
        return True
    u["data"] += req.raw_body if hasattr(req, "raw_body") else (req.body or b"")
    handler.send_json({"received": len(u["data"])})
    return True


def register(d):
    d.help(HELP)
    if not (MODE and d.hub.PLUGINS_MODE):
        return  # off: the catalog lists no reader; the help line stays
    d.hub.EXTENSION_UI_EXTRA.extend([
        {"plugin": EXT, "plugin_name": NAME, "id": "library", "title": "Library", "placement": "nav_page", "size": "full",
         "icon": "doc", "upload": UPLOAD},
        {"plugin": EXT, "plugin_name": NAME, "id": "reading", "title": "Reading", "placement": "side_panel", "size": "full"},
    ])
    d.route(["GET", "POST"], f"/api/v1/extensions/{EXT}/-/ui/reading", reading)
    d.route(["GET", "POST"], f"/api/v1/extensions/{EXT}/-/ui/library", library)
    d.route("POST", f"/api/v1/extensions/{EXT}/-/ui/library/uploads", start_upload)
    d.route("PUT", f"/api/v1/extensions/{EXT}/-/uploads/(?P<upload>[^/?]+)", put_chunk)
    d.on_reset(lambda: (_UPLOADS.clear(), _IMPORTED.clear()))
