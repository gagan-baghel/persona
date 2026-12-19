"""The Integrations projection through the mock Hub's real HTTP routes."""
import unittest

from test_meeting_attendance_mock import Hub, start

PATH = "/api/v1/assistant/integrations"


class IntegrationsProjectionMockTests(Hub, unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.base, stop = start({"MOCK_INTEGRATIONS_MATRIX": "1", "MOCK_CHANNELS": "1"})
        cls.addClassCleanup(stop)

    def test_negotiates_projection_independently_of_the_labs_setting(self):
        roster = self.call("GET", "/api/v1/managers")[1]
        managers = {m["id"]: m for m in roster["managers"]}
        names = []
        for owner, projected, labs in (("assistant", True, True), ("m-3fa21c", True, False),
                                       ("m-9b1001", False, True), ("m-9b1002", False, False)):
            with self.subTest(owner=owner):
                headers = {"X-Persona-Manager": owner}
                self.assertTrue(managers[owner]["online"])
                self.assertEqual(managers[owner].get("integrations_projection_v1"), True if projected else None)
                status, profile = self.call("GET", "/api/v1/assistant", headers=headers)
                self.assertEqual((status, profile["integrations_v2"]), (200, labs))
                self.assertEqual(self.call("PUT", "/api/v1/channels/wechat", {"thread_mode": "per_group_and_topic"}, headers)[0], 200)
                status, channel = self.call("GET", "/api/v1/channels/wechat", headers=headers)
                self.assertEqual((status, channel["thread_mode"]), (200, "per_group_and_topic"))
                self.assertEqual(channel.get("target_override"), {"mode": "groups_and_topics"} if labs else None)
                status, catalog = self.call("GET", PATH, headers=headers)
                detail_status, detail = self.call("GET", PATH + "/channel/wechat", headers=headers)
                self.assertEqual((status, detail_status), (200, 200) if projected else (404, 404))
                if projected:
                    self.assertEqual(catalog["counts"]["all"], len(catalog["items"]))
                    self.assertEqual({item["ref"]["manager"] for item in catalog["items"]}, {owner})
                    self.assertIn(detail["item"], catalog["items"])
                    self.assertEqual(detail["sections"][0]["ref"]["manager"], owner)
                    names.append(detail["item"]["name"])
        self.assertEqual(len(set(names)), 2, "the same id has a different display name under each projection owner")

    def test_alias_and_authoritative_refusals_are_scoped(self):
        work = {"X-Persona-Manager": "m-3fa21c"}
        status, detail = self.call("GET", PATH + "/connector/imessage", headers=work)
        self.assertEqual((status, detail["item"]["ref"]["kind"]), (200, "extension"))
        self.assertTrue(all(s["ref"]["manager"] == work["X-Persona-Manager"] for s in detail["sections"]))
        status, detail = self.call("GET", PATH + "/service/feishu-bot", headers=work)
        self.assertEqual(status, 200)
        self.assertEqual((detail["sections"][0]["edit"], detail["sections"][0]["credentials_read_only"]), ("settings", True))
        self.assertEqual(self.call("GET", PATH + "/channel/missing", headers=work)[0], 404)
        self.assertEqual(self.call("GET", PATH, headers={**work, "X-Mock-Role": "answer"})[0], 403)
        status, answer = self.call("GET", PATH, headers={"X-Persona-Manager": "m-8b04d2"})
        self.assertEqual((status, answer["code"]), (503, "assistant_offline"))
        status, answer = self.call("PUT", "/api/v1/assistant", {"integrations_v2": False}, {"X-Persona-Manager": "assistant"})
        self.assertEqual((status, answer["code"]), (409, "integrations_v2_graduated"))

    def test_capabilities_catalog_is_negotiated_per_manager_and_localized(self):
        roster = self.call("GET", "/api/v1/managers")[1]
        managers = {m["id"]: m for m in roster["managers"]}
        self.assertTrue(managers["assistant"].get("capabilities_catalog_v1"))
        self.assertIsNone(managers["m-3fa21c"].get("capabilities_catalog_v1"))

        status, catalog = self.call("GET", "/api/v1/assistant/capabilities?lang=zh-Hans", headers={"X-Persona-Manager": "assistant"})
        self.assertEqual(status, 200)
        self.assertEqual(catalog["total"], len(catalog["items"]))
        self.assertEqual({item["ref"]["manager"] for item in catalog["items"]}, {"assistant"})
        cats = {c["id"]: c for c in catalog["categories"]}
        self.assertEqual(cats["channels"]["label"], "渠道与消息")
        self.assertIn("study-notes", cats)
        self.assertTrue(any(item["availability"]["state"] == "module_off" for item in catalog["items"]))

        detail_status, detail = self.call("GET", "/api/v1/assistant/capabilities/builtin_module/execution-pools", headers={"X-Persona-Manager": "assistant"})
        self.assertEqual(detail_status, 200)
        self.assertEqual(detail["item"]["ref"], {"manager": "assistant", "kind": "builtin_module", "id": "execution-pools"})
        self.assertTrue(detail["item"].get("contributions"))
        self.assertTrue(any(c.get("names") for c in detail["item"]["contributions"]))

        # Hot module toggle applies live without setting restart_required.
        status, view = self.call("PUT", "/api/v1/assistant/modules", {"module": "second-opinion", "state": "disabled"}, {"X-Persona-Manager": "assistant"})
        self.assertEqual(status, 200)
        self.assertNotIn("second-opinion", view["loaded"])
        self.assertFalse(view["restart_required"])
        status, off_detail = self.call("GET", "/api/v1/assistant/capabilities/builtin_module/second-opinion", headers={"X-Persona-Manager": "assistant"})
        self.assertEqual(status, 200)
        self.assertEqual(off_detail["item"]["availability"]["state"], "module_off")
        self.assertFalse(off_detail["item"]["module_lifecycle"]["restart_required"])

        # Hot re-enable restores available state immediately.
        status, view = self.call("PUT", "/api/v1/assistant/modules", {"module": "second-opinion", "state": "enabled"}, {"X-Persona-Manager": "assistant"})
        self.assertEqual(status, 200)
        self.assertIn("second-opinion", view["loaded"])
        self.assertFalse(view["restart_required"])

        # Cold dormant module re-enable sets restart_required until restart runs.
        status, view = self.call("PUT", "/api/v1/assistant/modules", {"module": "mail", "state": "enabled"}, {"X-Persona-Manager": "assistant"})
        self.assertEqual(status, 200)
        self.assertTrue(view["restart_required"])
        status, mail_detail = self.call("GET", "/api/v1/assistant/capabilities/service/mail", headers={"X-Persona-Manager": "assistant"})
        self.assertEqual(status, 200)
        self.assertTrue(mail_detail["item"]["module_lifecycle"]["restart_required"])
        self.assertTrue(mail_detail["item"]["module_lifecycle"]["enabled"])
        self.assertFalse(mail_detail["item"]["module_lifecycle"]["loaded"])

        self.assertEqual(self.call("GET", "/api/v1/assistant/capabilities", headers={"X-Persona-Manager": "m-3fa21c"})[0], 404)
        self.assertEqual(self.call("GET", "/api/v1/assistant/capabilities", headers={"X-Persona-Manager": "assistant", "X-Mock-Role": "answer"})[0], 403)
        status, offline = self.call("GET", "/api/v1/assistant/capabilities", headers={"X-Persona-Manager": "m-8b04d2"})
        self.assertEqual((status, offline["code"]), (503, "assistant_offline"))


class LegacyIntegrationsMockTests(Hub, unittest.TestCase):
    def test_retains_the_old_hub_and_labs_round_trip(self):
        self.base, stop = start({"MOCK_MANAGERS": "0", "MOCK_CHANNELS": "1"})
        self.addCleanup(stop)
        self.assertEqual(self.call("GET", "/api/v1/managers"), (404, {"error": "not found"}))
        self.assertEqual(self.call("GET", PATH)[0], 404)
        self.assertEqual(self.call("GET", "/api/v1/channels")[0], 200)
        status, profile = self.call("PUT", "/api/v1/assistant", {"integrations_v2": False, "expected_integrations_v2": True},
                                    {"X-Persona-Manager": "assistant"})
        self.assertEqual((status, profile["integrations_v2"]), (200, False))


if __name__ == "__main__":
    unittest.main()
