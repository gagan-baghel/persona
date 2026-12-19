"""MOCK_WEB_PUBLISHING=1 (scripts/mock/web_publishing_mock.py): published pages with page data and owner sign-in for the
apps' screens (#26631). The claim link signs a browser in only on a top-level navigation, once; page data reads, deletes,
clears and exports; the read-only lock needs the page's revision; sign-out of all pages ends every session. Drafts
(#26825): a new version keeps the page's expiry unless told otherwise, a draft_id updates the draft in place, restore
refuses a page that is not online, and the preview pages can be made to fail. Visitors' entries (#28536): the
guest-append scope lists with values and `by`, counts in the page's totals, and deletes and clears."""
import json
import socket
import unittest
from http.client import HTTPConnection
from urllib.parse import urlparse

from test_mock_hub_mesh import Mock


def free_port():
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


class WebPublishingMockTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.port = free_port()
        cls.hub = Mock(cls.port, MOCK_WEB_PUBLISHING="1")
        cls.addClassCleanup(cls.hub.stop)

    def setUp(self):
        self.call("GET", "/mock/web_publishing?reset=1")

    def call(self, method, path, body=None, headers=None):
        conn = HTTPConnection("127.0.0.1", self.port, timeout=5)
        data = json.dumps(body).encode() if body is not None else None
        conn.request(method, path, body=data, headers=dict({"Authorization": "Bearer mock"}, **(headers or {})))
        res = conn.getresponse()
        raw = res.read()
        conn.close()
        try:
            payload = json.loads(raw) if raw else None
        except ValueError:
            payload = raw.decode()
        return res.status, dict(res.getheaders()), payload

    def test_lists_pages_with_their_data_totals_on_a_separate_publishing_origin(self):
        _, _, config = self.call("GET", "/api/v1/artifacts/config")
        self.assertEqual(config["public_origin"], "http://localhost:%d" % self.port)
        _, _, listed = self.call("GET", "/api/v1/artifacts")
        pages = {a["artifact_id"]: a for a in listed["artifacts"]}
        self.assertEqual(pages["art_trip"]["state_key_count"], 10)
        self.assertTrue(pages["art_trip"]["guest_append_enabled"])
        self.assertFalse(pages["art_reading"]["guest_append_enabled"])
        self.assertGreater(pages["art_trip"]["state_bytes"], 0)
        self.assertEqual(pages["art_reading"]["state_key_count"], 0)
        self.assertTrue(pages["art_old"]["owner_state_locked"])
        self.assertIsNone(pages["art_old"]["url"])

    def test_claim_signs_in_once_and_only_on_a_document_navigation(self):
        _, _, session = self.call("POST", "/api/v1/artifacts/owner-session", {"artifact_id": "art_trip"})
        self.assertEqual(session["public_url"], "http://localhost:%d/s/trip_token/" % self.port)
        claim = urlparse(session["claim_url"])
        self.assertEqual(claim.path, "/s/trip_token/__persona/claim")
        target = claim.path + "?" + claim.query
        status, headers, _ = self.call("GET", target)  # a link preview: no Sec-Fetch-Dest
        self.assertEqual((status, headers.get("Set-Cookie")), (303, None))
        status, headers, _ = self.call("GET", target, headers={"Sec-Fetch-Dest": "document"})
        self.assertEqual(status, 303)
        self.assertEqual(headers["Location"], "/s/trip_token/")
        cookie = headers["Set-Cookie"].split(";")[0]
        self.assertIn("HttpOnly", headers["Set-Cookie"])
        _, _, me = self.call("GET", "/s/trip_token/__state/_session", headers={"Cookie": cookie})
        self.assertEqual(me["mode"], "owner")
        status, headers, _ = self.call("GET", target, headers={"Sec-Fetch-Dest": "document"})  # replayed
        self.assertEqual((status, headers.get("Set-Cookie")), (303, None))
        _, _, seen = self.call("GET", "/mock/web_publishing")
        self.assertEqual([c["sec_fetch_dest"] for c in seen["claim_requests"]], ["", "document", "document"])

        _, _, revoked = self.call("POST", "/api/v1/artifacts/owner-sessions/revoke-all")
        self.assertEqual(revoked, {"revoked": 1})
        _, _, me = self.call("GET", "/s/trip_token/__state/_session", headers={"Cookie": cookie})
        self.assertEqual(me["mode"], "visitor")

    def test_switches_refuse_claims_and_make_visitor_pages_sign_in(self):
        _, _, session = self.call("POST", "/api/v1/artifacts/owner-session", {"artifact_id": "art_trip"})
        claim = urlparse(session["claim_url"])
        self.call("GET", "/mock/web_publishing?refuse_claims=1&auto_sign_in=on")
        status, headers, _ = self.call("GET", claim.path + "?" + claim.query, headers={"Sec-Fetch-Dest": "document"})
        self.assertEqual((status, headers.get("Set-Cookie")), (303, None))
        _, _, session = self.call("POST", "/api/v1/artifacts/owner-session", {"artifact_id": "art_trip"})
        claim = urlparse(session["claim_url"])
        _, headers, _ = self.call("GET", claim.path + "?" + claim.query, headers={"Sec-Fetch-Dest": "document"})
        self.assertIn("Set-Cookie", headers)  # only the next one was refused
        _, _, page = self.call("GET", "/s/trip_token/")
        self.assertIn("if(true)location.href", page)
        self.call("GET", "/mock/web_publishing?auto_sign_in=off")
        _, _, page = self.call("GET", "/s/trip_token/")
        self.assertIn("if(false)location.href", page)

    def test_page_sign_in_redirects_to_the_app_origin_and_return_to_mints_a_claim(self):
        status, headers, _ = self.call("GET", "/s/trip_token/__persona/login?return_to=%2Fs%2Ftrip_token%2Fday-2")
        self.assertEqual(status, 302)
        self.assertTrue(headers["Location"].startswith("http://127.0.0.1:%d/artifacts/sign-in?return_to=" % self.port))
        _, _, session = self.call("POST", "/api/v1/artifacts/owner-session", {"return_to": "/s/trip_token/day-2"})
        self.assertIn("/s/trip_token/__persona/claim?c=", session["claim_url"])
        status, _, _ = self.call("POST", "/api/v1/artifacts/owner-session", {"artifact_id": "art_old"})
        self.assertEqual(status, 409)

    def test_page_data_list_item_delete_clear_and_export(self):
        _, _, page = self.call("GET", "/api/v1/artifacts/art_trip/state?scope=mine&limit=2")
        self.assertEqual([i["key"] for i in page["items"]], ["progress:day-1", "progress:day-2"])
        self.assertEqual(page["items"][0]["updated_by"], "assistant")
        self.assertEqual(page["usage"]["mine_keys"], 4)
        _, _, more = self.call("GET", "/api/v1/artifacts/art_trip/state?scope=mine&limit=2&cursor=" + page["next_cursor"])
        self.assertEqual([i["key"] for i in more["items"]], ["settings/theme", "todos"])
        self.assertIsNone(more["next_cursor"])
        _, _, found = self.call("GET", "/api/v1/artifacts/art_trip/state?scope=mine&prefix=progress")
        self.assertEqual(len(found["items"]), 2)

        _, _, item = self.call("GET", "/api/v1/artifacts/art_trip/state/item?scope=mine&key=todos")
        self.assertEqual(item["item"]["value"][0]["text"], "Book the ferry")
        status, _, _ = self.call("DELETE", "/api/v1/artifacts/art_trip/state/item?scope=mine&key=todos", headers={"If-Match": '"1"'})
        self.assertEqual(status, 409)
        _, _, gone = self.call("DELETE", "/api/v1/artifacts/art_trip/state/item?scope=mine&key=todos", headers={"If-Match": '"7"'})
        self.assertEqual(gone, {"deleted": True})

        _, headers, export = self.call("GET", "/api/v1/artifacts/art_trip/state/export?scope=all")
        self.assertEqual(export["format"], "persona.artifact.state.v1")
        self.assertIn("attachment", headers["Content-Disposition"])
        self.assertNotIn("todos", export["scopes"]["mine"])
        _, _, cleared = self.call("DELETE", "/api/v1/artifacts/art_trip/state?scope=public-read")
        self.assertEqual(cleared, {"deleted": 2})

    def test_visitors_entries_list_with_values_count_and_clear(self):
        _, _, page = self.call("GET", "/api/v1/artifacts/art_trip/state?scope=guest-append&include_values=1")
        self.assertEqual(len(page["items"]), 4)
        self.assertEqual([i["by"] for i in page["items"]], ["guest", "guest", "owner", "guest"])
        self.assertEqual(page["items"][0]["value"], {"name": "Mika", "text": "Count me in for Saturday! Bringing snacks."})
        self.assertEqual(page["usage"]["guest_append_keys"], 4)
        self.assertGreater(page["usage"]["guest_append_bytes"], 0)
        _, _, bare = self.call("GET", "/api/v1/artifacts/art_trip/state?scope=guest-append")
        self.assertNotIn("value", bare["items"][0])
        _, _, mine = self.call("GET", "/api/v1/artifacts/art_trip/state?scope=mine")
        self.assertNotIn("by", mine["items"][0])

        key = page["items"][0]["key"]
        _, _, gone = self.call("DELETE", "/api/v1/artifacts/art_trip/state/item?scope=guest-append&key=" + key,
                               headers={"If-Match": '"1"'})
        self.assertEqual(gone, {"deleted": True})
        _, _, export = self.call("GET", "/api/v1/artifacts/art_trip/state/export?scope=all")
        self.assertEqual(len(export["scopes"]["guest-append"]), 3)
        _, _, cleared = self.call("DELETE", "/api/v1/artifacts/art_trip/state?scope=guest-append")
        self.assertEqual(cleared, {"deleted": 3})
        _, _, listed = self.call("GET", "/api/v1/artifacts")
        trip = next(a for a in listed["artifacts"] if a["artifact_id"] == "art_trip")
        self.assertEqual(trip["state_key_count"], 6)

    def test_read_only_lock_needs_the_current_revision(self):
        status, _, _ = self.call("PATCH", "/api/v1/artifacts/art_trip", {"expected_revision": 1, "owner_state_locked": True})
        self.assertEqual(status, 409)
        _, _, changed = self.call("PATCH", "/api/v1/artifacts/art_trip", {"expected_revision": 4, "owner_state_locked": True})
        self.assertTrue(changed["artifact"]["owner_state_locked"])
        self.assertEqual(changed["artifact"]["revision"], 5)

    def upload(self, path, data, content_type):
        conn = HTTPConnection("127.0.0.1", self.port, timeout=5)
        conn.request("POST", path, body=data, headers={"Authorization": "Bearer mock", "Content-Type": content_type})
        res = conn.getresponse()
        payload = json.loads(res.read())
        conn.close()
        return res.status, payload

    def test_a_new_version_keeps_the_expiry_and_a_draft_id_updates_the_draft_in_place(self):
        _, _, before = self.call("GET", "/api/v1/artifacts/art_trip")
        status, created = self.upload("/api/v1/artifact-drafts?title=Trip+checklist&target_artifact_id=art_trip",
                                      b"<!doctype html><p>v4</p>", "text/html")
        self.assertEqual(status, 201)
        draft = created["draft"]
        self.assertEqual(draft["suggested_expiry_days"], -1)
        self.assertEqual(draft["summary"], "Packing and day plans")
        self.assertEqual(draft["current_expires_at"], before["artifact"]["expires_at"])
        self.assertTrue(created["preview_url"].endswith("/p/preview_%s/" % draft["draft_id"]))

        status, _, reused = self.call("POST", "/api/v1/artifact-drafts", {
            "draft_id": draft["draft_id"], "title": "Trip checklist", "target_artifact_id": "art_trip", "html": "<p>v4b</p>"})
        self.assertEqual((status, reused["draft"]["draft_id"], reused["draft"]["revision"]), (200, draft["draft_id"], 2))
        _, _, listed = self.call("GET", "/api/v1/artifact-drafts")
        self.assertEqual([d["draft_id"] for d in listed["drafts"]], ["draft_card", draft["draft_id"]])

        _, _, published = self.call("POST", "/api/v1/artifact-drafts/%s/publish" % draft["draft_id"], {
            "expected_revision": 2, "content_sha256": reused["draft"]["content_sha256"], "confirmed": True, "auto_update": False})
        page = published["artifact"]
        self.assertEqual((page["current_version"], page["expires_at"]), (4, before["artifact"]["expires_at"]))
        _, _, state = self.call("GET", "/mock/web_publishing")
        self.assertIn("POST /api/v1/artifact-drafts/%s/publish expiry kept" % draft["draft_id"], state["calls"])

    def test_decline_settles_a_draft_and_the_card_draft_leaves_the_conversation(self):
        _, _, card = self.call("GET", "/api/v1/artifact-drafts/draft_card")
        self.assertEqual(card["draft"]["target_artifact_id"], "art_trip")
        status, _, declined = self.call("POST", "/api/v1/artifact-drafts/draft_card/decline", {"expected_revision": 1})
        self.assertEqual((status, declined["draft"]["status"]), (200, "declined"))
        _, _, state = self.call("GET", "/mock/web_publishing")
        self.assertEqual(state["drafts"]["draft_card"], "declined")
        status, _, _ = self.call("POST", "/api/v1/artifact-drafts/draft_card/decline", {"expected_revision": 1})
        self.assertEqual(status, 409)

    def test_restore_makes_a_new_version_only_on_a_page_that_is_online(self):
        status, _, refused = self.call("POST", "/api/v1/artifacts/art_old/restore", {"version": 1, "expected_revision": 6})
        self.assertEqual((status, refused["code"]), (409, "not_active"))
        _, _, restored = self.call("POST", "/api/v1/artifacts/art_trip/restore", {"version": 1, "expected_revision": 4})
        self.assertEqual(restored["artifact"]["current_version"], 4)
        _, _, versions = self.call("GET", "/api/v1/artifacts/art_trip/versions")
        self.assertEqual(versions["versions"][0]["by_kind"], "restore")

    def test_preview_pages_can_fail(self):
        self.call("GET", "/mock/web_publishing?preview_fail=502")
        status, _, _ = self.call("GET", "/p/preview_draft_card/")
        self.assertEqual(status, 502)
        self.call("GET", "/mock/web_publishing?preview_fail=off")
        status, _, _ = self.call("GET", "/p/preview_draft_card/")
        self.assertEqual(status, 200)


if __name__ == "__main__":
    unittest.main()
