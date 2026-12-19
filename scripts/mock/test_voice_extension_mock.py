"""Voice settings retain their plugin/extension API contract after moving to a domain (#29133)."""
import os
import unittest
from unittest.mock import patch

import voice_extension_mock
from test_mock_domains import FakeHandler, registry
from test_phone_primary_mock import MockHub


class VoiceExtensionTests(unittest.TestCase):
    def start(self, mode, **env):
        clean = {k: v for k, v in os.environ.items() if not k.startswith("MOCK_")}
        with patch.dict(os.environ, clean, clear=True):
            return MockHub(self, MOCK_EXTENSIONS="1", MOCK_VOICE_EXTENSION=mode, **env)

    def call(self, hub, method, path, body=None, status=200):
        code, result = hub.request(method, path, body, {"Authorization": "Bearer mock"})
        self.assertEqual(code, status, result)
        return result

    def detail(self, hub, api="plugins"):
        return self.call(hub, "GET", "/api/v1/" + api + "/voice/-/")

    def test_disabled_domain_leaves_routes_and_state_untouched(self):
        for plugins, mode in [("", "1"), ("", "keys"), ("1", "")]:
            with self.subTest(plugins=plugins, mode=mode):
                original = lambda pl: pl
                namespace = {"PLUGINS_MODE": plugins, "PLUGINS": {"existing": {}}, "_plugin_needs": original}
                r, d = registry(namespace)
                with patch.dict(os.environ, {"MOCK_VOICE_EXTENSION": mode}):
                    voice_extension_mock.register(d)
                self.assertEqual(namespace["PLUGINS"], {"existing": {}})
                self.assertIs(namespace["_plugin_needs"], original)
                for method in ("GET", "PUT", "DELETE", "POST", "PATCH"):
                    for path in ("/api/v1/plugins/voice/info", "/api/v1/extensions/voice/-/secrets/key"):
                        self.assertFalse(r.http(FakeHandler(path), method, path, b"{}"))

    def test_strict_keys_refuse_values_and_references_until_their_own_address(self):
        hub = self.start("1")
        initial = self.detail(hub)
        self.assertEqual(initial["source"], "builtin")
        self.assertEqual(initial["status"], "needs_setup")
        self.assertEqual([f["name"] for f in initial["form"]["fields"]],
                         ["url", "name", "dialect", "models", "default_model", "owner", "tts_url", "tts_model"])
        self.assertEqual([s["name"] for s in initial["secrets"]], ["key", "tts_key"])
        self.assertEqual(self.call(hub, "GET", "/api/v1/plugins/voice/info")["setup"], "url_and_key")
        config = {}
        for key, (field, refusal) in voice_extension_mock._VOICE_KEY_URL.items():
            for api in ("plugins", "extensions"):
                path = "/api/v1/" + api + "/voice/-/secrets/" + key
                for body in ({"value": "example-key"}, {"reference": "op://Example/Voice/credential"}):
                    self.assertEqual(self.call(hub, "PUT", path, body, 400),
                                     {"error": refusal, "code": "needs_url"})
                self.assertFalse(next(s for s in self.detail(hub)["secrets"] if s["name"] == key)["set"])
            config[field] = "wss://voice.example/v1/live" if field == "url" else "https://tts.example"
            self.call(hub, "PUT", "/api/v1/extensions/voice/-/config", {"config": config})
            path = "/api/v1/extensions/voice/-/secrets/" + key
            saved = self.call(hub, "PUT", path, {"value": "example-key"})
            secret = next(s for s in saved["secrets"] if s["name"] == key)
            self.assertTrue(secret["set"])
            self.assertNotIn("value", secret)
            saved = self.call(hub, "PUT", path, {"reference": "op://Example/Voice/credential"})
            self.assertEqual(next(s for s in saved["secrets"] if s["name"] == key)["reference"]["provider"],
                             "example-vault")
            saved = self.call(hub, "PUT", path, {"value": "replacement"})
            self.assertNotIn("reference", next(s for s in saved["secrets"] if s["name"] == key))
        self.assertEqual(self.detail(hub, "extensions")["status"], "running")
        self.assertEqual(self.call(hub, "GET", "/api/v1/extensions/voice/info"), {"protocol": 2, "features": []})
        self.call(hub, "PUT", "/api/v1/plugins/voice/-/enabled", {"enabled": False})
        self.assertEqual(self.detail(hub)["status"], "disabled")
        self.call(hub, "PUT", "/api/v1/plugins/voice/-/enabled", {"enabled": True})
        for key in ("key", "tts_key"):
            self.call(hub, "DELETE", "/api/v1/plugins/voice/-/secrets/" + key)
        self.assertEqual(self.call(hub, "GET", "/api/v1/plugins/voice/info")["setup"], "key")
        self.call(hub, "PUT", "/api/v1/plugins/voice/-/config", {"config": {}})
        self.assertEqual(self.detail(hub), initial)

    def test_keys_and_other_nonempty_modes_keep_permissive_behavior(self):
        for mode in ("keys", "other"):
            with self.subTest(mode=mode):
                hub = self.start(mode)
                for key in ("key", "tts_key"):
                    self.call(hub, "PUT", "/api/v1/plugins/voice/-/secrets/" + key, {"value": "example-key"})
                self.assertEqual(self.call(hub, "GET", "/api/v1/plugins/voice/info")["setup"], "url")
                saved = self.detail(hub)
                self.call(hub, "GET", "/mock/reset")
                self.assertEqual(self.detail(hub), saved)  # The existing reset does not clear extension settings.
                for api in ("plugins", "extensions"):
                    result = self.call(hub, "GET", "/api/v1/" + api)
                    voice = next(p for p in result[api] if p["id"] == "voice")
                    self.assertEqual(voice["status"], "needs_setup")
                    self.assertEqual(voice["needs_setup"], saved["needs_setup"])

    def test_unrelated_routes_and_legacy_extensions_are_not_intercepted(self):
        original = lambda pl: pl
        namespace = {"PLUGINS_MODE": "1", "EXTENSIONS_API": False, "PLUGINS": {},
                     "_RUNS": {}, "_plugin_needs": original}
        r, d = registry(namespace)
        with patch.dict(os.environ, {"MOCK_VOICE_EXTENSION": "1"}):
            voice_extension_mock.register(d)
        other = {"id": "other"}
        self.assertIs(namespace["_plugin_needs"](other), other)
        for path in ("/api/v1/extensions/voice/info", "/api/v1/extensions/voice/-/secrets/key",
                     "/api/v1/plugins/other/-/secrets/key", "/api/v1/plugins/voice/-/secrets/unknown",
                     "/api/v1/plugins/voice/-/secrets/key/", "/api/v1/plugins/voice/-/config"):
            self.assertFalse(r.http(FakeHandler(path), "PUT", path, b"{}"))
        path = "/api/v1/plugins/voice/info"
        for method in ("GET", "POST", "PUT", "PATCH", "DELETE"):
            h = FakeHandler(path)
            self.assertTrue(r.http(h, method, path))
            self.assertEqual(h.sent, [(200, {"protocol": 2, "features": [], "setup": "url_and_key"})])


if __name__ == "__main__":
    unittest.main()
