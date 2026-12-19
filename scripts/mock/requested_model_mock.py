"""Agents started on a model of their own, before their first reply (#27911), for the apps' before / after screenshots.

MOCK_REQUESTED_MODEL=1: two Agents Persona started with claude-fable-5-2 a minute ago that have not answered yet. The node
already reports `requested_model` for them; their `model` (what the replies name) is still empty. The rows, the space's
tab list and the avatar name the requested model as the web's sessionDisplayModel does.
- MacBook's weather space gets one more tab: `-openSession macbook/c7d1e2f3-0000-4000-8000-00000002791a -showSpaceTabs YES`
  opens the space's tab list over its chat. MacBook belongs to the mock's second manager, so the default Agents list
  leaves it out.
- Mac Studio's blog folder gets one more Agent, on the Agents list (`-tab dev`), whose row's model chip names it.
Synthetic names only.
"""
import os

MODE = os.environ.get("MOCK_REQUESTED_MODEL", "")
AGENT = "c7d1e2f3-0000-4000-8000-00000002791a"
LISTED = "c7d1e2f3-0000-4000-8000-00000002791b"
REQUESTED = "claude-fable-5-2"


def add(hub):
    """The Agents, once each: a reset that rebuilt the sessions gets them back."""
    have = {x["session_id"] for x in hub.SESSIONS}
    for mid, sid, title, cwd, space, sidx, slot, slidx, ask in (
            ("macbook", AGENT, "Draft the store listing", "/Users/me/code/weather", "weather", 1, "listing", 5,
             "Draft the App Store listing for the weather app."),
            ("studio", LISTED, "Add an RSS feed", "/Users/me/code/blog", "blog", 2, "2", 2,
             "Add an RSS feed to the blog.")):
        if sid in have:
            continue
        s = hub.sess(mid, sid, title, cwd, "working", "working", space, sidx, slot, slidx, 1, "", requested_model=REQUESTED)
        s.pop("model", None)  # no reply has named a model yet
        s.pop("last_text", None)
        hub.SESSIONS.append(s)
        hub.ITEMS[sid] = [hub.it("user", "text", 1, text=ask)]


def register(d):
    d.help("MOCK_REQUESTED_MODEL=1  an Agent on MacBook (weather space) and one on Mac Studio (blog) started on "
           "claude-fable-5-2 that have not answered yet: requested_model set, model empty (#27911)")
    if not MODE:
        return
    add(d.hub)
    d.on_reset(lambda: add(d.hub))
