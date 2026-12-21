"""A plan task whose permission the hub cannot verify, and the owner's own confirmation of it (#35900 follow-up).

MOCK_PLAN_UNVERIFIED=1 (with MOCK_TASKS=1): the open plan in the main conversation (plan_mock_3) is one task to start
with Full access through a shell wrapper of Claude Code (launcher cc-wrap) on the MacBook's herdr. Its permission preview
(POST /api/v1/task-plans/{id}/permission-preview) says unverified because of agent_unknown, owner_confirmable: the
target resolved, nothing proves what agent cc-wrap runs; the card then offers "I confirm — start with Full access".
permission-start starts it only with confirm_unverified naming that row and the preview's revision, else 409
permission_preview_changed.
MOCK_PLAN_UNVERIFIED=plain: the same row without owner_confirmable or unverified_cause, as a hub from before them shows
it (no button, the generic sentence).
MOCK_PLAN_UNVERIFIED=causes: the open plan is three tasks, each unverified for another unverified_cause, none of them
confirmable: agent_unknown (a launcher whose agent can't be named), computer_offline (the Mac Studio is not
connected), target_unresolved (no folder settled yet); the card says why each can't start and what to do.
"""
import os

HELP = ("MOCK_PLAN_UNVERIFIED=1|plain|causes  (with MOCK_TASKS=1) the open plan's tasks preview as unverified; 1: one "
        "Full access task through a Claude Code wrapper, owner_confirmable; plain: the same without owner_confirmable "
        "or unverified_cause; causes: three tasks, one per unverified_cause, none confirmable")

MODE = os.environ.get("MOCK_PLAN_UNVERIFIED", "")
PLAN = "plan_mock_3"
REVISION = "mock-unverified-1"

# causes: each task with the row its preview returns (made-up computers, folders and launchers only)
CAUSE_TASKS = [
    (dict(title="清理旧的发布脚本", prompt="清理旧的发布脚本", why="发布脚本在 weather 仓库里，上次也是在 MacBook 上清的。",
          machine="macbook", cwd="/Users/me/code/weather", launcher="ship-wrap", model="", permission="bypassPermissions"),
     dict(requested="bypassPermissions", unverified_cause="agent_unknown", machine="macbook",
          workspace="/Users/me/code/weather", launcher="ship-wrap", host="herdr", agent="")),
    (dict(title="博客图片改成懒加载", prompt="博客的图片改成懒加载。", why="博客在 Mac Studio 上。", machine="studio",
          cwd="/Users/me/code/blog", launcher="", model="", permission="acceptEdits"),
     dict(requested="", unverified_cause="computer_offline", machine="studio", workspace="", launcher="", agent="")),
    (dict(title="整理下载文件夹", prompt="把下载文件夹按类型整理好。", why="下载文件夹在 MacBook 上。", machine="macbook",
          cwd="", launcher="", model="", permission="acceptEdits"),
     dict(requested="", unverified_cause="target_unresolved", machine="macbook", workspace="", launcher="", agent="")),
]


def register(d):
    d.help(HELP)
    if MODE not in ("1", "plain", "causes") or PLAN not in d.hub.TASK_PLANS:
        return
    hub = d.hub
    plan = hub.TASK_PLANS[PLAN]
    if MODE == "causes":
        base = dict(plan["tasks"][0])
        plan["tasks"] = [dict(base, **task) for task, _ in CAUSE_TASKS]
    else:
        plan["tasks"][0].update(title="清理旧的发布脚本", prompt="清理旧的发布脚本", why="发布脚本在 weather 仓库里，上次也是在 MacBook 上清的。",
                                machine="macbook", cwd="/Users/me/code/weather", launcher="cc-wrap", model="", permission="bypassPermissions")
    task = plan["tasks"][0]
    d.feature("permissions.task-plan-preview")

    def rows():
        if MODE == "causes":
            return [dict({"effective": "", "source": "device", "reason": "unverified", "revision": "mock-cause-%d" % i,
                          "allowed_modes": [], "model": ""}, **row) for i, (_, row) in enumerate(CAUSE_TASKS)]
        r = {"requested": "bypassPermissions", "effective": "", "source": "launcher", "reason": "unverified",
             "revision": REVISION, "allowed_modes": [], "machine": "macbook", "workspace": task["cwd"], "launcher": "cc-wrap",
             "host": "herdr", "agent": "claude", "model": ""}
        if MODE == "1":
            r.update(owner_confirmable=True, unverified_cause="agent_unknown")
        return [r]

    def review():
        listed = rows()
        return {"permissions": listed, "ready_count": 0, "blocked_count": len(listed)}

    def preview(h, req):
        h.send_json(review())

    def start(h, req):
        body = req.json()
        sent = body.get("permissions") or []
        confirmed = MODE == "1" and 0 in (body.get("confirm_unverified") or []) and sent[:1] and sent[0].get("revision") == REVISION
        if plan["state"] != "open":
            return h.send_json({"error": "this plan was already started or dismissed"}, 409)
        if not confirmed:
            return h.send_json(dict(review(), code="permission_preview_changed", error="permissions changed"), 409)
        hub.PLAN_START_LOG.append(body)
        plan["state"] = "started"
        h.send_json({"plan": plan})

    d.route("POST", r"/api/v1/task-plans/%s/permission-preview" % PLAN, preview)
    d.route("POST", r"/api/v1/task-plans/%s/permission-start" % PLAN, start)
