"""Model names in a Persona chat (#26534, docs/web/web.md "Model names"), for the web's before / after screenshots.

MOCK_MODEL_NAMES=1 (with MOCK_MODEL_PICK=1): the main chat runs on a gateway provider whose /model list names its models
by id ("seed-ultrafast[1m]", "passthrough/<route>/<model>"), and whose replies come back under upstream deployment names.
The second chat picked seed-ultrafast[1m] and was answered by another deployment (a re-route); the third switched to
seed-lite while it ran, so its transcript holds the switch as the hub reports it: one notice carrying `model_switch`.
=old: the switch as an older hub reported it, a user message "/model seed-lite" and a "Set model to" notice.
=stored: the switch as an older conversation keeps it, by the name Claude Code confirmed ("Set model to `seed Lite`",
`model_switch` "`seed Lite`"): the same model as the reply's seed-lite, never a mismatch.
Every mode also lists an Agent on doubao-api started on seed-ultrafast[1m] whose replies come back under a deployment
name, for its composer's pill, and describes seed-ultrafast[1m] in the picker as the hub does a tier alias set to it.
Synthetic names only.
"""
import os

MODE = os.environ.get("MOCK_MODEL_NAMES", "")
ROUTED = "model_api/seed-serving-dev-test-20261128"
GATEWAY = "From gateway"


def register(d):
    d.help("MOCK_MODEL_NAMES=1|old  With MOCK_MODEL_PICK: a gateway provider that names its models by id and answers under "
           "upstream deployment names; the second chat was re-routed, the third switched to seed-lite while it ran "
           "(old: the switch as a user message /model seed-lite, as an older hub reported it; stored: as Claude Code confirmed it, "
           "`seed Lite`), and an Agent on doubao-api started on seed-ultrafast[1m] (#26534)")
    hub = d.hub
    if not MODE or not hub.MODEL_PICK_MODE:
        return
    hub.MODEL_PICK_LAUNCHERS[:] = [
        {"name": "claude", "model": "opus", "source": "builtin"},
        {"name": "doubao-api", "model": "", "agent": "claude", "source": "persona"},
    ]
    hub.MODEL_PICK_HOME = hub.MODEL_PICK_DEFAULT = "doubao-api"
    hub.MODEL_PICK_DEFAULT_MODELS["doubao-api"] = ""  # Main chat names no model: the provider's own default runs
    efforts = hub._CLAUDE_EFFORTS
    hub.LAUNCHER_MODELS["doubao-api"] = {"agent": "claude", "models": [
        {"id": "default", "name": "Default (recommended)", "description": "Use the default model (currently seed-ultrafast[1m])",
         "resolved": "seed-ultrafast[1m]", "default": True, "efforts": efforts},
        # Claude Code's Opus tier set to it, folded into its row: the hub says no family of it (tierDescriptions)
        {"id": "seed-ultrafast[1m]", "name": "seed-ultrafast[1m]", "description": "Custom model (1M context)", "efforts": efforts},
        {"id": "passthrough/model_api/seed-code-dogfooding", "name": "passthrough/model_api/seed-code-dogfooding",
         "description": GATEWAY, "efforts": efforts},
        {"id": "passthrough/model_api/seed-flash", "name": "passthrough/model_api/seed-flash", "description": GATEWAY},
        {"id": "seed-evolving", "name": "seed-evolving", "description": GATEWAY, "efforts": efforts},
        {"id": "seed-lite", "name": "seed-lite", "description": GATEWAY},
        {"id": "kiro/deepseek-3.2", "name": "kiro/deepseek-3.2", "description": GATEWAY},
        {"id": "claude-fable-5-2", "name": "claude-fable-5-2", "description": GATEWAY, "efforts": efforts},
    ]}
    def main_default(h, req):
        # Model configuration › Main chat follows the provider's own default, as the launcher list says
        if req.query.get("purpose") != ["assistant.main"]:
            return False
        return h.send_json({"launchers": [dict(l) for l in hub.MODEL_PICK_LAUNCHERS],
                            "default": {"provider": "doubao-api", "model": "", "model_source": "launcher"}})

    d.route("GET", r"/api/v1/machines/[^/]+/launchers", main_default)

    def info(h, req):
        # Session info: the model the transcript reported, exactly, for the chain (picked → launcher → answered)
        s = next((x for x in hub.ASSISTANT if x["session_id"] == req.match["sid"]), None)
        if not s:
            return False
        return h.send_json({"session_id": s["session_id"], "cwd": s.get("cwd"), "model": s.get("model"), "launcher": s.get("launcher"),
                            "version": "2.1.320", "permission_mode": s.get("permission_mode"), "effort": s.get("effort"),
                            "context_tokens": s.get("context_tokens", 0), "output_tokens": 1800, "compactions": 0, "turns": 2,
                            "started_at": hub.ago(minutes=12), "last_activity": hub.ago(minutes=5)})

    d.route("GET", r"/api/v1/sessions/[^/]+/(?P<sid>[^/]+)/info", info)
    d.route("GET", r"/api/v1/assistant/conversations/[^/]+/always", lambda h, req: h.send_json({"grants": []}))
    main, picked, switched = hub.ASK1, hub.ASK2, hub.ASK3
    for s in hub.ASSISTANT:
        sid = s["session_id"]
        if sid not in (main, picked, switched):
            continue
        s.update(launcher="doubao-api", model=ROUTED, requested_model="", effort="high", context_tokens=20_000)
        s.pop("context_window", None)
        if sid == picked:
            s.update(title="Markdown rendering check", requested_model="seed-ultrafast[1m]",
                     model_pick={"launcher": "doubao-api", "model": "seed-ultrafast[1m]"})
        if sid == switched:
            s.update(title="Plan the team offsite", requested_model="seed-lite", model="seed-lite-20261124-1", effort="auto",
                     model_pick={"launcher": "doubao-api", "model": "seed-lite"}, context_tokens=58_800, context_window=1_000_000)
    it = hub.it
    hub.ITEMS[picked] = [
        it("user", "text", 12, text="Render a short table of three cities with their population."),
        it("assistant", "text", 11, model=ROUTED,
           text="| City | Population |\n| --- | --- |\n| Lisbon | 0.55 M |\n| Porto | 0.23 M |\n| Braga | 0.19 M |"),
    ]
    first = [it("user", "text", 9, text="Suggest three places for a two-day team offsite near the coast."),
             it("assistant", "text", 8, model=ROUTED, text="Three options: Cascais, Ericeira and Comporta. Each is under an hour away.")]
    if MODE == "old":
        switch = [it("user", "text", 7, text="/model seed-lite"), it("system", "notice", 7, text="Set model to seed-lite")]
    elif MODE == "stored":
        switch = [it("system", "notice", 7, text="Set model to `seed Lite`", model_switch="`seed Lite`")]
    else:
        switch = [it("system", "notice", 7, text="Set model to seed-lite", model_switch="seed-lite")]
    hub.ITEMS[switched] = first + switch + [
        it("user", "text", 6, text="Which one is best for a group of twelve?"),
        it("assistant", "text", 5, model="seed-lite-20261124-1",
           text="Ericeira: the guesthouses there take groups of twelve, and the surf school runs team sessions."),
    ]

    # An Agent started on seed-ultrafast[1m] through doubao-api, answered under a deployment's name: its pill names the
    # model picked, its reply the model that answered
    agent = "c7d1e2f3-0000-4000-8000-00000000a26b"
    hub.SESSIONS.append(hub.sess("macbook", agent, "Release checklist", "/Users/me/code/weather", "idle", "idle", "weather", 1,
                                 "release-checklist", 9, 4, "The checklist is in RELEASE.md, grouped by platform.",
                                 launcher="doubao-api", model=ROUTED, requested_model="seed-ultrafast[1m]"))
    hub.ITEMS[agent] = [
        it("user", "text", 6, text="Write a release checklist for the weather app."),
        it("assistant", "text", 4, model=ROUTED, text="The checklist is in RELEASE.md, grouped by platform."),
    ]
    listed = hub.machine_launchers

    def with_gateway(mid=""):
        out = listed(mid)
        if mid == "macbook" and not any(l["name"] == "doubao-api" for l in out):
            out = out + [{"name": "doubao-api", "model": "", "agent": "claude", "source": "persona"}]
        return out

    hub.machine_launchers = with_gateway
