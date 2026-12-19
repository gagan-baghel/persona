"""A month of synthetic to-dos around today for calendar screenshots, a domain of mock_domains.py."""
import copy
from datetime import timedelta
import os

HELP = ("MOCK_TODO_CALENDAR=1|busy  a month of to-dos around today for the calendar's screenshots; busy: today also has more "
        "than six in one hour and in its All Day row (#27122)")

# Each row: days from today (None: no due date), "HH:MM" or None (all day), title, who works on it
# (own: nobody; else the Agent's state), flags (done, high, remind). Plain literals: the simulator's
# Calendar is seeded from the same rows.
_CALENDAR_TODOS = [
    (-24, None, "交季度物业费", "own", "done"),
    (-17, "10:00", "体检预约", "own", "done"),
    (-11, None, "更新简历", "own", "done"),
    (-6, "15:00", "给客户发报价单", "own", "done"),
    (-3, None, "照片同步脚本支持 HEIC", "working", ""),
    (-1, "16:00", "续签健身卡", "own", ""),
    (0, None, "提交报销单", "own", ""),
    (0, "08:30", "整理本周会议纪要", "idle", "done"),
    (0, "10:00", "检查 PR #42", "working", ""),
    (0, "14:00", "排查 /orders 接口变慢", "needs_you", ""),
    (0, "14:00", "给妈妈订生日蛋糕", "own", "high,remind"),
    (0, "14:30", "回复房东邮件", "own", ""),
    (0, "18:00", "天气 App 发 1.3 版", "needs_you", ""),
    (0, "20:00", "博客迁移到 Astro", "unread", ""),
    (1, None, "准备季度汇报", "own", "high"),
    (1, "10:30", "牙医复诊", "own", "remind"),
    (2, None, "给 NAS 配自动备份", "own", "high,remind"),
    (2, "09:00", "设置页加搜索", "idle", ""),
    (2, "13:00", "数据库升级到 18", "needs_you", ""),
    (2, "16:00", "补 #412 回归测试", "working", ""),
    (2, "19:30", "取快递", "own", ""),
    (3, "19:00", "订周末机票", "own", ""),
    (5, "11:00", "去宜家买书架", "own", ""),
    (6, None, "交电费", "own", ""),
    (6, None, "给猫买粮", "own", ""),
    (6, None, "备份照片库", "working", ""),
    (6, None, "洗车", "own", ""),
    (8, None, "年会节目排练", "own", ""),
    (10, "09:30", "续保车险", "own", "high"),
    (15, None, "给 NAS 换硬盘", "working", ""),
    (None, None, "研究一下家用储能", "own", ""),
]

# MOCK_TODO_CALENDAR=busy (#27122): today's 14:00 hour has seven (the axis shows five and "2 more", red while one it
# hides is past due) and its All Day row seven (five and "2 more").
_BUSY_TODOS = [
    (0, "14:10", "确认周五的会议室", "own", ""),
    (0, "14:20", "回复设计稿的评论", "own", ""),
    (0, "14:45", "交水电费", "own", ""),
    (0, "14:50", "整理手机里的照片", "own", ""),
    (0, None, "给阳台的花浇水", "own", ""),
    (0, None, "取干洗的衣服", "own", ""),
    (0, None, "还图书馆的书", "own", ""),
    (0, None, "预约汽车保养", "own", ""),
    (0, None, "订周末的电影票", "own", ""),
    (0, None, "买猫砂", "own", ""),
]


def _todo_calendar_fixture(hub, busy=False):
    out = []
    local = hub.NOW.astimezone()
    states = {"working": "working", "needs_you": "blocked", "unread": "done", "idle": "idle"}
    for n, (days, clock, title, who, flags) in enumerate(_CALENDAR_TODOS + (_BUSY_TODOS if busy else [])):
        flags = set(filter(None, flags.split(",")))
        t = {"id": f"tc_{n}", "title": title, "notes": "", "done_at": None, "created_at": hub.ago(days=30),
             "updated_at": hub.ago(hours=2), "origin": "" if who == "own" else "conv_demo", "spaces": [], "agents": [],
             "priority": "high" if "high" in flags else ""}
        if days is None:
            pass
        elif clock:
            hour, minute = (int(x) for x in clock.split(":"))
            t["due_at"] = hub.today_at(hour, minute, days=days)
        else:
            t["due_date"] = (local + timedelta(days=days)).date().isoformat()
        if "done" in flags:
            t["done_at"] = t.get("due_at") or hub.today_at(17, days=days)
        if "remind" in flags:
            t["remind_at"] = hub.later(hours=20)
        if who != "own":
            sid = f"c3d5e7f9-0000-4000-8000-{2029000 + n:012d}"
            cwd = "/Users/me/code/persona"
            hub.SESSIONS.append(hub.sess("macbook", sid, title, cwd, states[who], who, "persona", 7, "1", 1, 30, "在做了。",
                                         pending=1 if who == "needs_you" else 0))
            t["agents"].append({"machine_id": "macbook", "session_id": sid, "linked_at": hub.ago(days=1), "released_at": None,
                                "title": title, "cwd": cwd, "agent": "claude", "start_error": "", "source": "spawned",
                                "via": ""})
        out.append(t)
    return out


def register(d):
    d.help(HELP)
    mode = os.environ.get("MOCK_TODO_CALENDAR")
    if mode not in ("1", "busy"):
        return
    todos = _todo_calendar_fixture(d.hub, busy=mode == "busy")
    d.hub.TODOS_INIT[:] = todos
    d.hub.TODOS[:] = copy.deepcopy(todos)
