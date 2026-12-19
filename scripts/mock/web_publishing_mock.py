"""Published pages with page storage and owner sign-in (#26565, #26631), a domain of scripts/mock/mock_domains.py.

MOCK_WEB_PUBLISHING=1 makes the mock hub a hub with web publishing whose publishing origin is
`http://localhost:<the mock's port>` (the app pairs with 127.0.0.1, so the two are separate origins), and serves:
  - the owner API: GET /api/v1/artifacts/config, GET /api/v1/artifacts (with state_bytes, state_key_count,
    owner_state_locked and guest_append_enabled), GET /api/v1/artifacts/{id}, GET …/{id}/link, …/{id}/versions,
    POST …/{id}/preview-token, PATCH /api/v1/artifacts/{id} (owner_state_locked or guest_append_enabled with
    expected_revision), POST …/{id}/permanent-delete,
    POST …/{id}/restore (409 not_active on a page that is not online);
  - drafts (#26825): GET /api/v1/artifact-drafts (the pending ones), POST /api/v1/artifact-drafts (HTML or ZIP bytes with
    the options in the query, or JSON with `html`; `target_artifact_id` makes a new version that keeps the page's title,
    summary and expiry unless told otherwise, `suggested_expiry_days: -1`; `draft_id` updates that pending draft in place,
    200 instead of 201), GET …/{id}, POST …/{id}/publish (`expires_in_days` left out keeps an update's expiry) and
    POST …/{id}/decline; HTML containing "sk-" gets a secret warning;
  - an update confirmation card in Persona's main conversation (`ix_web_publish`, the web_publish tool's card for a new
    version of Trip checklist that keeps its expiry);
  - page sign-in: POST /api/v1/artifacts/owner-session ({"artifact_id"} or {"return_to"}: public_url, claim_url with a
    60-second one-time code), POST /api/v1/artifacts/owner-sessions/revoke-all;
  - page data: GET /api/v1/artifacts/{id}/state (scope mine|public-read|guest-append, prefix, limit, cursor,
    include_values; guest-append items carry `by`), GET|DELETE …/state/item (scope, key, If-Match), DELETE …/state
    (scope=all|mine|public-read|guest-append), GET …/state/export;
  - the publishing origin: /s/<token>/ (a page that asks __state/_session and shows whether it sees the owner, with a
    "Sign in with Persona" link for visitors), /s/<token>/__persona/claim?c= (sets `persona_owner_dev` only on a
    top-level navigation, `Sec-Fetch-Dest: document`, then 303 to the page), /s/<token>/__persona/login?return_to=
    (302 to the app origin's /artifacts/sign-in), /s/<token>/__state/_session and …/__state/<scope>/item?key=, and a
    preview page at /p/<token>/.
Three made-up pages: Trip checklist (online, with data in every scope, taking visitors' entries, #28536), Reading
tracker (online, no data) and Old launch notes (taken down, with data). GET /mock/web_publishing answers the sessions, the claim requests' headers and
the API calls, and the drafts' states; ?reset=1 puts the fixtures back, ?preview_fail=drop|502|off makes the preview pages
(/p/…) close the connection unanswered or answer 502 (off again with off), ?refuse_claims=<n> makes the next n claim links sign nobody in (so a
page shows what its stored sign-in gives) and ?auto_sign_in=on makes a visitor page follow its own sign-in link at once
(for the apps' handling of it; off again with off). scripts/mock/test_web_publishing_mock.py drives it.
"""
import copy
import hashlib
import io
import json
import os
import secrets
import threading
import time
import zipfile
from datetime import datetime, timedelta, timezone
from urllib.parse import quote, urlencode

MODE = os.environ.get("MOCK_WEB_PUBLISHING", "")

HELP = ("MOCK_WEB_PUBLISHING=1  web publishing with page storage and owner sign-in (#26565, #26631): publishing origin "
        "http://localhost:<port>, three made-up pages (one with data in every scope and visitors' entries, one taken down "
        "with data), the owner "
        "API (owner-session, revoke-all, state list/item/clear/export, the read-only lock) and the pages themselves "
        "with __persona/claim, __persona/login and __state/_session; GET /mock/web_publishing shows sessions and claims, "
        "?reset=1 starts over")

COOKIE = "persona_owner_dev"


def _ts(days=0, hours=0):
    return (datetime.now(timezone.utc) - timedelta(days=days, hours=hours)).strftime("%Y-%m-%dT%H:%M:%SZ")


def _item(value, by, hours, rev=1):
    return {"value": value, "rev": rev, "by": by, "at": _ts(hours=hours)}


SCOPES = ("mine", "public-read", "guest-append")


PAGES = [
    {"artifact_id": "art_trip", "token": "trip_token", "title": "Trip checklist", "summary": "Packing and day plans",
     "status": "active", "revision": 4, "locked": False, "views": 23, "version": 3, "expires_in_days": 20,
     "guest_append": True,
     "state": {
         "mine": {
             "todos": _item([{"text": "Book the ferry", "done": True}, {"text": "Pack rain jackets", "done": False},
                             {"text": "Print the museum tickets", "done": False}], "owner_page", 2, rev=7),
             "settings/theme": _item({"theme": "sunrise", "compact": False}, "owner_page", 30, rev=2),
             "progress:day-1": _item({"walked_km": 8.4, "photos": 37, "note": "Harbour at dawn"}, "assistant", 5, rev=3),
             "progress:day-2": _item({"walked_km": 5.1, "photos": 12}, "owner_app", 1),
         },
         "public-read": {
             "schedule": _item({"day": 1, "stops": ["Old town", "Harbour", "Night market"]}, "owner_page", 26, rev=4),
             "announcement": _item("Meeting point moved to the north gate.", "assistant", 3),
         },
         # Visitors' entries (#28536): keys as the hub picks them (prefix, Unix milliseconds, random hex), one holding
         # HTML and a Markdown link that the apps must show as text, one added by the owner's own page.
         "guest-append": {
             "rsvp/1765330800000-4f1c2a9be3d0": _item({"name": "Mika", "text": "Count me in for Saturday! Bringing snacks."},
                                                      "guest", 30),
             "rsvp/1765339200000-8a2d5e7c1b9f": _item({"name": "Jo", "text": "<b>Can't wait</b>, see [the map](https://example.com/map)"},
                                                      "guest", 28),
             "rsvp/1765346400000-c3b7e9a0d4f2": _item("Thanks, everyone. Bring a rain jacket.", "owner_page", 26),
             "votes/1765350000000-1e6f8b2c7a5d": _item({"choice": "Old town", "seats": {"adults": 2, "kids": 1}}, "guest", 2),
         },
     }},
    {"artifact_id": "art_reading", "token": "reading_token", "title": "Reading tracker", "summary": "Books this winter",
     "status": "active", "revision": 2, "locked": False, "views": 5, "version": 2, "expires_in_days": None,
     "state": {"mine": {}, "public-read": {}, "guest-append": {}}},
    {"artifact_id": "art_old", "token": "old_token", "title": "Old launch notes", "summary": "Retired page",
     "status": "revoked", "revision": 6, "locked": True, "views": 41, "version": 2, "expires_in_days": 4,
     "state": {"mine": {"draft": _item({"lines": 12}, "owner_page", 200),
                        "votes": _item({"yes": 4, "no": 1}, "owner_page", 190)},
               "public-read": {"banner": _item("We launched!", "owner_app", 180)}, "guest-append": {}}},
]


def _later(days):
    return (datetime.now(timezone.utc) + timedelta(days=days)).strftime("%Y-%m-%dT%H:%M:%SZ")


def _version(n, title, by, days, total=18432, files=3):
    return {"version": n, "title": title, "network_level": "standard", "allow_downloads": False,
            "content_sha256": "sha-%d" % n, "total_bytes": total, "file_count": files, "by_kind": by,
            "created_at": _ts(days=days)}


def _size(value):
    return len(json.dumps(value, ensure_ascii=False, separators=(",", ":")).encode())


class WebPublishing:
    def __init__(self, hub=None):
        self.lock = threading.Lock()
        self.hub = hub  # mock_hub.py's globals (scripts/mock/mock_domains.py Hub), for the confirmation card
        self.reset()

    def reset(self):
        with self.lock:
            self.pages = copy.deepcopy(PAGES)
            for p in self.pages:
                days = p.pop("expires_in_days")
                p["expires_at"] = None if days is None else _later(days)
                p["versions"] = [_version(n, p["title"], "owner" if n == 1 else "assistant_confirmed", 12 - n * 3)
                                 for n in range(p["version"], 0, -1)]
            self.drafts = {}  # draft_id -> the draft's record (see draft_record)
            self.next_draft = 1
            self.preview_fail = "off"  # ?preview_fail=drop|502|off: how the preview pages (/p/…) answer
            self.card_draft()
            self.add_card()
            self.claims = {}  # code -> {artifact_id, return_to, expires}
            self.sessions = {}  # sid -> {"revoked": bool}
            self.claim_requests = []  # what each claim request carried
            self.calls = []
            self.refuse_claims = 0  # ?refuse_claims=<n>: the next n claim links sign nobody in
            self.auto_sign_in = False  # ?auto_sign_in=on: a visitor page follows its own sign-in link at once

    # ---- helpers ----

    def page(self, artifact_id):
        return next((p for p in self.pages if p["artifact_id"] == artifact_id), None)

    def page_by_token(self, token):
        return next((p for p in self.pages if p["token"] == token), None)

    @staticmethod
    def port(h):
        return h.server.server_address[1]

    def origin(self, h):
        return "http://localhost:%d" % self.port(h)

    def app_origin(self, h):
        return "http://127.0.0.1:%d" % self.port(h)

    def usage(self, p):
        mine, public, guest = (p["state"].get(sc, {}) for sc in SCOPES)
        return {"mine_bytes": sum(_size(i["value"]) for i in mine.values()), "mine_keys": len(mine),
                "public_read_bytes": sum(_size(i["value"]) for i in public.values()), "public_read_keys": len(public),
                "guest_append_bytes": sum(_size(i["value"]) for i in guest.values()), "guest_append_keys": len(guest)}

    def total(self, p):
        u = self.usage(p)
        return (u["mine_bytes"] + u["public_read_bytes"] + u["guest_append_bytes"],
                u["mine_keys"] + u["public_read_keys"] + u["guest_append_keys"])

    def dto(self, h, p):
        state_bytes, state_keys = self.total(p)
        active = p["status"] == "active"
        return {
            "artifact_id": p["artifact_id"], "title": p["title"], "summary": p["summary"], "status": p["status"],
            "expired": False, "current_version": p["version"], "revision": p["revision"],
            "network_level": p.get("network", "standard"), "allow_downloads": p.get("allow_downloads", False),
            "entry_path": "index.html", "content_sha256": "sha-%s-%d" % (p["artifact_id"], p["version"]),
            "total_bytes": 18432, "file_count": 3, "auto_update_enabled": False, "can_toggle_auto_update": True,
            "view_count": p["views"], "url": (self.origin(h) + "/s/" + p["token"] + "/") if active else None,
            "expires_at": p["expires_at"], "revoked_at": None if active else _ts(days=6),
            "revoked_by_kind": None if active else "owner", "created_at": _ts(days=12), "updated_at": _ts(days=1),
            "state_bytes": state_bytes, "state_key_count": state_keys,
            "owner_state_locked": p["locked"], "guest_append_enabled": bool(p.get("guest_append")),
        }

    def item_dto(self, key, scope, it, values):
        out = {"key": key, "scope": scope, "rev": it["rev"], "bytes": _size(it["value"]), "updated_at": it["at"],
               "updated_by": it["by"]}
        if scope == "guest-append":
            out["by"] = "guest" if it["by"] == "guest" else "owner"
        if values:
            out["value"] = it["value"]
        return out

    def owner_bytes(self):
        return sum(self.total(p)[0] for p in self.pages)

    def note(self, method, path):
        self.calls.append(method + " " + path)

    # ---- owner API ----

    def config(self, h, req):
        return h.send_json({"enabled": True, "public_origin": self.origin(h), "mode": "path", "default_network": "standard",
                            "default_allow_downloads": False, "default_expiry_days": 30, "globally_paused": False,
                            "limits": {"max_site_bytes": 52428800, "max_file_bytes": 10485760, "max_files_per_site": 1000}})

    def list(self, h, req):
        with self.lock:
            return h.send_json({"artifacts": [self.dto(h, p) for p in self.pages], "globally_paused": False})

    # ---- drafts (#26825) ----

    def card_draft(self):
        """The draft behind Persona's update card (ix_web_publish): the assistant's new version of Trip checklist."""
        trip = self.page("art_trip")
        self.drafts["draft_card"] = {
            "id": "draft_card", "source": "assistant_tool", "status": "pending", "title": trip["title"],
            "summary": trip["summary"], "network": "standard", "allow_downloads": False, "target": "art_trip",
            "suggested": -1, "sha": "sha-draft-card", "bytes": 21504, "files": 3, "warnings": [], "revision": 1,
            "created": _ts(hours=1), "updated": _ts(hours=1)}

    def add_card(self):
        """Persona's main conversation waits on the web_publish card for the draft above, as the hub builds it
        (server/internal/assistant/webpublishadapt/card.go): an update that keeps the page's expiry."""
        if self.hub is None:
            return
        trip, d = self.page("art_trip"), self.drafts["draft_card"]
        origin = "http://localhost:%d" % self.hub.PORT
        expiry = trip["expires_at"].replace("T", " ")[:16] + " UTC"
        question = ("**%s**\n\n%s\n\n- Files: 3 (21.0 KB)\n- Network: Standard\n- Downloads: Blocked\n"
                    "- Expiry: Keeps current (%s)\n\n[Open preview](%s/p/preview_draft_card/)\n\n"
                    "Review the preview above, then choose whether to publish this page.") % (
            trip["title"], trip["summary"], expiry, origin)
        card = {
            "id": "ix_web_publish", "machine_id": "server", "session_id": "b2e4d6f8-0000-4000-8000-000000000001",
            "session_title": "Persona", "kind": "question", "created_at": _ts(hours=0), "expires_at": _later(1),
            "tool_name": "web_publish", "summary": "Review and publish: %s" % trip["title"], "format": "markdown",
            "can_cancel": True, "no_hand_back": True, "outward_write": True,
            "questions": [{"header": "Publish page", "question": question, "multi_select": False, "options": [
                {"label": "Publish", "description": "Publish this draft and generate a public link."},
                {"label": "Publish & auto-update in this chat",
                 "description": "Publish now and auto-update later edits from this conversation (rollback supported)."},
                {"label": "Don't publish", "description": "Decline this draft without creating a public link."}]}],
            "tool_input": {
                "draft_id": d["id"], "revision": d["revision"], "content_sha256": d["sha"],
                "preview_url": origin + "/p/preview_draft_card/", "title": d["title"], "summary": d["summary"],
                "target_artifact_id": "art_trip", "network_level": "standard", "allow_downloads": False,
                "suggested_expiry_days": -1, "current_expires_at": trip["expires_at"], "allow_auto_update_opt_in": True,
                "file_count": d["files"], "total_bytes": d["bytes"], "source_kind": "assistant_tool"}}
        ixs = self.hub.INTERACTIONS
        ixs[:] = [x for x in ixs if x.get("id") != card["id"]] + [card]

    def draft_dto(self, h, d):
        out = {"draft_id": d["id"], "source_kind": d["source"], "allow_auto_update_opt_in": d["source"] != "owner_upload",
               "status": d["status"], "title": d["title"], "network_level": d["network"],
               "allow_downloads": d["allow_downloads"], "entry_path": "index.html", "content_sha256": d["sha"],
               "total_bytes": d["bytes"], "file_count": d["files"], "warnings": d["warnings"],
               "suggested_expiry_days": d["suggested"], "revision": d["revision"], "expires_at": _later(1),
               "created_at": d["created"], "updated_at": d["updated"]}
        if d["summary"]:
            out["summary"] = d["summary"]
        if d["source"] == "assistant_tool":
            out["source_conversation"] = "b2e4d6f8-0000-4000-8000-000000000001"
            out["interaction_id"] = "ix_web_publish"
        target = self.page(d["target"]) if d["target"] else None
        if d["target"]:
            out["target_artifact_id"] = d["target"]
        if target is not None:
            if target["expires_at"]:
                out["current_expires_at"] = target["expires_at"]
            else:
                out["current_expiry_long_term"] = True
        if d.get("published_artifact_id"):
            out["published_artifact_id"] = d["published_artifact_id"]
            out["published_version"] = d["published_version"]
        return out

    def preview_url(self, h, d):
        return self.origin(h) + "/p/preview_" + d["id"] + "/" if d["status"] == "pending" else ""

    def list_drafts(self, h, req):
        with self.lock:
            return h.send_json({"drafts": [self.draft_dto(h, d) for d in self.drafts.values() if d["status"] == "pending"]})

    def draft_one(self, h, req):
        with self.lock:
            d = self.drafts.get(req.match["id"])
            if d is None:
                return h.send_json({"error": "Not found", "code": "not_found"}, 404)
            return h.send_json({"draft": self.draft_dto(h, d), "preview_url": self.preview_url(h, d)})

    def create_draft(self, h, req):
        q = {k: v[0] for k, v in req.query.items()}
        ctype = h.headers.get("Content-Type", "").split(";")[0].strip().lower()
        opts = {"title": q.get("title", "").strip(), "network": q.get("network", ""), "target": q.get("target_artifact_id", ""),
                "draft_id": q.get("draft_id", "")}
        summary = q.get("summary") if "summary" in q else None
        downloads = q.get("allow_downloads")
        downloads = None if downloads is None else downloads == "true"
        days = int(q["expires_in_days"]) if q.get("expires_in_days", "").lstrip("-").isdigit() else None
        files, raw = 1, req.body or b""
        if ctype == "application/zip":
            try:
                files = max(1, len([n for n in zipfile.ZipFile(io.BytesIO(raw)).namelist() if not n.endswith("/")]))
            except zipfile.BadZipFile:
                return h.send_json({"error": "This archive could not be read.", "code": "invalid_request"}, 400)
        elif ctype in ("application/json", ""):
            body = req.json()
            raw = (body.get("html") or "").encode()
            for key, name in (("title", "title"), ("network_level", "network"), ("target_artifact_id", "target"),
                              ("draft_id", "draft_id")):
                if body.get(key):
                    opts[name] = str(body[key]).strip()
            if "summary" in body:
                summary = body["summary"]
            if "allow_downloads" in body:
                downloads = bool(body["allow_downloads"])
            if body.get("suggested_expiry_days") is not None:
                days = int(body["suggested_expiry_days"])
        elif ctype != "text/html":
            return h.send_json({"error": "Upload an HTML file or a ZIP.", "code": "invalid_request"}, 400)
        if not raw.strip():
            return h.send_json({"error": "Add an HTML file, a ZIP or HTML text.", "code": "invalid_request"}, 400)
        with self.lock:
            target = None
            if opts["target"]:
                target = self.page(opts["target"])
                if target is None:
                    return h.send_json({"error": "This published page or draft was not found.", "code": "not_found"}, 404)
                if target["status"] != "active":
                    return h.send_json({"error": "This published page is not active.", "code": "not_active"}, 409)
            d = None
            if opts["draft_id"]:
                d = self.drafts.get(opts["draft_id"])
                if d is None or d["source"] != "owner_upload":
                    return h.send_json({"error": "This published page or draft was not found.", "code": "not_found"}, 404)
                if d["status"] != "pending":
                    return h.send_json({"error": "This draft changed. Preview it again.", "code": "draft_changed"}, 409)
            fields = {
                "title": opts["title"] or (target["title"] if target else "Untitled page"),
                "summary": (summary.strip() if summary is not None else (target["summary"] if target else "")),
                "network": opts["network"] or (target.get("network", "standard") if target else "standard"),
                "allow_downloads": downloads if downloads is not None else (target.get("allow_downloads", False) if target else False),
                "target": opts["target"], "suggested": days if days is not None else (-1 if target else 7),
                "sha": hashlib.sha256(raw).hexdigest(), "bytes": len(raw), "files": files, "updated": _ts(),
                "warnings": [{"kind": "secret_suspected", "rule": "api-key", "file": "index.html", "line": 1,
                              "snippet": "sk-…", "message": "Looks like an API key"}] if b"sk-" in raw else []}
            if d is None:
                draft_id = "draft_up%d" % self.next_draft
                self.next_draft += 1
                d = dict(fields, id=draft_id, source="owner_upload", status="pending", revision=1, created=_ts())
                self.drafts[draft_id] = d
                status = 201
            else:
                d.update(fields)
                d["revision"] += 1
                status = 200
            self.note("POST", "/api/v1/artifact-drafts" + (" draft_id=" + opts["draft_id"] if opts["draft_id"] else "") +
                      (" target=" + opts["target"] if opts["target"] else "") +
                      (" expires_in_days=%d" % days if days is not None else ""))
            return h.send_json({"draft": self.draft_dto(h, d), "preview_url": self.preview_url(h, d)}, status)

    def settle_card(self, d):
        if d["id"] == "draft_card":
            ix = self.hub.INTERACTIONS if self.hub is not None else []
            ix[:] = [x for x in ix if x.get("id") != "ix_web_publish"]

    def publish_draft(self, h, req):
        body = req.json()
        with self.lock:
            d = self.drafts.get(req.match["id"])
            if d is None:
                return h.send_json({"error": "Not found", "code": "not_found"}, 404)
            if d["status"] != "pending" or body.get("expected_revision") != d["revision"] or body.get("content_sha256") != d["sha"]:
                return h.send_json({"error": "This draft changed. Preview it again.", "code": "draft_changed"}, 409)
            days = body.get("expires_in_days")
            if d["target"]:
                p = self.page(d["target"])
                if p is None or p["status"] != "active":
                    return h.send_json({"error": "This published page is not active.", "code": "not_active"}, 409)
                p["version"] += 1
                p["versions"].insert(0, _version(p["version"], d["title"], "owner" if d["source"] == "owner_upload"
                                                 else "assistant_confirmed", 0, d["bytes"], d["files"]))
            else:
                n = len(self.pages) + 1
                p = {"artifact_id": "art_new%d" % n, "token": "new%d_token" % n, "status": "active", "revision": 0,
                     "locked": False, "views": 0, "version": 1, "expires_at": None, "state": {"mine": {}, "public-read": {}},
                     "versions": [_version(1, d["title"], "owner", 0, d["bytes"], d["files"])]}
                self.pages.insert(0, p)
                if days is None:
                    days = d["suggested"]
            if days is not None and days != -1:
                p["expires_at"] = None if days == 0 else _later(days)
            p.update(title=d["title"], summary=d["summary"], network=d["network"], allow_downloads=d["allow_downloads"])
            p["revision"] += 1
            d.update(status="published", published_artifact_id=p["artifact_id"], published_version=p["version"])
            self.settle_card(d)
            self.note("POST", req.path + (" expires_in_days=%s" % days if "expires_in_days" in body else " expiry kept"))
            return h.send_json({"artifact": self.dto(h, p)})

    def decline_draft(self, h, req):
        body = req.json()
        with self.lock:
            d = self.drafts.get(req.match["id"])
            if d is None:
                return h.send_json({"error": "Not found", "code": "not_found"}, 404)
            if d["status"] != "pending" or body.get("expected_revision") != d["revision"]:
                return h.send_json({"error": "This draft changed. Preview it again.", "code": "draft_changed"}, 409)
            d["status"] = "declined"
            self.settle_card(d)
            self.note("POST", req.path)
            return h.send_json({"draft": self.draft_dto(h, d)})

    def restore(self, h, req):
        body = req.json()
        with self.lock:
            p = self.page(req.match["id"])
            if p is None:
                return h.send_json({"error": "Not found", "code": "not_found"}, 404)
            if p["status"] != "active":
                return h.send_json({"error": "This published page is not active.", "code": "not_active"}, 409)
            if body.get("expected_revision") != p["revision"]:
                return h.send_json({"error": "This page changed elsewhere. Refresh and try again.", "code": "revision_conflict"}, 409)
            old = next((v for v in p["versions"] if v["version"] == body.get("version")), None)
            if old is None:
                return h.send_json({"error": "Not found", "code": "not_found"}, 404)
            p["version"] += 1
            p["versions"].insert(0, dict(_version(p["version"], old["title"], "restore", 0, old["total_bytes"], old["file_count"]),
                                         note="Restored from v%d" % old["version"]))
            p["revision"] += 1
            self.note("POST", req.path + " v%d" % old["version"])
            return h.send_json({"artifact": self.dto(h, p)})

    def one(self, h, req):
        with self.lock:
            p = self.page(req.match["id"])
            if p is None:
                return h.send_json({"error": "Not found", "code": "not_found"}, 404)
            if req.method == "PATCH":
                body = req.json()
                self.note("PATCH", req.path)
                if body.get("expected_revision") != p["revision"]:
                    return h.send_json({"error": "This page changed.", "code": "revision_conflict"}, 409)
                if "owner_state_locked" in body:
                    p["locked"] = bool(body["owner_state_locked"])
                if "guest_append_enabled" in body:
                    p["guest_append"] = bool(body["guest_append_enabled"])
                p["revision"] += 1
            return h.send_json({"artifact": self.dto(h, p)})

    def link(self, h, req):
        p = self.page(req.match["id"])
        if p is None:
            return h.send_json({"error": "Not found", "code": "not_found"}, 404)
        return h.send_json({"url": self.origin(h) + "/s/" + p["token"] + "/"})

    def versions(self, h, req):
        with self.lock:
            p = self.page(req.match["id"])
            if p is None:
                return h.send_json({"error": "Not found", "code": "not_found"}, 404)
            return h.send_json({"versions": list(p["versions"])})

    def preview_token(self, h, req):
        return h.send_json({"preview_url": self.origin(h) + "/p/preview_" + req.match["id"] + "/",
                            "expires_at": _ts(hours=-1)})

    def permanent_delete(self, h, req):
        with self.lock:
            p = self.page(req.match["id"])
            if p is None:
                return h.send_json({"error": "Not found", "code": "not_found"}, 404)
            if p["status"] != "revoked":
                return h.send_json({"error": "Take the page down first.", "code": "not_revoked"}, 409)
            self.pages.remove(p)
            self.note("POST", req.path)
            return h.send_json({"artifact_id": p["artifact_id"], "deleted": True, "audit_id": "1"})

    def owner_session(self, h, req):
        body = req.json()
        with self.lock:
            artifact_id, return_to = body.get("artifact_id") or "", body.get("return_to") or ""
            if bool(artifact_id) == bool(return_to):
                return h.send_json({"error": "Invalid request", "code": "invalid_request"}, 400)
            if artifact_id:
                p = self.page(artifact_id)
                if p is None:
                    return h.send_json({"error": "Not found", "code": "not_found"}, 404)
                return_to = "/s/" + p["token"] + "/"
            else:
                token = return_to[3:].split("/", 1)[0] if return_to.startswith("/s/") else ""
                p = self.page_by_token(token)
                if p is None:
                    return h.send_json({"error": "Not found", "code": "not_found"}, 404)
            if p["status"] != "active":
                return h.send_json({"error": "The page is not online.", "code": "not_active"}, 409)
            code = secrets.token_urlsafe(24)
            self.claims[code] = {"artifact_id": p["artifact_id"], "return_to": return_to, "expires": time.time() + 60}
            self.note("POST", "/api/v1/artifacts/owner-session " + ("artifact_id" if artifact_id else "return_to"))
            return h.send_json({"public_url": self.origin(h) + "/s/" + p["token"] + "/",
                                "claim_url": self.origin(h) + "/s/" + p["token"] + "/__persona/claim?" + urlencode({"c": code}),
                                "claim_expires_at": datetime.fromtimestamp(time.time() + 60, timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")})

    def revoke_all(self, h, req):
        with self.lock:
            n = sum(1 for s in self.sessions.values() if not s["revoked"])
            for s in self.sessions.values():
                s["revoked"] = True
            self.note("POST", req.path)
            return h.send_json({"revoked": n})

    def state_list(self, h, req):
        q = req.query
        scope = (q.get("scope") or ["mine"])[0]
        prefix = (q.get("prefix") or [""])[0]
        limit = min(int((q.get("limit") or ["100"])[0]), 200)
        cursor = (q.get("cursor") or [""])[0]
        values = (q.get("include_values") or [""])[0] in ("1", "true")
        if values:
            limit = min(limit, 50)
        with self.lock:
            p = self.page(req.match["id"])
            if p is None:
                return h.send_json({"error": "Not found", "code": "not_found"}, 404)
            if scope not in SCOPES:
                return h.send_json({"error": "Invalid request", "code": "invalid_request"}, 400)
            stored = p["state"].setdefault(scope, {})
            keys = sorted(k for k in stored if k.startswith(prefix) and (not cursor or k > cursor))
            page, rest = keys[:limit], keys[limit:]
            return h.send_json({
                "items": [self.item_dto(k, scope, stored[k], values) for k in page],
                "next_cursor": page[-1] if rest else None,
                "usage": self.usage(p), "owner_bytes": self.owner_bytes(),
                "limits": {"max_value_bytes": 262144, "max_page_bytes": 10485760, "max_page_keys": 5000,
                           "max_owner_bytes": 104857600},
                "locked": p["locked"]})

    def state_item(self, h, req):
        scope = (req.query.get("scope") or [""])[0]
        key = (req.query.get("key") or [""])[0]
        with self.lock:
            p = self.page(req.match["id"])
            if p is None or scope not in SCOPES:
                return h.send_json({"error": "Not found", "code": "not_found"}, 404)
            it = p["state"].setdefault(scope, {}).get(key)
            if req.method == "GET":
                if it is None:
                    return h.send_json({"error": "Not found", "code": "not_found"}, 404)
                return h.send_json({"item": self.item_dto(key, scope, it, True)})
            want = h.headers.get("If-Match", "").strip().strip('"')
            if want and (it is None or str(it["rev"]) != want):
                return h.send_json({"error": "This value changed.", "code": "revision_conflict"}, 409)
            self.note("DELETE", req.path + " " + scope + " " + key)
            return h.send_json({"deleted": p["state"][scope].pop(key, None) is not None})

    def state_clear(self, h, req):
        scope = (req.query.get("scope") or ["all"])[0]
        with self.lock:
            p = self.page(req.match["id"])
            if p is None:
                return h.send_json({"error": "Not found", "code": "not_found"}, 404)
            if scope != "all" and scope not in SCOPES:
                return h.send_json({"error": "Invalid request", "code": "invalid_request"}, 400)
            scopes = list(SCOPES) if scope == "all" else [scope]
            n = 0
            for sc in scopes:
                n += len(p["state"].get(sc, {}))
                p["state"][sc] = {}
            self.note("DELETE", req.path + " " + scope)
            return h.send_json({"deleted": n})

    def state_export(self, h, req):
        with self.lock:
            p = self.page(req.match["id"])
            if p is None:
                return h.send_json({"error": "Not found", "code": "not_found"}, 404)
            self.note("GET", req.path)
            out = {"format": "persona.artifact.state.v1", "artifact_id": p["artifact_id"], "title": p["title"],
                   "version": 3, "exported_at": _ts(),
                   "scopes": {sc: {k: {"value": it["value"], "rev": it["rev"], "updated_at": it["at"], "updated_by": it["by"]}
                                   for k, it in p["state"].get(sc, {}).items()} for sc in SCOPES}}
            return h.send_json(out, headers={"Content-Disposition": 'attachment; filename="page-data-%s.json"' % p["artifact_id"]})

    # ---- the publishing origin ----

    def owner_of(self, h):
        for part in h.headers.get("Cookie", "").split(";"):
            name, _, value = part.strip().partition("=")
            if name == COOKIE and value in self.sessions and not self.sessions[value]["revoked"]:
                return True
        return False

    def send_page(self, h, status, html, headers=()):
        data = html.encode()
        h.send_response(status)
        h.send_header("Content-Type", "text/html; charset=utf-8")
        h.send_header("Content-Length", str(len(data)))
        h.send_header("Cache-Control", "no-store")
        for k, v in headers:
            h.send_header(k, v)
        h.end_headers()
        h.wfile.write(data)

    def redirect(self, h, status, location, headers=()):
        h.send_response(status)
        h.send_header("Location", location)
        h.send_header("Content-Length", "0")
        h.send_header("Cache-Control", "no-store")
        for k, v in headers:
            h.send_header(k, v)
        h.end_headers()

    def site(self, h, req):
        token, rest = req.match["token"], req.match["rest"]
        with self.lock:
            p = self.page_by_token(token)
            if p is None or p["status"] != "active":
                return self.send_page(h, 404, "<h1>404</h1>")
            if rest == "__persona/claim":
                code = (req.query.get("c") or [""])[0]
                dest = h.headers.get("Sec-Fetch-Dest", "")
                self.claim_requests.append({"sec_fetch_dest": dest, "sec_fetch_site": h.headers.get("Sec-Fetch-Site", ""),
                                            "known_code": code in self.claims})
                claim = self.claims.get(code) if dest == "document" else None
                if claim is not None and self.refuse_claims > 0:
                    self.refuse_claims -= 1
                    claim = None
                if claim is None or claim["expires"] < time.time():
                    return self.redirect(h, 303, "/s/" + token + "/")
                del self.claims[code]
                sid = secrets.token_urlsafe(32)
                self.sessions[sid] = {"revoked": False}
                return self.redirect(h, 303, claim["return_to"], [
                    ("Set-Cookie", "%s=%s; HttpOnly; SameSite=Lax; Path=/; Max-Age=2592000" % (COOKIE, sid)),
                    ("Referrer-Policy", "no-referrer")])
            if rest == "__persona/login":
                back = (req.query.get("return_to") or ["/s/" + token + "/"])[0]
                return self.redirect(h, 302, self.app_origin(h) + "/artifacts/sign-in?" + urlencode({"return_to": back}))
            if rest == "__state/_session":
                owner = self.owner_of(h)
                return h.send_json({"mode": "owner" if owner else "visitor", "canWriteMine": owner and not p["locked"],
                                    "canWritePublic": owner and not p["locked"]})
            if rest.startswith("__state/") and rest.endswith("/item"):
                scope = rest.split("/")[1]
                key = (req.query.get("key") or [""])[0]
                if scope == "mine" and not self.owner_of(h):
                    return h.send_json({"code": "OWNER_REQUIRED", "error": "Sign in as the owner."}, 401)
                it = p["state"].get(scope, {}).get(key)
                return h.send_json(None if it is None else {"key": key, "scope": scope, "value": it["value"], "rev": it["rev"]})
            if rest == "":
                html = PAGE_HTML.replace("{{title}}", p["title"]).replace("{{auto}}", "true" if self.auto_sign_in else "false")
                return self.send_page(h, 200, html.replace("{{login}}", "/s/%s/__persona/login?return_to=%s" % (token, quote("/s/%s/" % token, safe=""))))
            return self.send_page(h, 404, "<h1>404</h1>")

    def preview(self, h, req):
        if self.preview_fail == "drop":  # the preview's host unreachable: the connection closes unanswered
            h.close_connection = True
            return None
        if self.preview_fail == "502":
            return self.send_page(h, 502, "<h1>502 Bad Gateway</h1>")
        return self.send_page(h, 200, PREVIEW_HTML)

    def state(self, h, req):
        if "reset" in req.query:
            self.reset()
        with self.lock:
            if "refuse_claims" in req.query:
                self.refuse_claims = int(req.query["refuse_claims"][0])
            if "auto_sign_in" in req.query:
                self.auto_sign_in = req.query["auto_sign_in"][0] == "on"
            if "preview_fail" in req.query:
                self.preview_fail = req.query["preview_fail"][0] if req.query["preview_fail"][0] in ("drop", "502") else "off"
            return h.send_json({"sessions": [{"revoked": s["revoked"]} for s in self.sessions.values()],
                                "claim_requests": list(self.claim_requests), "calls": list(self.calls),
                                "drafts": {k: d["status"] for k, d in self.drafts.items()},
                                "preview_fail": self.preview_fail})


PAGE_HTML = """<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>{{title}}</title><style>
:root{color-scheme:light dark;font-family:-apple-system,system-ui,sans-serif}
body{margin:0;padding:24px;background:Canvas;color:CanvasText}
h1{font-size:26px;margin:0 0 4px}.who{display:inline-block;margin:8px 0 20px;padding:4px 10px;border-radius:999px;
background:rgba(52,199,89,.18);font-size:14px}.who.visitor{background:rgba(142,142,147,.2)}
li{margin:10px 0;font-size:17px}.done{text-decoration:line-through;opacity:.6}a{color:#0a84ff}
</style></head><body><h1>{{title}}</h1><div id="who" class="who visitor">Checking…</div>
<ul id="list"></ul><p id="signin" hidden><a href="{{login}}">Sign in with Persona</a></p>
<script>
const h={"X-Persona-State":"1"};
fetch("__state/_session",{headers:h}).then(r=>r.json()).then(s=>{
  const who=document.getElementById("who");
  if(s.mode==="owner"){who.textContent="Signed in as the owner";who.className="who";
    fetch("__state/mine/item?key=todos",{headers:h}).then(r=>r.json()).then(it=>{
      for(const t of (it&&it.value)||[]){const li=document.createElement("li");li.textContent=(t.done?"\\u2713 ":"\\u25CB ")+t.text;
        if(t.done)li.className="done";document.getElementById("list").appendChild(li);}});
  }else{who.textContent="Visitor: read-only";const a=document.querySelector("#signin a");document.getElementById("signin").hidden=false;
    if({{auto}})location.href=a.getAttribute("href");}
});
</script></body></html>"""

PREVIEW_HTML = """<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>Preview</title></head><body style="font-family:-apple-system;padding:24px"><h1>Preview</h1></body></html>"""


def register(d):
    d.help(HELP)
    if MODE != "1":
        return
    wp = WebPublishing(d.hub)
    d.route("GET", "/api/v1/artifacts/config", wp.config)
    d.route("GET", "/api/v1/artifacts", wp.list)
    d.route("GET", "/api/v1/artifact-drafts", wp.list_drafts)
    d.route("POST", "/api/v1/artifact-drafts", wp.create_draft)
    d.route("GET", r"/api/v1/artifact-drafts/(?P<id>[A-Za-z0-9_-]+)", wp.draft_one)
    d.route("POST", r"/api/v1/artifact-drafts/(?P<id>[A-Za-z0-9_-]+)/publish", wp.publish_draft)
    d.route("POST", r"/api/v1/artifact-drafts/(?P<id>[A-Za-z0-9_-]+)/decline", wp.decline_draft)
    d.route("POST", r"/api/v1/artifacts/(?P<id>[A-Za-z0-9_-]+)/restore", wp.restore)
    d.route("POST", "/api/v1/artifacts/owner-session", wp.owner_session)
    d.route("POST", "/api/v1/artifacts/owner-sessions/revoke-all", wp.revoke_all)
    d.route("GET", r"/api/v1/artifacts/(?P<id>[A-Za-z0-9_-]+)/state", wp.state_list)
    d.route("DELETE", r"/api/v1/artifacts/(?P<id>[A-Za-z0-9_-]+)/state", wp.state_clear)
    d.route(("GET", "DELETE"), r"/api/v1/artifacts/(?P<id>[A-Za-z0-9_-]+)/state/item", wp.state_item)
    d.route("GET", r"/api/v1/artifacts/(?P<id>[A-Za-z0-9_-]+)/state/export", wp.state_export)
    d.route("GET", r"/api/v1/artifacts/(?P<id>[A-Za-z0-9_-]+)/link", wp.link)
    d.route("GET", r"/api/v1/artifacts/(?P<id>[A-Za-z0-9_-]+)/versions", wp.versions)
    d.route("POST", r"/api/v1/artifacts/(?P<id>[A-Za-z0-9_-]+)/preview-token", wp.preview_token)
    d.route("POST", r"/api/v1/artifacts/(?P<id>[A-Za-z0-9_-]+)/permanent-delete", wp.permanent_delete)
    d.route(("GET", "PATCH"), r"/api/v1/artifacts/(?P<id>[A-Za-z0-9_-]+)", wp.one)
    d.route("GET", r"/s/(?P<token>[A-Za-z0-9_-]+)/(?P<rest>.*)", wp.site)
    d.route("GET", r"/p/(?P<token>[A-Za-z0-9_-]+)/", wp.preview)
    d.route("GET", "/mock/web_publishing", wp.state)
    d.on_reset(wp.reset)
