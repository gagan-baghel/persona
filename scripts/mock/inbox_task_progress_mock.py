"""A confirmed linked task with its progress on an Inbox item (docs/assistant/inbox.md, #25267), a domain of
scripts/mock/mock_domains.py, so the apps can show a linked task's progress label from the mock. With
MOCK_INBOX_TASK_PROGRESS set to a progress state, the first Inbox item gets one confirmed linked task in that state,
with the projection's progress fields (`InboxLinkedTask` on Apple):

    MOCK_INBOX_TASK_PROGRESS=waiting_on_you|working|done_for_review|stuck

With it off, the Inbox doesn't change. GET /mock/reset puts the task back after the built-in reset.
"""
import os

MODE = os.environ.get("MOCK_INBOX_TASK_PROGRESS", "")
STATES = ("waiting_on_you", "working", "done_for_review", "stuck")
HELP = ("MOCK_INBOX_TASK_PROGRESS=waiting_on_you|working|done_for_review|stuck  the first Inbox item gets a confirmed "
        "linked task in that progress state (#25267)")
TASK_ID = "task-mock-progress"
HUB = None  # mock_hub.py's globals (mock_domains.Hub), from register


def linked_task(state):
    return {"id": TASK_ID, "title": "整理示例报销单", "phase": "doing", "via": "link", "following": True,
            "link_state": "confirmed", "progress_state": state, "progress_summary": "示例：确认报销金额",
            "progress_at": HUB.ago(minutes=12)}


def attach():
    """The first Inbox item carries the task; the item id is what /mock/inbox_task_progress answers."""
    for item in HUB.INBOX:
        if isinstance(item, dict) and item.get("id"):
            item["linked_tasks"] = [linked_task(MODE)]
            return item["id"]
    return None


def control(h, req):
    item = next((x["id"] for x in HUB.INBOX if isinstance(x, dict) and x.get("linked_tasks")), None)
    h.send_json({"state": MODE, "item": item})


def register(d):
    global HUB
    HUB = d.hub
    d.help(HELP)
    if MODE not in STATES:
        return
    attach()
    d.route("GET", "/mock/inbox_task_progress", control)
    d.on_reset(attach)
