"""Exercise the mock's Inbox channels and scopes (#21259, MOCK_INBOX_SCOPES): the made-up connectors' items carry their
channels, the scopes list by provider, a scope narrows the list by the protocol's rule (a channel is its source and its
id together), an unknown or gone scope is 404, a provider down answers 503 for its scopes and is listed as unavailable
instead of them, an older hub has no scopes and ignores ?scope, and without the switch the hub answers as before."""
import json
import os
from pathlib import Path
import socket
import subprocess
import tempfile
import time
import unittest
from urllib.error import HTTPError, URLError
from urllib.parse import quote
from urllib.request import ProxyHandler, build_opener
import mock_process

# The mock is on loopback: a proxy from the environment must not get in the way.
urlopen = build_opener(ProxyHandler({})).open

REVIEWER = "example-agents/agents/agent:reviewer"
RELEASE = "example-agents/agents/agent:release"
EXAMPLE = "example-projects/projects/source:examplechat"
EXAMPLE_ITEMS = {"examplechat:release-1", "examplechat:design-1", "examplechat:lucy-1", "examplechat:ci-1", "examplechat:digest-1"}


class InboxScopesMockTests(unittest.TestCase):
    mode = "1"

    @classmethod
    def setUpClass(cls):
        with socket.socket() as sock:
            sock.bind(("127.0.0.1", 0))
            port = sock.getsockname()[1]
        cls.base = f"http://127.0.0.1:{port}"
        cls.log = tempfile.TemporaryFile()
        cls.process = subprocess.Popen(
            ["python3", "-I", str(Path(__file__).with_name("mock_hub.py"))],
            env=dict(os.environ, PORT=str(port), MOCK_INBOX_SCOPES=cls.mode), stdout=cls.log, stderr=cls.log)
        cls.addClassCleanup(cls.stop)
        for _ in range(60):
            if cls.process.poll() is not None:
                raise RuntimeError("mock hub exited before startup")
            try:
                with urlopen(cls.base + "/api/v1/health", timeout=1):
                    return
            except (URLError, TimeoutError):
                time.sleep(0.1)
        raise RuntimeError("mock hub startup timed out")

    @classmethod
    def stop(cls):
        mock_process.stop(cls.process)
        cls.log.close()

    def get(self, path):
        with urlopen(self.base + path, timeout=3) as response:
            return json.load(response)

    def refused(self, path):
        """The status and body of a request the mock refuses."""
        with self.assertRaises(HTTPError) as caught:
            self.get(path)
        with caught.exception as e:
            return e.code, json.load(e)

    def scoped(self, sid):
        return self.get("/api/v1/inbox?sources=all&scope=" + quote(sid, safe=""))


class WithScopes(InboxScopesMockTests):
    def tearDown(self):
        self.get("/mock/inbox_scopes?state=ok")

    def test_the_items_carry_their_channels(self):
        listed = {x["id"]: x for x in self.get("/api/v1/inbox?sources=all")["items"]}
        self.assertTrue(EXAMPLE_ITEMS | {"otherchat:release-1"} <= set(listed))

        def channel(iid):
            return listed[iid]["connector"].get("channel")

        self.assertEqual(channel("examplechat:release-1"), {"id": "oc_release", "kind": "group", "name": "Release room"})
        # another connector reuses the id and the name: a channel is its source and its id together
        self.assertEqual(channel("otherchat:release-1"), channel("examplechat:release-1"))
        self.assertEqual(channel("examplechat:ci-1"), {"id": "hook_ci", "kind": "webhook"})
        self.assertIsNone(channel("examplechat:digest-1"))
        # only for the apps that draw connectors
        self.assertFalse(EXAMPLE_ITEMS & {x["id"] for x in self.get("/api/v1/inbox")["items"]})

    def test_the_scopes_list_by_provider(self):
        scopes = self.get("/api/v1/inbox/scopes")["scopes"]
        self.assertEqual([(s["id"], s["name"], s["provider"], s["provider_id"]) for s in scopes], [
            (REVIEWER, "Reviewer", "Agents", "example-agents/agents"),
            (RELEASE, "Release bot", "Agents", "example-agents/agents"),
            (EXAMPLE, "Example chat", "Projects", "example-projects/projects"),
        ])
        self.assertEqual(scopes[0]["session"], {"machine_id": "macbook", "session_id": "example-reviewer"})
        self.assertNotIn("session", scopes[1])

    def test_a_scope_narrows_the_list(self):
        body = self.scoped(REVIEWER)
        self.assertEqual({x["id"] for x in body["items"]}, {"examplechat:release-1", "examplechat:lucy-1"})
        self.assertEqual((body["scope"]["id"], body["scope"]["name"]), (REVIEWER, "Reviewer"))
        self.assertNotIn("cursor", body)
        # otherchat's oc_release is not examplechat's
        self.assertEqual({x["id"] for x in self.scoped(RELEASE)["items"]}, {"examplechat:ci-1", "otherchat:release-1"})
        # a whole source: its items with or without a channel
        self.assertEqual({x["id"] for x in self.scoped(EXAMPLE)["items"]} & (EXAMPLE_ITEMS | {"otherchat:release-1"}), EXAMPLE_ITEMS)
        # since is not read with a scope
        self.assertEqual({x["id"] for x in self.get("/api/v1/inbox?sources=all&since=0&scope=" + quote(REVIEWER, safe=""))["items"]},
                         {"examplechat:release-1", "examplechat:lucy-1"})

    def test_an_unknown_scope_is_not_found(self):
        status, body = self.refused("/api/v1/inbox?sources=all&scope=" + quote("example-agents/agents/agent:nobody", safe=""))
        self.assertEqual((status, body["code"]), (404, "not_found"))

    def test_a_scope_down_or_gone_then_back(self):
        self.assertNotIn("unavailable", self.get("/api/v1/inbox/scopes"))
        self.assertEqual(self.get("/mock/inbox_scopes?state=down&scope=" + quote(REVIEWER, safe=""))["states"], {REVIEWER: "down"})
        status, body = self.refused("/api/v1/inbox?sources=all&scope=" + quote(REVIEWER, safe=""))
        self.assertEqual((status, body["code"]), (503, "scope_unavailable"))
        # its provider is down: its other scope too, and the scopes' list names it instead of its scopes
        self.assertEqual(self.refused("/api/v1/inbox?sources=all&scope=" + quote(RELEASE, safe=""))[0], 503)
        self.assertIn("scope", self.scoped(EXAMPLE))  # another provider's still answer
        listed = self.get("/api/v1/inbox/scopes")
        self.assertEqual([s["id"] for s in listed["scopes"]], [EXAMPLE])
        self.assertEqual(listed["unavailable"], [{"provider_id": "example-agents/agents", "provider": "Agents"}])
        self.get("/mock/inbox_scopes?state=ok")
        self.get("/mock/inbox_scopes?state=gone&scope=" + quote(REVIEWER, safe=""))
        status, body = self.refused("/api/v1/inbox?sources=all&scope=" + quote(REVIEWER, safe=""))
        self.assertEqual((status, body["code"]), (404, "not_found"))
        self.assertNotIn(REVIEWER, [s["id"] for s in self.get("/api/v1/inbox/scopes")["scopes"]])
        self.get("/mock/inbox_scopes?state=ok")
        self.assertIn(REVIEWER, [s["id"] for s in self.get("/api/v1/inbox/scopes")["scopes"]])
        self.assertIn("scope", self.scoped(REVIEWER))
        # every provider at once
        self.get("/mock/inbox_scopes?state=down")
        self.assertEqual(self.refused("/api/v1/inbox?sources=all&scope=" + quote(EXAMPLE, safe=""))[0], 503)
        self.assertEqual(self.get("/api/v1/inbox/scopes"), {"scopes": [], "unavailable": [
            {"provider_id": "example-agents/agents", "provider": "Agents"},
            {"provider_id": "example-projects/projects", "provider": "Projects"},
        ]})


class WithOneProvider(InboxScopesMockTests):
    mode = "one"

    def test_only_the_agents_scopes(self):
        self.assertEqual({s["provider"] for s in self.get("/api/v1/inbox/scopes")["scopes"]}, {"Agents"})
        self.assertEqual(self.refused("/api/v1/inbox?sources=all&scope=" + quote(EXAMPLE, safe=""))[0], 404)


class WithChannelsOnly(InboxScopesMockTests):
    mode = "channels"

    def test_channels_without_scopes(self):
        self.assertEqual(self.get("/api/v1/inbox/scopes"), {"scopes": []})
        self.assertTrue(EXAMPLE_ITEMS <= {x["id"] for x in self.get("/api/v1/inbox?sources=all")["items"]})


class AnOlderHub(InboxScopesMockTests):
    mode = "old"

    def test_no_scopes_and_scope_ignored(self):
        self.assertEqual(self.refused("/api/v1/inbox/scopes")[0], 404)
        body = self.scoped(REVIEWER)
        self.assertNotIn("scope", body)
        self.assertTrue(EXAMPLE_ITEMS | {"otherchat:release-1"} <= {x["id"] for x in body["items"]})


class WithoutTheSwitch(InboxScopesMockTests):
    mode = ""

    def test_the_hub_answers_as_before(self):
        body = self.scoped(REVIEWER)
        self.assertNotIn("scope", body)
        self.assertFalse(EXAMPLE_ITEMS & {x["id"] for x in body["items"]})


del InboxScopesMockTests

if __name__ == "__main__":
    unittest.main()
