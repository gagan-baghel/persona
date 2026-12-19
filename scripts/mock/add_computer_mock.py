"""Adding a computer from a signed-in device (#287, docs/assistant/onboarding.md 4.2, 5.3)."""
from datetime import datetime, timedelta, timezone
import os
import re
import threading

HELP = (
    "MOCK_ADD_COMPUTER=1|seed  机器 › 添加电脑（#287）：features 有 machines_add / machine_trust，pair-codes 的 add 加一台待确认的电脑，"
    "MOCK_ADD_COMPUTER_JOIN 秒后（默认 8，0 = 不来）它连上来等确认；seed 另列一台没连过的待确认电脑、Mac Studio 离线（link_offline）；"
    "MOCK_ADD_COMPUTER_ERROR=tls_required|mesh_member|too_many_pending|no_manager|installing|assistant_offline|owners_unknown 拒绝添加，MOCK_ADD_COMPUTER_NO_SITE=1 不给安装命令；"
    "add.manager 把电脑加到那个助手名下（回包 manager；助手离线时 /machines 先不列它），MOCK_ADD_COMPUTER_NO_MANAGER=1 模拟不认它的旧 hub（回包没有 manager）"
)
PENDING_TEXT = "等你在新版 App 或网页里确认这是你的电脑"
ERRORS = {
    "tls_required": (409, "Persona 服务器还没打开安全连接，电脑接不进来"),
    "mesh_member": (409, "这台 hub 是组里的成员，到中心 hub 上添加电脑"),
    "too_many_pending": (429, "已经有 3 台电脑在等确认"),
}
MANAGER_ERRORS = {
    "no_manager": (404, {"en": "There\u2019s no such assistant", "zh-Hans": "没有这个助手", "ja": "そのアシスタントはありません"}),
    "installing": (409, {"en": "This assistant isn\u2019t installed yet. Add the computer once it is",
                         "zh-Hans": "这个助手还没装好，装好后再添加电脑",
                         "ja": "このアシスタントはまだインストールされていません。インストールが終わってからコンピュータを追加してください"}),
    "assistant_offline": (503, {"en": "This computer is with an assistant that\u2019s offline right now, so it can\u2019t be moved. Try again when that assistant is back",
                                "zh-Hans": "这台电脑现在所在的助手不在线，挪不过来。等那个助手上线后再试",
                                "ja": "このコンピュータが今いるアシスタントがオフラインのため、移動できません。そのアシスタントがオンラインに戻ってからもう一度お試しください"}),
    "owners_unknown": (503, "the hub could not read which manager carries which machine; try again"),
}


def register(d):
    d.help(HELP)
    mode = os.environ.get("MOCK_ADD_COMPUTER", "") or ("1" if os.environ.get("MOCK_READINESS") else "")
    if not mode:
        return

    hub = d.hub
    unlisted = {}

    def push():
        for send, _ in list(hub.LIVE):
            try:
                send({"type": "machines", "machines": hub.out_machines()})
            except Exception:
                pass

    def listed(machine):
        hub.MACHINES.append(machine)
        if hub.MACHINES_KEEP is not None:
            hub.MACHINES_KEEP.add(machine["id"])

    def all_machines():
        return hub.MACHINES + list(unlisted.values())

    def manager_online(mid):
        return next((x for x in hub.MANAGERS["list"] if x["id"] == mid), {}).get("online", False)

    d.feature("machine_trust", "machines_add")

    if mode == "seed":
        listed({"id": "office", "name": "办公室的台式机", "kind": "link", "icon": "desktop", "online": False,
                "trust": "pending", "error_code": "never_connected", "error": PENDING_TEXT})
        for m in hub.MACHINES:
            if m["id"] == "studio":
                m.update(kind="link", online=False, error_code="link_offline", error="link closed: failed to get reader: EOF")

    def join_machine(mid, os_name):
        m = next((x for x in hub.MACHINES if x["id"] == mid), None)
        if m is None or m.get("online") or m.get("trust") != "pending":
            return
        m.update(
            online=True,
            os={"mac": "darwin", "windows": "windows"}.get(os_name, "linux"),
            hostname=m["name"],
            arch="arm64" if os_name == "mac" else "amd64",
            last_seen=hub.ago(),
            herdr_version="0.9.5",
            claude_version="2.1.320",
        )
        m.pop("error_code", None)
        push()

    def pair_codes(handler, req):
        data = req.json() or {}
        add, again = data.get("add"), data.get("machine")
        if not add and not again:
            return False  # app pairing codes remain handled by mock_hub.py
        code = os.environ.get("MOCK_ADD_COMPUTER_ERROR", "")
        if add and code:
            if code in MANAGER_ERRORS:
                status, text = MANAGER_ERRORS[code]
                if isinstance(text, dict):
                    text = text[hub.cron_lang(handler.headers.get("Accept-Language"))]
            else:
                status, text = ERRORS.get(code, (409, code))
            reply = {"error": text, "code": code}
            if code == "tls_required":
                reply["action"] = "enable_tls"
            handler.send_json(reply, status)
            return True
        added = False
        owner = ""
        if add and hub._stamps() and os.environ.get("MOCK_ADD_COMPUTER_NO_MANAGER") != "1":
            owner = str(add.get("manager") or "").strip()
            target = next((x for x in hub.MANAGERS["list"] if x["id"] == owner), None)
            if owner and target is None:
                handler.send_json({"error": "没有这个助手", "code": "no_manager"}, 404)
                return True
            if target is not None and target.get("installing"):
                handler.send_json({"error": "这个助手还没装好，装好后再添加电脑", "code": "installing"}, 409)
                return True
        if add:
            name = str(add.get("name") or "").strip()
            if not name or len(name) > 40:
                handler.send_json({"error": "名字不能为空，最多 40 个字", "code": "invalid_name"}, 400)
                return True
            m = next((x for x in all_machines() if x.get("name") == name and x.get("trust") == "pending" and not x.get("online")), None)
            if m is None and sum(1 for x in all_machines() if x.get("trust") == "pending") >= 3:
                handler.send_json({"error": "已经加了 3 台电脑还没处理完（有的可能还没连上来过）。删掉用不上的，再添加新的",
                                   "code": "too_many_pending"}, 429)
                return True
            if m is None:
                base = re.sub(r"[^a-z0-9]+", "-", name.lower()).strip("-") or add.get("os") or "computer"
                mid, n = base, 2
                while any(x["id"] == mid for x in all_machines()):
                    mid, n = "%s-%d" % (base, n), n + 1
                m = {"id": mid, "name": name, "kind": "link", "icon": add.get("icon") or "laptop", "online": False,
                     "trust": "pending", "error_code": "never_connected", "error": PENDING_TEXT}
                added = True
            if owner == "assistant":
                hub.MANAGED_MACHINES.pop(m["id"], None)
            elif owner:
                hub.MANAGED_MACHINES[m["id"]] = owner
            if not any(x is m for x in hub.MACHINES):
                if manager_online(hub.machine_manager(m["id"])):
                    unlisted.pop(m["id"], None)
                    listed(m)
                else:
                    unlisted[m["id"]] = m
            os_name = add.get("os") or "mac"
        else:
            m = next((x for x in all_machines() if x["id"] == again), None)
            if m is None:
                handler.send_json({"error": "没有这台电脑", "code": "not_found"}, 404)
                return True
            if m.get("trust") != "pending":
                handler.send_json({"error": "这台电脑已经确认过了", "code": "not_pending"}, 409)
                return True
            os_name = "mac"
        tok = "jp_mock%d" % (len(hub.TOKENS) + 1)
        expires = datetime.now(timezone.utc) + timedelta(seconds=int(os.environ.get("MOCK_PAIR_SECONDS") or 600))
        pair = "persona://link?url=https%3A%2F%2Fhub.example.com&token=" + tok + "&machine=" + m["id"]
        reply = {
            "token": tok,
            "expires_at": expires.isoformat().replace("+00:00", "Z"),
            "url": "https://hub.example.com",
            "machine": m["id"],
            "name": m["name"],
            "trust": "pending",
            "pair_url": pair,
            "command": "persona-link pair '%s'" % pair,
        }
        if added:
            reply["added"] = True
        if hub._stamps() and os.environ.get("MOCK_ADD_COMPUTER_NO_MANAGER") != "1":
            reply["manager"] = hub.machine_manager(m["id"])
        if not os.environ.get("MOCK_ADD_COMPUTER_NO_SITE"):
            reply["install"] = {"linux": "curl -fsSL https://example.com/install.sh | sh -s -- --node --pair '%s'" % pair}
        push()
        join = float(os.environ.get("MOCK_ADD_COMPUTER_JOIN") or 8)
        if join > 0 and manager_online(hub.machine_manager(m["id"])):
            threading.Timer(join, join_machine, (m["id"], os_name)).start()
        handler.send_json(reply)
        return True

    def confirm_or_reject(handler, req):
        mid, action = req.match["id"], req.match["action"]
        m = next((x for x in all_machines() if x["id"] == mid), None)
        if m is None:
            handler.send_json({"error": "没有这台电脑", "code": "not_found"}, 404)
            return True
        if action == "confirm":
            m.pop("trust", None)
            if m.get("error") == PENDING_TEXT:
                m.pop("error", None)
        elif m.get("trust") != "pending":
            handler.send_json({"error": "这台电脑已经确认过了", "code": "not_pending"}, 409)
            return True
        elif unlisted.pop(m["id"], None) is None:
            hub.MACHINES.remove(m)
        push()
        handler.send_json({"ok": True})
        return True

    d.route("POST", r"/api/v1/auth/pair-codes", pair_codes)
    d.route("POST", r"/api/v1/machines/(?P<id>[^/]+)/(?P<action>confirm|reject)", confirm_or_reject)
