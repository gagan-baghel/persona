"""The mixed-manager Integrations & Capabilities rollout, with wire examples shared with server and Web tests."""
from collections import Counter
import json
import os
from pathlib import Path
from urllib.parse import unquote

BASE = "/api/v1/assistant/integrations"
CAPABILITIES_BASE = "/api/v1/assistant/capabilities"
FIXTURES = Path(__file__).resolve().parents[2] / "spec/fixtures/integrations-projection"
CAPABILITIES_FIXTURES = Path(__file__).resolve().parents[2] / "spec/fixtures/capabilities-catalog"
# Manager id: display name, projection v1 support, capabilities catalog v1 support, effective Labs setting
MATRIX = {
    "assistant": ("Graduated", True, True, True),
    "m-3fa21c": ("Projection, Labs off", True, False, False),
    "m-9b1001": ("Legacy, Labs on", False, False, True),
    "m-9b1002": ("Legacy, Labs off", False, False, False),
}

STANDARD_CATEGORIES = (
    ("channels", "channels", {"en": "Channels & Messaging", "zh-Hans": "渠道与消息", "ja": "チャンネルとメッセージ"}),
    ("data", "archive", {"en": "Services & Data", "zh-Hans": "外部服务与数据", "ja": "外部サービスとデータ"}),
    ("apps", "byApp", {"en": "Apps & Workspaces", "zh-Hans": "应用与工作区", "ja": "アプリとワークスペース"}),
    ("skills_tools", "skills", {"en": "Skills & Tools", "zh-Hans": "技能与工具", "ja": "スキルとツール"}),
    ("voice_media", "recording", {"en": "Voice & Media", "zh-Hans": "语音与多媒体", "ja": "音声とメディア"}),
    ("models_engines", "model", {"en": "Models & Engines", "zh-Hans": "模型与引擎", "ja": "モデルとエンジン"}),
    ("appearance", "lightMode", {"en": "Themes & Appearance", "zh-Hans": "主题与外观", "ja": "テーマと外観"}),
    ("devices_infra", "machine", {"en": "Devices & Infrastructure", "zh-Hans": "设备与基础设施", "ja": "デバイスとインフラ"}),
    ("governance_ops", "diagnostics", {"en": "Governance & Ops", "zh-Hans": "权限与系统诊断", "ja": "ガバナンスと運用"}),
)

CUSTOM_CATEGORY_LABELS = {
    "study-notes": {"en": "Study notes", "zh-Hans": "学习笔记", "ja": "学習ノート"},
}


def resolve_lang(raw):
    tag = (raw or "").strip().lower().replace("_", "-")
    if tag.startswith("zh"):
        return "zh-Hans"
    if tag.startswith("ja"):
        return "ja"
    return "en"


def with_owner(value, manager):
    if isinstance(value, list):
        return [with_owner(item, manager) for item in value]
    if isinstance(value, dict):
        return {key: dict(item, manager=manager) if key == "ref" else with_owner(item, manager)
                for key, item in value.items()}
    return value


def build_capability_items():
    """Combines shared capability fixtures with rich built-in & extension catalog samples for visual verification."""
    views = json.loads((CAPABILITIES_FIXTURES / "views.json").read_text(encoding="utf-8"))["cases"]
    fixture_items = views[0]["expected"]["catalog"]["items"]
    samples = [
        # Featured channels & services
        {
            "ref": {"manager": "assistant", "kind": "service", "id": "feishu-bot"},
            "name": "Feishu / Lark",
            "origin": "builtin_service",
            "categories": ["channels"],
            "tier": "featured",
            "availability": {"state": "available"},
            "module_lifecycle": {
                "module_id": "lark", "enabled": True, "loaded": True, "compiled": True,
                "restart_required": False, "hot_reload": False,
            },
            "contributions": [
                {"point": "channel_kinds", "count": 1, "names": ["feishu"]},
                {"point": "connectors", "count": 1, "names": ["larkcli"]},
                {"point": "hub_routes", "count": 4, "names": [
                    "GET /api/v1/bots/feishu", "PUT /api/v1/bots/feishu",
                    "POST /api/v1/bots/feishu/pair", "POST /api/v1/bots/feishu/test",
                ]},
            ],
        },
        {
            "ref": {"manager": "assistant", "kind": "extension", "id": "imessage"},
            "name": "Messages (iMessage)",
            "origin": "builtin_extension",
            "categories": ["channels"],
            "tier": "featured",
            "availability": {"state": "available"},
            "module_lifecycle": {
                "module_id": "imessage", "enabled": True, "loaded": True, "compiled": True,
                "restart_required": False, "hot_reload": False,
            },
            "contributions": [
                {"point": "connectors", "count": 1, "names": ["imessage"]},
            ],
        },
        {
            "ref": {"manager": "assistant", "kind": "service", "id": "mail"},
            "name": "Mail",
            "origin": "builtin_service",
            "categories": ["data"],
            "tier": "featured",
            "availability": {"state": "module_off"},
            "module_lifecycle": {
                "module_id": "mail", "enabled": False, "loaded": False, "compiled": True,
                "restart_required": False, "hot_reload": False,
            },
            "contributions": [
                {"point": "connectors", "count": 1, "names": ["mail"]},
                {"point": "shell_places", "count": 1, "names": ["mail"]},
            ],
        },
        {
            "ref": {"manager": "assistant", "kind": "connector", "id": "github"},
            "name": "GitHub",
            "origin": "standalone_connector",
            "categories": ["data"],
            "tier": "featured",
            "availability": {"state": "needs_setup", "reason": "not_configured"},
            "module_lifecycle": {
                "module_id": "github", "enabled": True, "loaded": True, "compiled": True,
                "restart_required": False, "hot_reload": False,
            },
            "contributions": [
                {"point": "connectors", "count": 1, "names": ["github"]},
            ],
        },
        # Featured built-in apps & voice
        {
            "ref": {"manager": "assistant", "kind": "builtin_module", "id": "health"},
            "name": "Health",
            "origin": "builtin_module",
            "categories": ["apps"],
            "tier": "featured",
            "availability": {"state": "available"},
            "module_lifecycle": {
                "module_id": "health", "enabled": True, "loaded": True, "compiled": True,
                "restart_required": False, "hot_reload": False,
            },
        },
        {
            "ref": {"manager": "assistant", "kind": "builtin_module", "id": "briefing"},
            "name": "Daily briefing",
            "origin": "builtin_module",
            "categories": ["apps"],
            "tier": "featured",
            "availability": {"state": "available"},
            "module_lifecycle": {
                "module_id": "briefing", "enabled": True, "loaded": True, "compiled": True,
                "restart_required": False, "hot_reload": True,
            },
            "contributions": [
                {"point": "hub_routes", "count": 1, "names": ["POST /api/v1/later/{id}/handled"]},
                {"point": "background_jobs", "count": 1, "names": ["briefing_schedule"]},
                {"point": "prompt_sections", "count": 1, "names": ["briefing_context"]},
            ],
        },
        {
            "ref": {"manager": "assistant", "kind": "builtin_module", "id": "recording"},
            "name": "Meeting recording",
            "origin": "builtin_module",
            "categories": ["apps", "voice_media"],
            "tier": "featured",
            "availability": {"state": "available"},
            "module_lifecycle": {
                "module_id": "recording", "enabled": True, "loaded": True, "compiled": True,
                "restart_required": False, "hot_reload": False,
            },
            "contributions": [
                {"point": "shell_places", "count": 1, "names": ["meetings"]},
                {"point": "settings", "count": 4, "names": [
                    "meeting_attendance_default", "meeting_transcription_extension",
                    "meeting_quiet_minutes", "recording_audio_days",
                ]},
                {"point": "background_jobs", "count": 1, "names": ["recording_finalize"]},
            ],
        },
        {
            "ref": {"manager": "assistant", "kind": "builtin_module", "id": "personal-todos"},
            "name": "Personal to-dos",
            "origin": "builtin_module",
            "categories": ["apps"],
            "tier": "featured",
            "availability": {"state": "available"},
            "module_lifecycle": {
                "module_id": "personal-todos", "enabled": True, "loaded": True, "compiled": True,
                "restart_required": False, "hot_reload": True,
            },
            "contributions": [
                {"point": "mcp_tools", "count": 4, "names": ["todo_list", "todo_add", "todo_done", "todo_update"]},
                {"point": "shell_places", "count": 1, "names": ["personal-todos"]},
            ],
        },
        {
            "ref": {"manager": "assistant", "kind": "builtin_module", "id": "weekly-review"},
            "name": "Weekly review",
            "origin": "builtin_module",
            "categories": ["apps"],
            "tier": "featured",
            "availability": {"state": "available"},
            "module_lifecycle": {
                "module_id": "weekly-review", "enabled": True, "loaded": True, "compiled": True,
                "restart_required": False, "hot_reload": True,
            },
            "contributions": [
                {"point": "hub_routes", "count": 3, "names": [
                    "GET /api/v1/weekly-reviews", "POST /api/v1/weekly-reviews", "PUT /api/v1/weekly-review/settings",
                ]},
                {"point": "background_jobs", "count": 2, "names": ["weekly_review_prepare", "weekly_review_call"]},
                {"point": "settings", "count": 1, "names": ["weekly-review"]},
            ],
        },
        {
            "ref": {"manager": "assistant", "kind": "builtin_module", "id": "task-workspace"},
            "name": "Task workspace",
            "origin": "builtin_module",
            "categories": ["apps"],
            "tier": "featured",
            "availability": {"state": "available"},
            "module_lifecycle": {
                "module_id": "task-workspace", "enabled": True, "loaded": True, "compiled": True,
                "restart_required": False, "hot_reload": True,
            },
            "contributions": [
                {"point": "shell_places", "count": 2, "names": ["tasks.page", "tasks.detail"]},
                {"point": "settings", "count": 1, "names": ["task-workspace"]},
                {"point": "background_jobs", "count": 1, "names": ["workspace_progress"]},
            ],
        },
        {
            "ref": {"manager": "assistant", "kind": "builtin_module", "id": "office"},
            "name": "Office files",
            "origin": "builtin_module",
            "categories": ["skills_tools"],
            "tier": "featured",
            "availability": {"state": "available"},
            "module_lifecycle": {
                "module_id": "office", "enabled": True, "loaded": True, "compiled": True,
                "restart_required": False, "hot_reload": False,
            },
            "contributions": [
                {"point": "shell_places", "count": 1, "names": ["office.preview"]},
                {"point": "node_programs", "count": 1, "names": ["office"]},
            ],
        },
        {
            "ref": {"manager": "assistant", "kind": "extension", "id": "voice"},
            "name": "Full-duplex voice",
            "origin": "builtin_extension",
            "categories": ["voice_media", "channels"],
            "tier": "featured",
            "availability": {"state": "available"},
            "module_lifecycle": {
                "module_id": "voice", "enabled": True, "loaded": True, "compiled": True,
                "restart_required": False, "hot_reload": False,
            },
            "contributions": [
                {"point": "voice", "count": 1, "names": ["realtime-voice"]},
                {"point": "settings", "count": 2, "names": ["dictation_transcription_mode", "dictation_transcription_extension"]},
            ],
        },
        {
            "ref": {"manager": "assistant", "kind": "extension", "id": "iphone"},
            "name": "iPhone control",
            "origin": "builtin_extension",
            "categories": ["devices_infra"],
            "tier": "featured",
            "availability": {"state": "available"},
            "module_lifecycle": {
                "module_id": "phone-extra", "enabled": True, "loaded": True, "compiled": True,
                "restart_required": False, "hot_reload": False,
            },
            "contributions": [
                {"point": "node_programs", "count": 1, "names": ["iphone"]},
            ],
        },
        # Installed marketplace extensions (including custom category + attention state)
        {
            "ref": {"manager": "assistant", "kind": "extension", "id": "nord-theme"},
            "name": "Nord Theme",
            "description": "Arctic color palette for light and dark surfaces.",
            "origin": "installed_extension",
            "categories": ["appearance"],
            "tier": "featured",
            "availability": {"state": "disabled"},
            "contributions": [
                {"point": "themes", "count": 2, "names": ["nord-light", "nord-dark"]},
            ],
        },
        # Advanced built-in system capabilities (folded in default All view)
        {
            "ref": {"manager": "assistant", "kind": "extension", "id": "cache-monitor"},
            "name": "Cache Monitor",
            "origin": "builtin_extension",
            "categories": ["governance_ops"],
            "tier": "advanced",
            "availability": {"state": "available"},
            "module_lifecycle": {
                "module_id": "cache-monitor", "enabled": True, "loaded": True, "compiled": True,
                "restart_required": False, "hot_reload": False,
            },
            "contributions": [
                {"point": "ui", "count": 1, "names": ["cache-overview"]},
            ],
        },
        {
            "ref": {"manager": "assistant", "kind": "extension", "id": "volc"},
            "name": "Volc",
            "origin": "builtin_extension",
            "categories": ["voice_media"],
            "tier": "advanced",
            "availability": {"state": "available"},
            "module_lifecycle": {
                "module_id": "volc", "enabled": True, "loaded": True, "compiled": True,
                "restart_required": False, "hot_reload": False,
            },
            "contributions": [
                {"point": "transcription", "count": 1, "names": ["volc-asr"]},
                {"point": "tts", "count": 1, "names": ["volc-tts"]},
            ],
        },
        {
            "ref": {"manager": "assistant", "kind": "builtin_module", "id": "engines-extra"},
            "name": "Engines Extra",
            "origin": "builtin_module",
            "categories": ["models_engines"],
            "tier": "advanced",
            "availability": {"state": "module_off"},
            "module_lifecycle": {
                "module_id": "engines-extra", "enabled": False, "loaded": False, "compiled": True,
                "restart_required": False, "hot_reload": False,
            },
            "contributions": [
                {"point": "node_programs", "count": 2, "names": ["tern", "rex"]},
            ],
        },
        {
            "ref": {"manager": "assistant", "kind": "builtin_module", "id": "execution-pools"},
            "name": "Execution pools",
            "origin": "builtin_module",
            "categories": ["models_engines"],
            "tier": "advanced",
            "availability": {"state": "available"},
            "module_lifecycle": {
                "module_id": "execution-pools", "enabled": True, "loaded": True, "compiled": True,
                "restart_required": False, "hot_reload": False,
            },
            "contributions": [
                {"point": "settings", "count": 2, "names": ["models.pools", "models.computers"]},
                {"point": "hub_routes", "count": 2, "names": ["GET /api/v1/execution-pools", "PUT /api/v1/execution-pools/{id}"]},
            ],
        },
        {
            "ref": {"manager": "assistant", "kind": "builtin_module", "id": "screen-share"},
            "name": "Screen sharing",
            "origin": "builtin_module",
            "categories": ["voice_media"],
            "tier": "advanced",
            "availability": {"state": "available"},
            "module_lifecycle": {
                "module_id": "screen-share", "enabled": True, "loaded": True, "compiled": True,
                "restart_required": False, "hot_reload": False,
            },
            "contributions": [
                {"point": "shell_places", "count": 1, "names": ["screen"]},
            ],
        },
        {
            "ref": {"manager": "assistant", "kind": "builtin_module", "id": "second-opinion"},
            "name": "Plan & decision second opinion",
            "origin": "builtin_module",
            "categories": ["skills_tools"],
            "tier": "advanced",
            "availability": {"state": "available"},
            "module_lifecycle": {
                "module_id": "second-opinion", "enabled": True, "loaded": True, "compiled": True,
                "restart_required": False, "hot_reload": True,
            },
            "contributions": [
                {"point": "mcp_tools", "count": 2, "names": ["second_opinion_ask", "second_opinion_review"]},
                {"point": "hub_routes", "count": 1, "names": ["POST /api/v1/second-opinion"]},
            ],
        },
    ]
    by_key = {}
    for item in [*fixture_items, *samples]:
        key = (item["ref"]["kind"], item["ref"]["id"])
        by_key[key] = item
    return list(by_key.values())


def build_categories_meta(items, lang):
    counts = Counter(cat for item in items for cat in item.get("categories", []))
    categories = []
    known_ids = set()
    for order, (cat_id, icon, labels) in enumerate(STANDARD_CATEGORIES):
        known_ids.add(cat_id)
        categories.append({
            "id": cat_id,
            "label": labels.get(lang, labels["en"]),
            "order": order,
            "count": counts[cat_id],
            "icon": icon,
        })
    for extra_id in sorted(cat_id for cat_id in counts if cat_id not in known_ids):
        labels = CUSTOM_CATEGORY_LABELS.get(extra_id)
        label = labels.get(lang, labels["en"]) if labels else extra_id.replace("-", " ").replace("_", " ").capitalize()
        categories.append({
            "id": extra_id,
            "label": label,
            "order": len(categories),
            "count": counts[extra_id],
            "icon": "unknown_custom_icon" if extra_id == "study-notes" else None,
        })
        if categories[-1]["icon"] is None:
            del categories[-1]["icon"]
    return categories


def register(d):
    d.help("MOCK_INTEGRATIONS_MATRIX=1  four online managers spanning capabilities catalog v1, projection v1, and legacy")
    hub = d.hub
    if os.environ.get("MOCK_INTEGRATIONS_MATRIX") != "1" or not hub._stamps():
        return
    cases = [case["expected"] for filename in ("builtin-details.json", "views.json")
             for case in json.loads((FIXTURES / filename).read_text(encoding="utf-8"))["cases"]]
    details = {}
    for case in cases:
        if "detail" in case and case["detail"]["item"]["ref"]["id"] != "bridge":
            detail = case["detail"]
            ref = detail["item"]["ref"]
            details[ref["kind"], ref["id"]] = detail
    # WeChat uses the existing channel settings fixture, whose routing values follow each manager's Labs setting.
    if hub.CHANNELS_MODE:
        ref = {"kind": "channel", "id": "wechat"}
        available = {"state": "available"}
        details["channel", "wechat"] = {
            "item": {"ref": ref, "name": "WeChat", "origin": "standalone_channel",
                     "availability": available, "capabilities": ["channels"]},
            "sections": [{"kind": "conversation_and_push", "ref": ref, "availability": available, "edit": "settings"}],
            "availability": [],
        }
    aliases = {("connector", id): (kind, id) for kind, id in (("extension", "imessage"), ("service", "lark"), ("service", "mail"))}

    capability_items = build_capability_items()
    for key, category in ((('channel', 'wechat'), 'channels'), (('service', 'lark'), 'data')):
        if key in details:
            item = details[key]["item"]
            capability_items.append({
                "ref": dict(item["ref"], manager="assistant"), "name": item["name"],
                "origin": item["origin"], "availability": item["availability"],
                "categories": [category], "tier": "featured",
            })
    capability_by_key = {(item["ref"]["kind"], item["ref"]["id"]): item for item in capability_items}
    module_state_by_manager = {}

    def initial_module_state():
        state = {}
        for item in capability_items:
            lc = item.get("module_lifecycle")
            if lc:
                state[lc["module_id"]] = {
                    "enabled": lc["enabled"],
                    "loaded": lc["loaded"],
                    "compiled": lc["compiled"],
                    "hot_reload": lc["hot_reload"],
                }
        return state

    def manager_modules(manager):
        if manager not in module_state_by_manager:
            module_state_by_manager[manager] = initial_module_state()
        return module_state_by_manager[manager]

    def sync_roster_features(manager):
        entry = next((e for e in hub.MANAGERS["list"] if e["id"] == manager), None)
        if not entry:
            return
        mods = manager_modules(manager)
        entry["module_features"] = ["modules", *[f"module.{mid}" for mid, st in sorted(mods.items()) if st["loaded"]]]

    def project_item(item, manager, include_names):
        projected = with_owner(item, manager)
        lc = projected.get("module_lifecycle")
        if lc:
            st = manager_modules(manager).get(lc["module_id"])
            if st:
                lc = dict(lc)
                lc["enabled"] = st["enabled"]
                lc["loaded"] = st["loaded"]
                lc["restart_required"] = bool(lc["compiled"] and not lc["hot_reload"] and st["enabled"] != st["loaded"])
                projected["module_lifecycle"] = lc
                if not st["loaded"]:
                    projected["availability"] = {"state": "module_off"}
                elif projected["availability"]["state"] == "module_off":
                    projected["availability"] = {"state": "available"}
        if not include_names and "contributions" in projected:
            projected["contributions"] = [
                {"point": c["point"], "count": c["count"]}
                for c in projected["contributions"]
            ]
        return projected

    def capability_sections(item, manager):
        if item["availability"]["state"] == "module_off":
            return []
        ref = item["ref"]
        kind, res_id = ref["kind"], ref["id"]
        if kind == "builtin_module":
            return []
        if kind == "service" and res_id == "feishu-bot":
            return [
                {"kind": "connection", "ref": ref, "availability": {"state": "available"}, "edit": "settings", "credentials_edit": "read_only"},
                {"kind": "routing", "ref": {"manager": manager, "kind": "channel", "id": "feishu"}, "availability": {"state": "available"}, "edit": "settings"},
                {"kind": "connection", "ref": {"manager": manager, "kind": "connector", "id": "larkcli"}, "availability": {"state": "available"}, "edit": "settings"},
                {"kind": "routing", "ref": {"manager": manager, "kind": "connector", "id": "larkcli"}, "availability": {"state": "available"}, "edit": "settings"},
            ]
        if kind == "service" and res_id in ("lark", "mail"):
            return [
                {"kind": "connection", "ref": ref, "availability": {"state": "available"}, "edit": "settings"},
                {"kind": "routing", "ref": ref, "availability": {"state": "available"}, "edit": "settings"},
            ]
        if kind == "channel" and res_id == "wechat":
            return [{"kind": "routing", "ref": ref, "availability": item["availability"], "edit": "settings"}]
        if kind == "connector":
            return [
                {"kind": "connection", "ref": ref, "availability": item["availability"], "edit": "settings"},
                {"kind": "routing", "ref": ref, "availability": item["availability"], "edit": "settings"},
            ]
        if kind == "extension":
            return [
                {"kind": "configuration", "ref": ref, "availability": item["availability"], "edit": "settings"},
            ]
        return []

    def detail_for(key, manager):
        detail = with_owner(details[key], manager)
        if key == ("channel", "wechat"):
            detail["item"]["name"] = "WeChat" if manager == "assistant" else "Work WeChat"
        return detail

    def seed():
        module_state_by_manager.clear()
        entries = {entry["id"]: entry for entry in hub.MANAGERS["list"]}
        for manager, (name, projection, cap_catalog, labs) in MATRIX.items():
            if manager not in entries:
                entries[manager] = {"id": manager, "name": name, "online": True}
                hub.MANAGERS["list"].append(entries[manager])
            if projection:
                entries[manager]["integrations_projection_v1"] = True
            if cap_catalog:
                entries[manager]["capabilities_catalog_v1"] = True
                sync_roster_features(manager)
            hub.MANAGER_INTEGRATIONS_V2[manager] = labs

    def read(h, req):
        selection = hub.other_manager(h)
        if selection and selection[1]:
            return h.send_json(*selection[1])
        manager = selection[0] if selection else hub.MANAGERS["default"]
        entry = next(entry for entry in hub.MANAGERS["list"] if entry["id"] == manager)
        if not entry.get("integrations_projection_v1"):
            return h.send_json({"error": "Not Found"}, 404, add_error_code=False)
        if hub.is_read_only(h):
            return h.send_json({"error": "Forbidden"}, 403)
        if req.path == BASE:
            items = [detail_for(key, manager)["item"] for key in details]
            counts = Counter(cap for item in items for cap in item["capabilities"])
            return h.send_json({"items": items, "availability": [],
                                "counts": {"all": len(items), **{key: counts[key] for key in ("channels", "data", "tools")}}})
        key = tuple(map(unquote, req.match.groups()))
        canonical = aliases.get(key, key)
        if canonical not in details:
            return h.send_json({"error": "Not Found"}, 404, add_error_code=False)
        return h.send_json(detail_for(canonical, manager))

    def read_capabilities(h, req):
        selection = hub.other_manager(h)
        if selection and selection[1]:
            return h.send_json(*selection[1])
        manager = selection[0] if selection else hub.MANAGERS["default"]
        entry = next(entry for entry in hub.MANAGERS["list"] if entry["id"] == manager)
        if not entry.get("capabilities_catalog_v1"):
            return h.send_json({"error": "Not Found"}, 404, add_error_code=False)
        if hub.is_read_only(h):
            return h.send_json({"error": "Forbidden"}, 403)
        lang = resolve_lang((req.query.get("lang") or [""])[0] or h.headers.get("Accept-Language"))
        if req.path == CAPABILITIES_BASE:
            items = [project_item(item, manager, include_names=False) for item in capability_items]
            categories = build_categories_meta(items, lang)
            return h.send_json({"categories": categories, "items": items, "total": len(items)})
        key = tuple(map(unquote, req.match.groups()))
        canonical = aliases.get(key, key)
        item = capability_by_key.get(canonical)
        if item is None:
            return h.send_json({"error": "Not Found"}, 404, add_error_code=False)
        projected = project_item(item, manager, include_names=True)
        return h.send_json({"item": projected, "sections": capability_sections(projected, manager)})

    def modules_view_for(manager):
        mods = manager_modules(manager)
        enabled = sorted(mid for mid, st in mods.items() if st["enabled"])
        disabled = sorted(mid for mid, st in mods.items() if not st["enabled"])
        loaded = sorted(mid for mid, st in mods.items() if st["loaded"])
        restart_required = any(st["compiled"] and not st["hot_reload"] and st["enabled"] != st["loaded"] for st in mods.values())
        return {
            "enabled": enabled,
            "disabled": disabled,
            "opt_in": ["personal-todos", "task-workspace"],
            "loaded": loaded,
            "restart_required": restart_required,
        }

    def read_modules(h, req):
        selection = hub.other_manager(h)
        if selection and selection[1]:
            return h.send_json(*selection[1])
        manager = selection[0] if selection else hub.MANAGERS["default"]
        if hub.is_read_only(h):
            return h.send_json({"error": "Forbidden"}, 403)
        return h.send_json(modules_view_for(manager))

    def write_modules(h, req):
        selection = hub.other_manager(h)
        if selection and selection[1]:
            return h.send_json(*selection[1])
        manager = selection[0] if selection else hub.MANAGERS["default"]
        if hub.is_read_only(h):
            return h.send_json({"error": "Forbidden"}, 403)
        try:
            body = req.json()
        except ValueError:
            return h.send_json({"error": "Invalid JSON"}, 400)
        mod_id = body.get("module")
        state = body.get("state")
        if not isinstance(mod_id, str) or state not in ("enabled", "disabled"):
            return h.send_json({"error": "Invalid module switch request"}, 400)
        mods = manager_modules(manager)
        entry = mods.get(mod_id)
        if entry is None:
            entry = {"enabled": False, "loaded": False, "compiled": True, "hot_reload": False}
            mods[mod_id] = entry
        next_on = state == "enabled"
        entry["enabled"] = next_on
        if entry["hot_reload"]:
            entry["loaded"] = next_on
        sync_roster_features(manager)
        return h.send_json(modules_view_for(manager))

    def restart_manager_route(h, req):
        if hub.is_read_only(h):
            return h.send_json({"error": "Forbidden"}, 403)
        manager = unquote(req.match.group(1))
        mods = manager_modules(manager)
        for st in mods.values():
            if st["compiled"]:
                st["loaded"] = st["enabled"]
        sync_roster_features(manager)
        return h.send_json({"ok": True, "manager": manager, "mode": "supervised"})

    def graduated(h, req):
        manager = h.headers.get("X-Persona-Manager") or req.query.get("manager", [""])[0]
        if manager != "assistant" or hub.is_read_only(h):
            return False
        try:
            body = req.json()
        except ValueError:
            return False
        if not isinstance(body, dict) or body.get("integrations_v2") is not False:
            return False
        return h.send_json({"error": "Integrations is enabled for this assistant.", "code": "integrations_v2_graduated"}, 409)

    seed()
    d.on_reset(seed)
    d.route("GET", BASE, read)
    d.route("GET", BASE + r"/([^/]+)/([^/]+)", read)
    d.route("GET", CAPABILITIES_BASE, read_capabilities)
    d.route("GET", CAPABILITIES_BASE + r"/([^/]+)/([^/]+)", read_capabilities)
    d.route("GET", "/api/v1/assistant/modules", read_modules)
    d.route("PUT", "/api/v1/assistant/modules", write_modules)
    d.route("POST", r"/api/v1/managers/([^/]+)/restart", restart_manager_route)
    d.route("PUT", "/api/v1/assistant", graduated)
