"""MOCK_EXTENSION_MODEL_FIELDS=1 (with MOCK_EXTENSIONS=1, #27904): an extension whose form links model and effort pickers.

`example-model-routing` declares the formats #26266 added (docs/extensions/extensions.md "Models", "Reasoning effort",
"Plain object lists"): a launcher, a computer, a model (`format: model` with `launcher_field` and `machine_field`) and a
thinking effort (`format: effort` with `model_field`), and a plain object list of per-chat routes whose rows pick the
same three. Its saved settings keep an effort the saved model does not take and a route whose model the fixed codex
channel does not list, so the clients' warnings show.

Like the hub, the detail answers carry the object list only to a client that sends `object_lists=1`, and a write
without it keeps the saved rows. The launchers' model lists say their `model_policy`: claude's channel takes any ID
(`passthrough`), codex's only its own (`fixed`).
"""
import copy
import os
import time

MODE = os.environ.get("MOCK_EXTENSION_MODEL_FIELDS", "")
EXT = "example-model-routing"
POLICY = {"claude": "passthrough", "codex": "fixed"}
LIST_FIELD = "routes"

FIELDS = [
    {"name": "agent_launcher", "type": "string", "format": "launcher", "title": "Launcher",
     "description": "Empty uses the assistant's launcher."},
    {"name": "agent_machine", "type": "string", "format": "machine", "os": ["darwin", "linux"], "title": "Computer",
     "description": "Empty uses the assistant's computer."},
    {"name": "agent_model", "type": "string", "format": "model", "launcher_field": "agent_launcher",
     "machine_field": "agent_machine", "title": "Model"},
    {"name": "agent_effort", "type": "string", "format": "effort", "model_field": "agent_model", "title": "Thinking effort"},
    {"name": LIST_FIELD, "type": "array", "title": "Per-chat routing", "max_items": 8,
     "description": "Chats listed here use their own launcher, model and effort.",
     "default": [{"target": "team-room", "launcher": "claude", "model": "sonnet"}],
     "items": {"type": "object", "fields": [
         {"name": "target", "type": "string", "title": "Chat"},
         {"name": "launcher", "type": "string", "format": "launcher", "title": "Launcher"},
         {"name": "model", "type": "string", "format": "model", "launcher_field": "launcher", "title": "Model"},
         {"name": "effort", "type": "string", "format": "effort", "model_field": "model", "title": "Thinking effort"},
     ]}},
]

CONFIG = {
    "agent_launcher": "claude", "agent_machine": "server", "agent_model": "sonnet", "agent_effort": "xhigh",
    LIST_FIELD: [
        {"target": "team-room", "launcher": "claude", "model": "opus", "effort": "high"},
        {"target": "release-desk", "launcher": "codex", "model": "gpt-4.1-legacy"},
    ],
}

PLUGIN = {
    "id": EXT, "name": "Example Routing", "kind": "connectors", "status": "running", "version": "0.2.0", "source": "installed",
    "enabled": True, "description": "Answers chats with the launcher, model and thinking effort you choose.",
    "publisher": "example", "origin": "market:3f2a9c1d0b/" + EXT,
    "form": {"fields": FIELDS}, "config": {}, "secrets": [],
    "permissions": [{"key": "network", "title": "Access the network", "detail": "chat.example.com"}],
}


def _opted_in(req):
    return "1" in (req.query.get("object_lists") or [])


def _plain_object_list(field):
    items = field.get("items") or {}
    return field.get("type") == "array" and items.get("type") == "object" and not field.get("secret") and items.get("fields")


def _detail(d, pl, req):
    out = {k: v for k, v in d.hub._plugin_needs(pl).items() if v is not None}
    if not _opted_in(req):
        out = dict(out, form={"fields": [f for f in out["form"]["fields"] if not _plain_object_list(f)]})
    return d.hub._new_keys(out) if req.path.startswith("/api/v1/extensions/") else out


def _catalog(hub, name, machine):
    listing = copy.deepcopy(hub.LAUNCHER_MODELS.get(name) or {"agent": "traex", "models": []})
    if name in POLICY:
        listing["model_policy"] = POLICY[name]
    listing["machine"] = machine
    return listing


def register(d):
    d.help("MOCK_EXTENSION_MODEL_FIELDS=1  (with MOCK_EXTENSIONS=1) Example Routing: linked launcher, computer, model and "
           "thinking-effort fields and a per-chat object list of them (#27904); object lists only with object_lists=1")
    if not MODE or not d.hub.PLUGINS_MODE:
        return

    def reset():
        d.hub.PLUGINS[EXT] = dict(copy.deepcopy(PLUGIN), config=copy.deepcopy(CONFIG))

    reset()
    d.on_reset(reset)

    def detail(h, req):
        h.send_json(_detail(d, d.hub.PLUGINS[EXT], req))

    def save(h, req):
        pl = d.hub.PLUGINS[EXT]
        cfg = dict((req.json() or {}).get("config") or {})
        if not _opted_in(req) or "1" in (req.query.get("preserve_entries") or []):
            # A client that cannot edit the list never drops or rewrites it (docs/extensions/extension-settings.md).
            cfg.pop(LIST_FIELD, None)
            if LIST_FIELD in pl["config"]:
                cfg[LIST_FIELD] = pl["config"][LIST_FIELD]
        pl["config"] = cfg
        h.send_json(_detail(d, pl, req))

    def models(h, req):
        time.sleep(float(os.environ.get("MOCK_MODELS_SECONDS", "0.4")))
        machine = req.match.groupdict().get("machine") or ""
        name = req.match.group("launcher")
        known = {l["name"] for l in d.hub.LAUNCHERS}
        if not machine and name not in known:
            return h.send_json({"error": "This provider has no model list"}, 404)
        h.send_json(_catalog(d.hub, name, machine or "macbook"))

    base = r"/api/v1/(?:extensions|plugins)/" + EXT + r"/-/"
    d.route("GET", base, detail)
    d.route("PUT", base + "config", save)
    d.route("GET", r"/api/v1/machines/(?P<machine>[^/]+)/launchers/(?P<launcher>[^/]+)/models", models)
    d.route("GET", r"/api/v1/model-config/providers/launcher\.(?P<launcher>[^/]+)/models", models)
