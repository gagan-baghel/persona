"""Feishu document reads through the hub's own lark-cli (#22873)."""
import os
import re
from urllib.parse import urlsplit


READ_PATH = "/api/v1/lark/raw/documents/read"
DOMAINS = ("feishu.cn", "larksuite.com", "larkoffice.com")
DOC_PATH = re.compile(r"/(docx|wiki)/([A-Za-z0-9]+)/?")
OTHER_PATH = re.compile(r"/(docs|doc|sheets|base|mindnotes|slides|file)/[^/]+")


def register(d):
    d.help("MOCK_LARK_DOCS_ONLY=1  The hub reads Feishu docx and wiki through lark-cli. The main conversation links to a sample document.")
    if os.environ.get("MOCK_LARK_DOCS_ONLY") != "1":
        return

    hub = d.hub
    d.feature("lark_docs")
    d.drop_feature(*hub.LARK_PLUGIN_FEATURES, "lark_doc_comments")
    hub.LEGACY_CONNECTORS[:] = [c for c in hub.LEGACY_CONNECTORS if c["id"] != "lark"]
    hub.ITEMS[hub.ASK1].append(hub.it("assistant", "text", 0, text="评审文档在这里：[新版图标评审](https://example.feishu.cn/docx/AbC123)。"))

    document = {
        "title": hub.LARK_DOCUMENT["title"], "outline": [], "partial": False, "isBase": False,
        "content": {"type": "doc", "content": [
            hub.LARK_DOCUMENT["content"]["content"][1],
            {"type": "image", "attrs": {"caption": "新版图标预览", "alt": ""}},
        ]},
    }

    def read(handler, request):
        fmt = request.query.get("format", ["json"])[0]
        if fmt == "markdown":
            return handler.send_json({"error": "only format=json is read here", "code": "DOCUMENT_FORMAT_UNSUPPORTED"}, 422)
        if fmt != "json":
            return handler.send_json({"error": "format must be json", "code": "bad_request"}, 400)
        try:
            link = urlsplit(request.query.get("url", [""])[0])
            host = link.hostname or ""
        except ValueError:
            return handler.send_json({"error": "url must be a Feishu document link", "code": "bad_request"}, 400)
        if link.scheme in ("http", "https") and link.username is None and any(
            host == domain or host.endswith("." + domain) for domain in DOMAINS
        ):
            match = DOC_PATH.fullmatch(link.path)
            if match:
                kind, token = match.groups()
                return handler.send_json({**document, "type": kind, "token": token, "url": f"https://{host}/{kind}/{token}"})
            if OTHER_PATH.match(link.path):
                return handler.send_json({"error": "this kind of Feishu document is not read here",
                                          "code": "DOCUMENT_FORMAT_UNSUPPORTED"}, 422)
        return handler.send_json({"error": "url must be a Feishu document link", "code": "bad_request"}, 400)

    d.route("GET", READ_PATH, read)
    d.route(["GET", "POST", "PUT", "PATCH", "DELETE"], r"/api/v1/lark/.*",
            lambda h, req: h.send_json({"error": "not found"}, 404))
