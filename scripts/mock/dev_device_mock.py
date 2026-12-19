"""A reply that names a block device, and two titles before and after the bracket-tag fix (UX review D8, G16), a
domain of scripts/mock/mock_domains.py.

MOCK_DEV_DEVICE=1: an Agents chat whose reply's table names the block device /dev/vda1 in a code span, with the stat
route answering it as "file" (the old node classification), so the pre-fix web turned it into a basename "vda1" chip
and the fixed client keeps the text as written. Also two chats with the old and the fixed generated title of the same
"[体验测试]" request (bracket dropped and UTC date, bracket kept and user-zone date); the web renders a hub title as
given, and the Go title tests pin generation. Moved out of mock_hub.py, whose switches are frozen
(scripts/mock/mock_hub_switches.txt).
"""
import os

HELP = ("MOCK_DEV_DEVICE=1  a reply naming /dev/vda1 in a code span that an older node's stat calls a file (D8), and the "
        "old and fixed generated titles of a [体验测试] request (G16)")
ON = os.environ.get("MOCK_DEV_DEVICE") == "1"

DEV_DEVICE = "a1f3c2d4-0000-4000-8000-00000000d8d8"
G16_OLD = "a1f3c2d4-0000-4000-8000-00000000a160"
G16_NEW = "a1f3c2d4-0000-4000-8000-00000000a161"

DEV_TABLE = """两条只读命令已在本机执行成功，结果如下：

| 检查项 | 结果 | 说明 |
| --- | --- | --- |
| 当前时间 | 2026-12-08 17:53:36 | 与快照时间一致 |
| 根分区设备 | `/dev/vda1` | 挂载点 / |
| 总容量 | 504 GB | — |
| 使用率 | 6% | 磁盘空间充裕 |

小结：根分区是 `/dev/vda1`，运行稳定。"""


def add(hub):
    """The three chats and their items, as mock_hub.py made them."""
    title = "[体验测试] 设备路径渲染"
    hub.SESSIONS.append(hub.sess("macbook", DEV_DEVICE, title, "/home/me/persona-test", "done", "idle", "review", 1, title, 9, 3,
                                 "根分区设备 /dev/vda1"))
    hub.ITEMS[DEV_DEVICE] = [
        hub.it("user", "text", 5, text="请用工具运行 uptime 和 df -h /，用一个小表格总结结果（只读命令即可）。"),
        hub.it("assistant", "text", 2, text=DEV_TABLE),
    ]
    hub.SESSIONS.append(hub.sess("macbook", G16_OLD, "1208 | 探索 | Markdown 全元素页面渲染测试", "/home/me/persona-test", "done", "idle",
                                 "review", 1, "list-persona-hub-files", 8, 2, "Markdown 全元素渲染"))
    hub.SESSIONS.append(hub.sess("macbook", G16_NEW, "1209 | 探索 | [体验测试] Markdown 全元素页面渲染测试", "/home/me/persona-test", "done",
                                 "idle", "review", 1, "[体验测试] Markdown 全元素页面渲染测试", 8, 2, "Markdown 全元素渲染"))
    for sid in (G16_OLD, G16_NEW):
        hub.ITEMS[sid] = [hub.it("user", "text", 5, text="[体验测试] 渲染测试：Markdown 全元素页面"),
                          hub.it("assistant", "text", 2, text="已按要求渲染标题、表格与代码块。")]


def register(d):
    d.help(HELP)
    if not ON:
        return
    hub = d.hub
    add(hub)

    def stat(h, req):
        # An older node classifying the block device as a regular file (D8); the file page's Info (detail=1) is
        # mock_hub.py's as before.
        if req.query.get("detail", [""])[0] == "1":
            return False
        cwd = req.query.get("cwd", [""])[0]
        paths = req.query.get("path", []) + [x for x in req.query.get("paths", [""])[0].split("\n") if x]
        return h.send_json({"stats": [{"path": x, "kind": "file" if x == "/dev/vda1" else (
            hub.file_kind(hub.file_path(x, cwd)) if hub.file_path(x, cwd) else "missing")} for x in paths]})

    d.route("GET", r"/api/v1/machines/[^/]+/stat", stat)
