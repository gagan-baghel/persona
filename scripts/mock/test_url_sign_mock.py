"""Signed file URLs on the fake hub (#29512, scripts/mock/url_sign_mock.py): with MOCK_URL_SIGN=1 the hub lists url_sign,
signs /api/v1/ paths, serves a signed GET with no-store while the signature lives and refuses it with 401 after; without
the switch, POST /api/v1/auth/url-sign answers 404 as a hub from before signed URLs."""
import time
import unittest
from urllib.error import HTTPError
from urllib.request import Request, urlopen

from test_machine_alerts_mock import call, start, stop


def fetch(base, path):
    """(status, Cache-Control) of a GET with no token, as an <img> sends it."""
    try:
        with urlopen(Request(base + path), timeout=10) as response:
            response.read()
            return response.status, response.headers.get_all("Cache-Control") or []
    except HTTPError as e:
        e.close()
        return e.code, []


def a_look_file(base):
    _, answer = call(base, "/api/v1/looks")
    look = next(v for v in answer["looks"] if v.get("source") == "extension")
    return "/api/v1/personas/%s/%s?rev=%s" % (look["id"], look["manifest"]["avatar"]["svg"], look["rev"])


class SignedURLsTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.process, cls.log, cls.base = start({"MOCK_URL_SIGN": "1", "MOCK_URL_SIGN_TTL": "2", "MOCK_LOOKS": "example"})
        cls.addClassCleanup(stop, cls.process, cls.log)

    def test_the_hub_lists_url_sign(self):
        _, health = call(self.base, "/api/v1/health")
        self.assertIn("url_sign", health["features"])

    def test_a_signed_file_loads_until_its_signature_expires(self):
        path = a_look_file(self.base)
        status, answer = call(self.base, "/api/v1/auth/url-sign", "POST", {"urls": [path]})
        self.assertEqual(status, 200)
        signed = answer["urls"][0]
        self.assertTrue(signed.startswith(path + "&sig=v1."))
        self.assertIn("expires_at", answer)
        status, cache = fetch(self.base, signed)
        self.assertEqual(status, 200)
        self.assertIn("private, no-store", cache)
        time.sleep(2.5)
        self.assertEqual(fetch(self.base, signed)[0], 401)
        self.assertEqual(fetch(self.base, path + "&sig=v1.never-made")[0], 401)

    def test_a_request_without_a_signature_is_answered_as_before(self):
        status, cache = fetch(self.base, a_look_file(self.base))
        self.assertEqual(status, 200)
        self.assertNotIn("private, no-store", cache)

    def test_only_api_paths_are_signed(self):
        status, _ = call(self.base, "/api/v1/auth/url-sign", "POST", {"urls": ["https://example.com/x.png"]})
        self.assertEqual(status, 400)


class WithoutSignedURLsTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.process, cls.log, cls.base = start({})
        cls.addClassCleanup(stop, cls.process, cls.log)

    def test_sign_requests_answer_404_like_an_older_hub(self):
        _, health = call(self.base, "/api/v1/health")
        self.assertNotIn("url_sign", health["features"])
        status, _ = call(self.base, "/api/v1/auth/url-sign", "POST", {"urls": ["/api/v1/looks"]})
        self.assertEqual(status, 404)


if __name__ == "__main__":
    unittest.main()
