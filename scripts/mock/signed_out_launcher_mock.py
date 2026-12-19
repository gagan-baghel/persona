"""A computer whose default launcher is signed out, in New Agent (#24277, docs/server/launcher-health.md "Signed out").

MOCK_SIGNED_OUT_LAUNCHER=after: the Mac Studio's plain claude, New Agent's default, was found signed out by a sign-in
check. As the hub answers GET /api/v1/machines/studio/launchers now, it is left out of `launchers` and listed in
`unavailable` ("Not signed in on Mac Studio", code launcher_unhealthy), and `default` is claude-work, a signed-in Claude
Code launcher on that computer.
MOCK_SIGNED_OUT_LAUNCHER=before: the same computer as a hub from before #24277 answers: claude stays listed, the
default, with its not_logged_in record and nothing in `unavailable`.
Unset: nothing changes.
"""
import os
import sys

MODE = os.environ.get("MOCK_SIGNED_OUT_LAUNCHER", "")

MACHINE = "studio"
STAND_IN = {"name": "claude-work", "model": "opus", "source": "path"}


def register(d):
    d.help("MOCK_SIGNED_OUT_LAUNCHER=before|after  the Mac Studio's default claude signed out, in New Agent (#24277)")
    if MODE not in ("before", "after"):
        return
    hub = d.hub
    hub.LAUNCHER_MODELS["claude-work"] = dict(hub.LAUNCHER_MODELS["claude"])
    hub.MODEL_BINDINGS["agent.new"] = {"revision": 1, "override": {"provider": "launcher.claude"}}
    listed = hub.machine_launchers

    def machine_launchers(mid=""):
        out = listed(mid)
        return out + [dict(STAND_IN)] if mid == MACHINE else out

    hub.machine_launchers = machine_launchers

    def launchers(h, req):
        if req.query.get("purpose", [""])[0] not in ("", "agent.new"):
            return False
        out = machine_launchers(MACHINE)
        if MODE == "before":
            out = [dict(l, health={"state": "not_logged_in", "kind": "not_logged_in", "checked_at": hub.ago(minutes=3),
                                   "error": "Not logged in · Please run /login"}) if l["name"] == "claude" else l for l in out]
            return h.send_json({"launchers": out, "default": {"provider": "claude", "model": "", "effort": ""}})
        sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
        import readiness_mock  # the hub's own catalogs (server/internal/i18n)
        name = next((m["name"] for m in hub.MACHINES if m["id"] == MACHINE), MACHINE)
        reason = readiness_mock.t(readiness_mock.lang_of(h.headers.get("Accept-Language", "")),
                                  "assistant-model_pick.unhealthy_not_logged_in", machine=name)
        return h.send_json({
            "launchers": [l for l in out if l["name"] != "claude"],
            "default": {"provider": STAND_IN["name"], "model": "", "effort": ""},
            "unavailable": [{"name": "claude", "kind": "launcher", "agent": "claude", "code": "launcher_unhealthy", "reason": reason}],
        })

    d.route("GET", r"/api/v1/machines/%s/launchers" % MACHINE, launchers)
