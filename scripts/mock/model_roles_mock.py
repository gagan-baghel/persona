"""The live collaboration-role catalog in Settings › Models › By purpose (#30373, #30464; MOCK_MODEL_ROLES).

The roles show the contract this mock is here for: a read-only role that always delegates, an ordered fallback chain,
and a simple writing role, alongside the built-in supervisor. With MOCK_TASKS=1 the same switch also records the ordered
review role on the two-task plan's first hand-off and appends a successful task_spawn plus a failed agent_start to the
main chat, so the role card and work-fold screenshots have their material (#30331).

The switch used to be read by mock_hub.py directly; the mock switch freeze (#12737) keeps new switches out of it, so
the switch and everything it serves live here and register(d) it into the domain registry.
"""
import copy
import json
import os

HELP = ("MOCK_MODEL_ROLES=1  Settings › Models › By purpose shows collaboration roles: a read-only, always-delegating "
        "Development role; an ordered Deep review role; a Writing role; and the built-in supervisor; the assistant chat "
        "adds a successful review spawn and a failed attempt, for the role card and work-fold screenshots (#30331)")

# bool(), as mock_hub.py read it: any non-empty value turns the fixture on.
ENABLED = bool(os.environ.get("MOCK_MODEL_ROLES"))


def model_roles_catalog():
    roles = {
        "dev": {
            "launcher": "claude", "model": "claude-sonnet-5-5", "effort": "high",
            "display_name": "Development", "description": "Implements, debugs and verifies code changes.",
            "prompt": "Work in the requested repository and return the tests you ran.",
            "delegation_mode": "always", "readonly": True, "permission_mode": "plan",
            "candidates": [
                {"launcher": "claude", "model": "claude-sonnet-5-5", "effort": "high"},
                {"launcher": "claude", "model": "claude-haiku-5-5", "effort": "medium"},
            ],
            "effective_resolved": {"provider": "launcher.claude", "model": "claude-sonnet-5-5", "model_name": "Claude Sonnet 5.5", "effort": "high"},
        },
        "review": {
            "launcher": "codex", "model": "gpt-5.5", "candidate_policy": "ordered",
            "display_name": "Deep review", "description": "Checks evidence and trade-offs in a change.",
            "candidates": [
                {"launcher": "codex", "model": "gpt-5.5"},
                {"launcher": "claude", "model": "claude-sonnet-5-5"},
            ],
            "effective_resolved": {"provider": "launcher.codex", "model": "gpt-5.5", "model_name": "GPT-5.5"},
        },
        "writing": {
            "launcher": "claude", "model": "claude-haiku-5-5", "effort": "medium",
            "display_name": "Writing", "description": "Drafts and edits prose without changing code.",
            "effective_resolved": {"provider": "launcher.claude", "model": "claude-haiku-5-5", "model_name": "Claude Haiku 5.5", "effort": "medium"},
        },
        "supervise": {
            "launcher": "claude", "model": "claude-sonnet-5-5", "role_kind": "system", "built_in": True,
            "display_name": "Supervise", "description": "Reviews work in the conversation; Persona starts it.",
            "effective_resolved": {"provider": "launcher.claude", "model": "claude-sonnet-5-5", "model_name": "Claude Sonnet 5.5"},
        },
    }
    return {"revision": 7, "default_role": "dev", "effective_default_role": "dev",
            "roles": copy.deepcopy(roles)}


def model_roles_route(h, req):
    # Without the switch the built-in route answered the same JSON 404; the domain route is first, so keep that.
    if not ENABLED:
        return h.send_json({"error": "not found"}, 404)
    return h.send_json(model_roles_catalog())


def enable_assistant_state(hub):
    """GET /api/v1/assistant says collaboration roles are on for the main (unscoped) state, as assistant_state did."""
    state = hub.assistant_state

    def assistant_state(space="", archived=False):
        out = state(space, archived)
        if not space:
            out["collaboration_roles"] = True
        return out

    hub.assistant_state = assistant_state


def seed_task_fixtures(hub):
    """The two blocks mock_hub.py built inside its MOCK_TASKS fixture block."""
    if not hub.MOCK_TASKS:
        return
    # The first task of the two-task plan came from the ordered review role, so its hand-off card shows the recorded
    # role name and the resolved Agent beside the reply.
    hub.TASK_PLANS["plan_mock_1"]["tasks"][0]["resolved"] = {
        "preset": "review", "preset_display_name": "Deep review", "agent": "codex",
        "launcher": "codex", "model": "gpt-5.5",
    }
    # A successful task_spawn on the review role, so the chat draws the unified role card with its recorded display
    # name; the failed agent_start stays in the work fold as a quiet attempt.
    hub.ITEMS[hub.ASK1] += (
        [hub.it("user", "text", 1.7, text="让 Deep review 看一下迁移的改动")]
        + hub.tool("mcp__persona__task_spawn", {"tier": "review", "title": "检查迁移改动"},
                   json.dumps({"session_id": hub.REVIEW, "machine_id": "macbook",
                               "launch": {"preset": "review", "preset_display_name": "Deep review",
                                          "agent": "codex", "launcher": "codex", "actual_model": "gpt-5.5"}},
                              ensure_ascii=False), 1.6)
        + hub.tool("mcp__persona__agent_start", {"tier": "review"},
                   "launcher unavailable", 1.5, err=True)
        + [hub.it("assistant", "text", 1.4, text="已经交给 Deep review，结果在下面。")]
    )
    # The session list names its newest line, as the hub does when a turn ends: the chat opens on these items.
    for session in hub.SESSIONS:
        if session.get("session_id") == hub.ASK1:
            session["last_text"] = "已经交给 Deep review，结果在下面。"
            session["updated_at"] = hub.ago(minutes=1)
            session["rev"] = session.get("rev", 0) + 1


def register(d):
    d.help(HELP)
    # The route is always registered: off it reproduces the built-in 404, on it serves the catalog.
    d.route("GET", r"/api/v1/model-roles", model_roles_route)
    if not ENABLED:
        return
    d.feature("model_roles")
    enable_assistant_state(d.hub)
    seed_task_fixtures(d.hub)
