"""An agent that keeps its plan with Claude Code's task tools (TaskCreate / TaskUpdate, #29276, #29553).

MOCK_TASK_PLANS=1: on the macbook, 「登录页的闪退」 has an earlier long answer, then four tasks made and worked through, two
done and the third in progress. Each call's result carries the plan as it left it (plan_snapshot), as the node sends it.
MOCK_TASK_PLANS=old: a node from before #29553, whose results carry none, with the session's own plan (Session.plan) only.
"""
import os

HELP = ("MOCK_TASK_PLANS=1|old  macbook 上「登录页的闪退」用 Claude Code 的任务工具记计划（4 项，做完 2 项，第 3 项进行中），"
        "每次调用的结果带 plan_snapshot（#29553）；old：旧节点，结果不带快照，只有会话的 plan")

TASKPLANS = "a1f3c2d4-0000-4000-8000-0000000c1e23"


def register(d):
    d.help(HELP)
    mode = os.environ.get("MOCK_TASK_PLANS")
    if mode not in ("1", "old"):
        return
    _task_plans(d.hub, mode == "old")


def _task_plans(hub, old):
    it, tool = hub.it, hub.tool
    subjects = [("复现登录页的崩溃", "正在复现登录页的崩溃"), ("修掉空的用户名导致的崩溃", "正在修空用户名的崩溃"),
                ("补一个单元测试", "正在补单元测试"), ("在模拟器上走一遍登录", "正在模拟器上走登录")]
    plan = []  # [id, subject, status, active form], as the node keeps it

    def snapshot():
        items = [{"id": "task:" + i, "subject": sub, "status": st, "active_form": af} for i, sub, st, af in plan]
        current = next((af or sub for _, sub, st, af in plan if st == "in_progress"), "")
        return {"items": items, "done": sum(st == "completed" for _, _, st, _ in plan), "total": len(plan),
                **({"current": current} if current else {})}

    def call(name, inp, result, ts_min):
        items = tool(name, inp, result, ts_min)
        if not old:
            items[1]["plan_snapshot"] = snapshot()
        return items

    def create(n, ts_min):
        sub, af = subjects[n - 1]
        plan.append([str(n), sub, "pending", af])
        return call("TaskCreate", {"subject": sub, "description": "", "activeForm": af}, "Task #%d created successfully: %s" % (n, sub), ts_min)

    def update(n, status, ts_min):
        plan[n - 1][2] = status
        return call("TaskUpdate", {"taskId": str(n), "status": status}, "Updated task #%d status" % n, ts_min)

    _t = [it("user", "text", 50, text="登录页偶尔会闪退，是什么原因？")]
    _t.append(it("assistant", "text", 49, text="\n\n".join([
        "看了崩溃日志，闪退都发生在点「登录」的那一刻：用户名输入框是空的时候，校验函数取了第一个字符，空字符串没有第一个字符就崩了。",
        "修法是先判断是不是空，空的就提示「请输入用户名」，不再往下走；再补一个测试盖住这个情况。"] * 4)))
    _t.append(it("user", "text", 30, text="按这个修，修完跑一下测试"))
    _t.append(it("assistant", "text", 29.9, text="好，我分四步来。"))
    for n in range(1, 5):
        _t += create(n, 29.8 - n / 10)
    _t += update(1, "in_progress", 29)
    _t += tool("Bash", {"command": "xcodebuild test -scheme Login -only-testing:LoginTests/testEmptyName", "description": "复现崩溃"},
               "Test Case 'testEmptyName' crashed: Fatal error: Index out of range", 27)
    _t += update(1, "completed", 26)
    _t += update(2, "in_progress", 25.9)
    _t += tool("Edit", {"file_path": "/Users/me/code/app/Login/NameCheck.swift", "old_string": "let first = name.first!",
                        "new_string": "guard let first = name.first else { return .empty }"}, "ok", 20)
    _t += update(2, "completed", 19)
    _t += update(3, "in_progress", 18.9)
    _t.append(it("assistant", "text", 10, text="空用户名的崩溃修好了，在补单元测试。"))
    _t.append(it("assistant", "tool_use", 1, tool_use_id="toolu_taskplans", tool_name="Bash",
                 tool_input={"command": "xcodebuild test -scheme Login -quiet", "description": "跑登录的测试"}))
    hub.ITEMS[TASKPLANS] = _t
    s = hub.sess("macbook", TASKPLANS, "登录页的闪退", "/Users/me/code/app", "working", "working", "app", 1, "login", 9, 0,
                 "空用户名的崩溃修好了，在补单元测试。")
    s["plan"] = {"done": 2, "total": 4, "current": "正在补单元测试", "at": hub.ago(minutes=18),
                 "items": [{"text": sub, "status": {"completed": "done"}.get(st, st)} for _, sub, st, _ in plan]}
    hub.SESSIONS.append(s)
