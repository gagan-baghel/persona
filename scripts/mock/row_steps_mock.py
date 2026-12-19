"""In Progress rows that say their step and open onto it (#25668): MOCK_ROW_STEPS=1, with MOCK_TASKS=1.

- The widget task's Agent reported step 3 of 5 to its supervisor (`supervision.progress`), the count a row without
  subtasks shows (the owner's 7c, 2026-12-07), and the manager's line for its step in the owner's language with the
  words it quotes (`activity_summary`, `activity_original`, #24549).
- The network tests Agent (also the cache task's) keeps a checklist (`plan`, 1 of 3 done, its item in progress): the
  cache task's row counts it and opens onto it.
- The network tests task has subtasks (`part_of`), one of them with a subtask of its own: one done, the rest not started.
  The tray folds them into its row (#25173) and the row opens onto them.
"""
import os

HELP = ("MOCK_ROW_STEPS=1  (with MOCK_TASKS=1) the widget task's reported step 3/5 and step summary, the network tests "
        "Agent's checklist, and subtasks under the network tests task (#25668)")

PARENT = "todo_task_tests"
SUBTASKS = [
    # id, title, parent, done, minutes ago
    ("todo_sub_retry", "请求重试和超时", PARENT, True, 40),
    ("todo_sub_errors", "错误码映射", PARENT, False, 38),
    ("todo_sub_fake", "本地假服务器", PARENT, False, 36),
    ("todo_sub_fake_rec", "录制假响应", "todo_sub_fake", False, 30),
]


def register(d):
    d.help(HELP)
    if os.environ.get("MOCK_ROW_STEPS") != "1" or os.environ.get("MOCK_TASKS") != "1":
        return
    hub = d.hub

    def sessions():
        for s in hub.SESSIONS:
            if s["session_id"] == hub.WIDGET:
                s.update(activity_summary="在跑测试", activity_original="swift test --filter WidgetLandscapeTests")
            if s["session_id"] == hub.TESTS:
                s.update(plan={"done": 1, "total": 3, "current": "Benchmark the Redis client", "at": hub.ago(minutes=3),
                               "items": [{"text": "Measure the local cache", "status": "done"},
                                         {"text": "Benchmark the Redis client", "status": "in_progress"},
                                         {"text": "Write up the trade-offs", "status": "pending"}]})

    def todos(target):
        for t in target:
            if t["id"] == "todo_task_widget":
                sup = dict(t.get("supervision") or {"supervisor": hub.ASK1, "state": "", "round": 0, "reviews": []})
                sup["progress"] = {"kind": "progress", "step": 3, "steps": 5, "text": "第 3/5 步：在跑横屏测试",
                                   "at": hub.ago(minutes=4)}
                t["supervision"] = sup
        have = {t["id"] for t in target}
        for tid, title, parent, done, minutes in SUBTASKS:
            if tid in have:
                continue
            target.append({"id": tid, "title": title, "notes": "", "done_at": hub.ago(minutes=minutes - 20) if done else None,
                           "created_at": hub.ago(minutes=minutes), "updated_at": hub.ago(minutes=minutes - 1), "origin": hub.ASK1,
                           "part_of": parent, "plan_id": "", "spaces": [], "agents": []})

    sessions()
    todos(hub.TODOS_INIT)
    todos(hub.TODOS)

    def reset():
        sessions()
        todos(hub.TODOS)

    d.on_reset(reset)
