"""Today's token usage for the Resources page's shots (#23628, #23840).

MOCK_PACE=none answers GET /api/v1/usage/hours without `pace`, as a hub from before #21788 does (the Resources tile then
shows today's tokens alone). MOCK_USAGE_HOUR=<0-23> answers the token usage routes as if it were half past that hour today,
the hours' times moved onto this machine's clock so a client's "now" lands at that half past, whenever the shots are taken.

Moved out of mock_hub.py under the switch freeze (#12737, scripts/mock/mock_hub_switches.txt). mock_hub.py keeps the usage
shaping and reads its USAGE_PACE and USAGE_HOUR globals when it answers; this module sets them at registration (the
usage_models_mock.py pattern).
"""
import os

HELP = (
    "MOCK_PACE=none  Resources › usage from a hub before today's pace (#21788): GET /api/v1/usage/hours has no `pace`",
    "MOCK_USAGE_HOUR=<0-23>  the token usage routes answer as if it were half past that hour today (shots of today's curve)",
)


def register(d):
    for line in HELP:
        d.help(line)
    if os.environ.get("MOCK_PACE", "") == "none":
        d.hub.USAGE_PACE = False
    hour = os.environ.get("MOCK_USAGE_HOUR", "")
    if hour.isdigit():
        d.hub.USAGE_HOUR = hour
