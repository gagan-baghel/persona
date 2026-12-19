"""A dispatched task waiting for a prerequisite, a domain of scripts/mock/mock_domains.py (#26928, the web's #25064).

MOCK_DISPATCH_PREREQ=1 (with MOCK_TASKS=1): the main conversation's newest hand-off is a started plan of two tasks. The
first, "Organize the test data", has its Agent working; the second, "Generate the report", waits for it (`after`) and
has no Agent yet. Its plan task and its to-do carry the hub's read-time `prerequisites` ([{todo_id, title, done}]) and
the start queue's `todo_blockers` reason, so the clients show it waiting on a prerequisite, named by its title, never
"Starting the agent". =done marks the prerequisite done (the report's Agent has not started yet). /mock/reset puts the
to-dos back.
"""
import copy
import os

HELP = ("MOCK_DISPATCH_PREREQ=1  (with MOCK_TASKS) the newest hand-off in the main chat: a task whose Agent waits for "
        "another task to be done (`after`, `prerequisites`), next to the prerequisite's working Agent; =done: the "
        "prerequisite is done and the Agent not started yet (#26928)")
MODE = os.environ.get("MOCK_DISPATCH_PREREQ", "")
PLAN = "plan_prereq"
PREP, REPORT = "todo_prereq_prep", "todo_prereq_report"
PREP_TITLE, REPORT_TITLE = "Organize the test data", "Generate the report"
SESSION = "a1f3c2d4-0000-4000-8000-000000026928"
CWD = "/Users/me/code/reports"


def register(d):
    d.help(HELP)
    if not MODE:
        return
    hub = d.hub
    if not getattr(hub, "MOCK_TASKS", False):
        return  # the main conversation's feed is MOCK_TASKS'
    done = MODE == "done"
    prerequisites = [{"todo_id": PREP, "title": PREP_TITLE, "done": done}]
    hub.SESSIONS.append(hub.sess("macbook", SESSION, PREP_TITLE, CWD, "working", "working", "reports", 3, "prep", 0, 1,
                                 "Sorting the test fixtures by date"))
    hub.ITEMS[SESSION] = [hub.it("user", "text", 3, text=PREP_TITLE), hub.it("assistant", "text", 1, text="Sorting the test fixtures by date")]
    agent = {"machine_id": "macbook", "session_id": SESSION, "linked_at": hub.ago(minutes=3), "released_at": None,
             "title": PREP_TITLE, "cwd": CWD, "agent": "claude", "start_error": "", "source": "manual", "via": ""}
    todos = [
        {"id": PREP, "title": PREP_TITLE, "notes": "Made up for screenshots.", "origin": hub.ASK1, "plan_id": PLAN,
         "item_type": "task", "created_at": hub.ago(minutes=3), "updated_at": hub.ago(minutes=1),
         "done_at": hub.ago(minutes=1) if done else None, "spaces": [], "quiet": False,
         "agents": [dict(agent, released_at=hub.ago(minutes=1)) if done else agent]},
        {"id": REPORT, "title": REPORT_TITLE, "notes": "Made up for screenshots.", "origin": hub.ASK1, "plan_id": PLAN,
         "item_type": "task", "created_at": hub.ago(minutes=3), "updated_at": hub.ago(minutes=3), "done_at": None,
         "spaces": [], "quiet": False, "agents": [], "after": [PREP], "prerequisites": prerequisites},
    ]
    hub.TODOS_INIT.extend(copy.deepcopy(todos))
    hub.TODOS.extend(copy.deepcopy(todos))

    def task(title, todo, **kw):
        return dict({"title": title, "prompt": title, "machine": "macbook", "cwd": CWD, "launcher": "", "model": "",
                     "permission": "acceptEdits", "readonly": False, "why": "", "todo_id": todo}, **kw)

    report = task(REPORT_TITLE, REPORT, after=[PREP], prerequisites=prerequisites)
    if not done:
        report["queue"] = {"key": "todo_blockers", "reason": "Waiting for 1 prerequisite"}
    hub.TASK_PLANS[PLAN] = {"id": PLAN, "conversation": hub.ASK1, "state": "started", "created_at": hub.ago(minutes=3),
                            "updated_at": hub.ago(minutes=3), "tasks": [task(PREP_TITLE, PREP), report]}
    hub.TASK_FEED.setdefault(hub.ASK1, []).append({"id": "feed_prereq_plan", "conversation": hub.ASK1,
                                                   "at": hub.ago(minutes=0.5), "kind": "plan", "ref": PLAN, "body": {}})

    def reset():
        """After mock_hub.py's reset: both to-dos back as they started."""
        hub.TODOS[:] = [t for t in hub.TODOS if t.get("id") not in (PREP, REPORT)] + copy.deepcopy(todos)
    d.on_reset(reset)
