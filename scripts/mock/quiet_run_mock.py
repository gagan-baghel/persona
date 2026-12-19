"""A scheduled run that ended as nothing to report (#20495, docs/assistant/assistant.md "Nothing to report (#20495)").

MOCK_QUIET_RUN=1: the last patrol but one (run_patrol_1) is recorded quiet with its one-line summary, as the run
history shows it ("Nothing to report · <summary>"). /mock/schedule/reset keeps it: the starting schedule is marked too.
"""
import os

HELP = "MOCK_QUIET_RUN=1  The last patrol but one ended as nothing to report, with its summary (#20495)"
RUN_ID = "run_patrol_1"
SUMMARY = "各项目都正常，没有新的问题"


def mark(runs):
    """Marks the quiet run in runs (the hub's run history, or its starting copy)."""
    for r in runs:
        if r["id"] == RUN_ID:
            r.update(quiet=True, summary=SUMMARY)


def register(d):
    d.help(HELP)
    if os.environ.get("MOCK_QUIET_RUN") != "1":
        return
    mark(d.hub.RUNS)
    mark(d.hub.SCHEDULE_START["runs"])
