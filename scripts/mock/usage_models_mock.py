"""Token usage by model on the Resources page (#23284): MOCK_USAGE_MODELS=none is a hub from before it.

Moved out of mock_hub.py under the switch freeze (#12737, scripts/mock/mock_hub_switches.txt). mock_hub.py keeps the
models' shaping (usage_models: each range's `models`, `model_days` and `model_hours`) and reads its USAGE_MODELS global
when it answers; this module turns it off at registration (the plan_start_mock.py pattern).
"""
import os

HELP = ("MOCK_USAGE_MODELS=none  Resources › usage from a hub before By model (#23284): no models, model_days or "
        "model_hours, so the page shows By project alone")


def register(d):
    d.help(HELP)
    if os.environ.get("MOCK_USAGE_MODELS", "") == "none":
        d.hub.USAGE_MODELS = False
