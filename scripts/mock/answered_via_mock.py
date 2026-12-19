"""Answered cards that say where each was answered (#22663): MOCK_ANSWERED_VIA=1.

Moved out of mock_hub.py under the switch freeze (#12737, scripts/mock/mock_hub_switches.txt). mock_hub.py keeps an
empty ANSWERED_VIA_HISTORY that GET /api/v1/interactions/history appends; this module fills it at registration with
four records in the history's record shape, answered on a device (the web, a watch), in a chat channel and by an
extension, for the web's Notifications card history.
"""
import os

HELP = ("MOCK_ANSWERED_VIA=1  the card history (GET /api/v1/interactions/history) adds four answered cards, each saying "
        "where it was answered: the web, a watch, a chat channel, an extension (#22663)")


def rows(hub):
    """The four records, timed from the mock's start as the inline list was."""
    return [  # i18n-ignore: mock data
        {"interaction": {"id": "ix_via_web", "machine_id": "studio", "session_id": hub.BLOG, "kind": "permission", "created_at": hub.ago(minutes=40),
                         "tool_name": "Bash", "tool_input": {"command": "ol POST /calendar/events '{\"summary\":\"周会\"}'"}},
         "status": "resolved", "resolved_at": hub.ago(minutes=39), "resolution": {"allow": True}, "ended_by": "device",
         "answered_via": {"kind": "device", "device_id": "dev_web", "device": "工作电脑上的浏览器", "platform": "web", "role": "full", "owner": True}},
        {"interaction": {"id": "ix_via_watch", "machine_id": "studio", "session_id": hub.BLOG, "kind": "permission", "created_at": hub.ago(minutes=55),
                         "tool_name": "Bash", "tool_input": {"command": "ol POST /conversations/oc_example/messages '{\"text\":\"今晚发版\"}'"}},
         "status": "resolved", "resolved_at": hub.ago(minutes=54), "resolution": {"allow": False}, "ended_by": "device",
         "answered_via": {"kind": "device", "device_id": "dev_watch", "device": "Apple Watch", "platform": "watchos", "role": "answer", "owner": True}},
        {"interaction": {"id": "ix_via_lark", "machine_id": "studio", "session_id": hub.BLOG, "kind": "permission", "created_at": hub.ago(hours=2),
                         "tool_name": "Bash", "tool_input": {"command": "ol PATCH /todos/example '{\"done\":true}'"}},
         "status": "resolved", "resolved_at": hub.ago(hours=2), "resolution": {"allow": True},
         "answered_via": {"kind": "channel", "channel": "lark"}},
        {"interaction": {"id": "ix_via_ext", "machine_id": "studio", "session_id": hub.BLOG, "kind": "permission", "created_at": hub.ago(hours=3),
                         "tool_name": "Bash", "tool_input": {"command": "npm run deploy"}},
         "status": "resolved", "resolved_at": hub.ago(hours=3), "resolution": {"allow": False}, "ended_by": "extension",
         "answered_via": {"kind": "extension", "extension": "example-reviewer", "role": "extension"}},
    ]


def register(d):
    d.help(HELP)
    if os.environ.get("MOCK_ANSWERED_VIA") == "1":
        d.hub.ANSWERED_VIA_HISTORY[:] = rows(d.hub)
