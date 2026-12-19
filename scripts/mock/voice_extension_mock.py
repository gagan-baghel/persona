"""Voice extension settings and keys, including the hub's needs_url refusal (#29133)."""
import os


# The form and the two secrets in the hub's zh-Hans words (GET /api/v1/extensions/voice/-/).  # i18n-ignore: hub output
_VOICE_FORM = [
    {"name": "url", "type": "string", "title": "服务地址", "pattern": "^wss?://[^/?#\\s]+",
     "description": "GPT-Live 兼容的会话地址，wss://<主机>/v1/live；ws:// 只用于内网，Key 会明文传输。换了主机，设置的 Key 会被清掉"},
    {"name": "name", "type": "string", "title": "名字", "description": "有几个服务时显示在模型名后面", "default": "GPT-Live"},
    {"name": "dialect", "type": "string", "title": "协议", "default": "live",
     "enum": [{"value": "live", "title": "GPT-Live"}, {"value": "codex", "title": "Codex（gpt-live-1-codex）"},
              {"value": "realtime", "title": "OpenAI Realtime（gpt-realtime）"}]},
    {"name": "models", "type": "array", "title": "模型", "description": "不填时读服务自己的模型列表",
     "items": {"name": "items", "type": "string", "pattern": "^[A-Za-z0-9][A-Za-z0-9_.:-]{0,127}$"}, "unique_items": True},
    {"name": "default_model", "type": "string", "title": "默认模型", "pattern": "^[A-Za-z0-9][A-Za-z0-9_.:-]{0,127}$"},
    {"name": "owner", "type": "string", "title": "语音里怎么称呼你"},
    {"name": "tts_url", "type": "string", "title": "TTS 服务地址", "pattern": "^https?://[^/?#@\\s]+(/[^?#\\s]*)?$",
     "description": "可选的 OpenAI 兼容流式 TTS 服务地址（http:// 或 https://，基础地址或完整 …/v1/audio/speech）。留空时继续使用实时服务自带的声音；换了主机后 TTS Key 会被清除"},
    {"name": "tts_model", "type": "string", "title": "TTS 模型", "description": "发给 TTS 服务的模型名；留空时发送 \"default\"",
     "pattern": "^\\S+$", "max_length": 128},
]
_VOICE_SECRETS = [
    {"name": "key", "title": "API Key", "set": False,
     "description": "作为 Authorization: Bearer 发给服务；只发给上面的服务地址，换了主机要重新填"},
    {"name": "tts_key", "title": "TTS API Key", "set": False,
     "description": "可选 API Key，作为 Authorization: Bearer 只发给上面的 TTS 地址；换了主机后会被清除"},
]
# Each key and the address it is only sent to, with the hub's needs_url words (hub-voice_extension.json).
_VOICE_KEY_URL = {"key": ("url", "先填服务地址，再设置 Key：Key 只发给这个地址"),
                  "tts_key": ("tts_url", "先填 TTS 服务地址，再设置 TTS Key：Key 只发给这个地址")}


def _voice_extension_setup(pl):
    """What the voice extension lacks, as its GET /info says it (modules/voice Config.Setup): url_and_key, url, key or ""."""
    url = bool((pl["config"].get("url") or "").strip())
    key = any(s["name"] == "key" and s["set"] for s in pl["secrets"])
    return "" if url and key else "url_and_key" if not url and not key else "url" if not url else "key"


def _voice_extension_needs(pl):
    """What the voice extension still needs in the hub's words (setup_url_and_key / setup_url / setup_key) and its status."""
    setup = _voice_extension_setup(pl)
    needs = [{"url_and_key": "实时语音服务的地址和 Key", "url": "实时语音服务的地址", "key": "实时语音服务的 Key"}[setup]] if setup else None
    if pl["enabled"]:
        pl["status"] = "needs_setup" if needs else "running"
    return needs



def register(d):
    d.help("MOCK_VOICE_EXTENSION=1|keys  (with MOCK_EXTENSIONS=1) The voice extension as the hub serves it: its form and its two keys (Key, TTS Key); 1 refuses a key before its address (400 needs_url), keys takes it")
    hub = d.hub
    mode = os.environ.get("MOCK_VOICE_EXTENSION", "") if hub.PLUGINS_MODE else ""
    if not mode:
        return
    hub.PLUGINS["voice"] = {"id": "voice", "name": "实时语音", "kind": "voice", "status": "needs_setup", "version": "1.0.1", "source": "builtin",
                        "enabled": True, "description": "在 App 里和 Persona 实时语音对话，语音来自 GPT-Live 兼容的实时服务。填服务地址和 Key 后打开。",
                        "contributes": {"voice": ["voice"], "transcription": ["gpt-live"]}, "form": {"fields": _VOICE_FORM}, "config": {},
                        "secrets": [dict(s) for s in _VOICE_SECRETS], "permissions": [hub._RUNS]}

    original_needs = hub._plugin_needs

    def needs(pl):
        if pl["id"] != "voice":
            return original_needs(pl)
        pl["needs_setup"] = _voice_extension_needs(pl)
        return pl

    hub._plugin_needs = needs

    def route(h, req):
        if req.path.startswith("/api/v1/extensions/") and not hub.EXTENSIONS_API:
            return False
        if req.path.endswith("/voice/info"):
            setup = _voice_extension_setup(hub.PLUGINS["voice"])
            h.send_json({"protocol": 2, "features": [], **({"setup": setup} if setup else {})})
            return
        key = req.match.group("key")
        pl = hub.PLUGINS.get("voice")
        if mode == "1" and req.method == "PUT" and pl and key in _VOICE_KEY_URL \
                and not (pl["config"].get(_VOICE_KEY_URL[key][0]) or "").strip():
            req.json()  # Parse the body before refusing, as the shared extension route does.
            h.send_json({"error": _VOICE_KEY_URL[key][1], "code": "needs_url"}, 400)
            return
        return False

    d.route(["GET", "POST", "PUT", "PATCH", "DELETE"],
            r"/api/v1/(?:plugins|extensions)/voice/(?:info|-/secrets/(?P<key>key|tts_key))", route)
