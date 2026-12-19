"""Archived Persona chats (#25970), a domain of scripts/mock/mock_domains.py.

MOCK_ASSISTANT_ARCHIVED=<n>: n archived Persona chats, so the drawer's and All Chats' Archived show a count
(TabBarDrawerTests). Moved out of mock_hub.py, whose switches are frozen (scripts/mock/mock_hub_switches.txt).
"""
import os

HELP = "MOCK_ASSISTANT_ARCHIVED=<n>  n archived Persona chats, for the drawer's and All Chats' Archived (#25970)"
COUNT = int(os.environ.get("MOCK_ASSISTANT_ARCHIVED") or 0)


def sessions(hub, n):
    """The n archived chats, oldest last."""
    out = []
    for i in range(n):
        s = hub.assistant_sess("b2e4d6f8-0000-4000-8000-%012d" % (500 + i), "旧话题 %d" % (i + 1), 60 * 24 * (10 + i), "已经处理好了。")
        s.update(archived=True)
        out.append(s)
    return out


def register(d):
    d.help(HELP)
    # Where mock_hub.py put them: right after its four built-in chats, ahead of every chat a switch adds.
    d.hub.ASSISTANT[4:4] = sessions(d.hub, COUNT)
