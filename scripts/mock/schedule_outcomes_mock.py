"""Scheduled run outcomes from the start (#31885, #32009): MOCK_SCHEDULE_OUTCOMES=1|phases|settled|legacy.

mock_hub.py takes no new MOCK_* switch (scripts/mock/mock_hub_switches.txt, #32067), so the start switch lives here. It
starts the hub in a mode GET /mock/schedule/outcomes?mode=… also switches to while it runs (mock_hub.py's
apply_schedule_outcomes_mode): `phases` (or `1`) has runs in every phase, with run_states beside the finished runs;
`settled` has the received run succeeded; `legacy` has only the older hub's runs. /mock/schedule/reset goes back to the
starting schedule.
"""
import os

MODES = ("1", "phases", "settled", "legacy")
HELP = ("MOCK_SCHEDULE_OUTCOMES=1|phases|settled|legacy  Start with scheduled runs in every phase and run_states (1, phases), "
        "the received run succeeded (settled), or an older hub's runs only (legacy); GET /mock/schedule/outcomes?mode= "
        "switches while the hub runs (#31885)")


def register(d):
    d.help(HELP)
    mode = os.environ.get("MOCK_SCHEDULE_OUTCOMES", "")
    if mode not in MODES:
        return
    d.hub.apply_schedule_outcomes_mode("phases" if mode == "1" else mode)
