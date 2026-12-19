"""Default-off outbound Agent communication switch and scoped communication grant (#31885): MOCK_AGENT_COMMUNICATION=1.

Serves GET / POST /api/v1/assistant/outbound-messages (with owner-approval polling), GET /mock/outbound-approval?status=
to settle the pending approval in UI tests, and seeds a scoped messages.delegation grant (`sa_mock_agent_comm`) in
standing authorizations (with GET / DELETE /api/v1/assistant/standing-authorizations active even without
MOCK_STANDING_AUTHORIZATIONS=1).
"""
import os
from urllib.parse import unquote

HUB = None
MODE = os.environ.get("MOCK_AGENT_COMMUNICATION", "")
STATE = {}


def seed_grant():
    return {
        "id": "sa_mock_agent_comm",
        "machine_id": "",
        "directory": "",
        "actions": ["send"],
        "conditions": [],
        "quote": "Allow this Agent to coordinate release verification updates with the release group for six hours.",
        "source": "Main conversation",
        "granted_at": HUB.ago(minutes=15),
        "reversible": True,
        "messages": {
            "channel": "larkcli",
            "target": "agent_communication",
            "scenario": "assistant_message",
            "identity": "user",
            "delegation": {
                "machine_id": "macbook",
                "session_id": "s1",
                "todo_id": "todo_review",
                "recipients": ["oc_example_dm", "oc_release_team"],
                "topic": "Coordinate release verification updates",
                "expires_at": HUB.ago(hours=-6),
                "allow_groups": True,
                "allow_everyone": False,
            },
        },
    }


def reset():
    STATE.clear()
    STATE.update(
        identity="bot",
        agent_communication=False,
        approval_id="",
        pending_target=None,
        approvals={},
        seq=0,
    )
    HUB.RULE_GRANTS[:] = [g for g in HUB.RULE_GRANTS if g.get("id") != "sa_mock_agent_comm"] + [seed_grant()]


def get_outbound(h, req):
    if HUB.STANDING_MODE == "forbidden":
        return h.send_json({"error": "Full access is required.", "code": "forbidden"}, 403)
    approval = req.query.get("approval", [""])[0]
    if approval:
        status = STATE["approvals"].get(approval)
        if not status:
            return h.send_json({"error": "Approval not pending."}, 404)
        return h.send_json({"status": status})
    payload = {
        "identity": STATE["identity"],
        "agent_communication": STATE["agent_communication"],
    }
    if STATE["approval_id"]:
        payload["approval_id"] = STATE["approval_id"]
    return h.send_json(payload)


def post_outbound(h, req):
    if HUB.STANDING_MODE == "forbidden":
        return h.send_json({"error": "Full access is required.", "code": "forbidden"}, 403)
    try:
        body = req.json()
    except ValueError:
        body = {}
    if not isinstance(body, dict) or "agent_communication" not in body or not isinstance(body["agent_communication"], bool):
        return h.send_json({"error": "agent_communication must be true or false"}, 400)
    wanted = body["agent_communication"]
    if wanted == STATE["agent_communication"]:
        return h.send_json({"status": "unchanged"})
    STATE["seq"] += 1
    aid = "ix_outbound_settings_mock_%d" % STATE["seq"]
    STATE["approval_id"] = aid
    STATE["pending_target"] = wanted
    STATE["approvals"][aid] = "pending"
    return h.send_json({"approval_id": aid, "status": "pending"}, 202)


def resolve_outbound_approval(h, req):
    status = req.query.get("status", ["approved"])[0]
    aid = STATE["approval_id"]
    if aid:
        STATE["approvals"][aid] = status
        if status == "approved" and STATE["pending_target"] is not None:
            STATE["agent_communication"] = STATE["pending_target"]
        STATE["approval_id"] = ""
        STATE["pending_target"] = None
    return h.send_json({"ok": True, "agent_communication": STATE["agent_communication"]})


def get_standing(h, req):
    if HUB.STANDING_MODE == "forbidden":
        return h.send_json({"error": "Full access is required.", "code": "forbidden"}, 403)
    return h.send_json({"revision": HUB.RULE_GRANTS_REVISION[0], "authorizations": HUB.RULE_GRANTS})


def delete_standing(h, req):
    if HUB.STANDING_MODE == "forbidden":
        return h.send_json({"error": "Full access is required.", "code": "forbidden"}, 403)
    if HUB.STANDING_MODE == "fail":
        return h.send_json({"error": "Synthetic storage failure"}, 503)
    target = unquote(req.match["id"])
    kept = [g for g in HUB.RULE_GRANTS if g["id"] != target]
    if len(kept) != len(HUB.RULE_GRANTS):
        HUB.RULE_GRANTS[:] = kept
        HUB.RULE_GRANTS_REVISION[0] += 1
    return h.send_json({"ok": True, "revision": HUB.RULE_GRANTS_REVISION[0]})


def register(d):
    global HUB
    HUB = d.hub
    d.help("MOCK_AGENT_COMMUNICATION=1  default-off outbound communication switch + scoped Agent communication grant (#31885)")
    if MODE != "1":
        return
    reset()
    d.on_reset(reset)
    d.route("GET", r"/api/v1/assistant/outbound-messages", get_outbound)
    d.route("POST", r"/api/v1/assistant/outbound-messages", post_outbound)
    d.route("GET", r"/mock/outbound-approval", resolve_outbound_approval)
    d.route("GET", r"/api/v1/assistant/standing-authorizations", get_standing)
    d.route("DELETE", r"/api/v1/assistant/standing-authorizations/(?P<id>[^/]+)", delete_standing)
