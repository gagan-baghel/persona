"""The user's own model groups in the web model panel (docs/web/web.md "The user's own groups", #21262).

MOCK_MODEL_GROUP_RULES=1 (with MOCK_MODEL_PICK=1): the main chat runs on gateway-api, a made-up gateway that names its
models its own way: a vendor path, a dated snapshot, a level suffix, and an alias (ds41-flash-x) the panel can't
recognize, so it sits under Other until a rule of the user's (Settings › Models › Connections › Model groups) names its
group. The rules themselves stay in the browser; this only lists the models, for the web's before / after screenshots.
Not MOCK_MODEL_PICK_GROUPS, mock_hub.py's launchers that share their first word.
"""
import os

HELP = ("MOCK_MODEL_GROUP_RULES=1  With MOCK_MODEL_PICK: the main chat defaults to gateway-api, a gateway whose model IDs "
        "the panel's series recognition partly misses (ds41-flash-x lands under Other), for Settings › Models › "
        "Connections › Model groups screenshots (#21262)")
MODELS = ("claude-opus-5-5", "claude-haiku-4-5-20251001", "compat/deepseek-v4.1-flash", "ds41-flash-x",
          "gemini-3.5-flash-high", "glm-5.3")


def register(d):
    d.help(HELP)
    if os.environ.get("MOCK_MODEL_GROUP_RULES") != "1" or not d.hub.MODEL_PICK_MODE:
        return
    d.hub.MODEL_PICK_LAUNCHERS[:] = [
        {"name": "gateway-api", "display_name": "Gateway API", "model": "claude-opus-5-5", "agent": "claude", "source": "persona"},
        {"name": "claude", "model": "opus", "source": "builtin"},
    ]
    d.hub.MODEL_PICK_HOME = d.hub.MODEL_PICK_DEFAULT = "gateway-api"
    d.hub.LAUNCHER_MODELS["gateway-api"] = {"agent": "claude", "models": [
        {"id": "default", "name": "Default (recommended)", "description": "Use the default model (currently claude-opus-5-5)",
         "resolved": "claude-opus-5-5", "default": True, "efforts": d.hub._CLAUDE_EFFORTS},
    ] + [{"id": m, "name": m, "description": "From gateway"} for m in MODELS]}
