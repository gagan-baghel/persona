"""Feishu chat page, topic group, and Moments mock fixtures (MOCK_LARK, MOCK_LARK_TOPIC, MOCK_LARK_RICH)."""
import copy
import hashlib
import os
import struct
import time
import zlib

HELP = "MOCK_LARK=1  Feishu chat page and Moments fixtures (MOCK_LARK_TOPIC / MOCK_LARK_RICH / MOCK_LARK_UNREAD / MOCK_LARK_LIST)"
EMOJI_KEYS = ["THUMBSUP", "OK", "DONE", "HEART", "SMILE", "LAUGH", "SURPRISED", "CLAP", "FIRE", "PARTY", "THINKING", "MUSCLE", "SOB", "WAVE"]
EMOJI_LABELS = ["赞", "OK", "完成", "爱心", "微笑", "大笑", "惊讶", "鼓掌", "火", "庆祝", "思考", "加油", "流泪", "再见"]
USERS = {"韩梅梅": "u_hmm", "李雷": "u_ll", "Tom": "u_tom", "我": "u_me", "构建机器人": "u_bot"}
MOMENTS_LINK = "https://applink.example.com/client/moments/detail?postId=7000000000000000001"


def png(w, h, rgb, rgb2=None):
    """Build a synthetic PNG: a flat color, or a vertical gradient to rgb2."""
    raw = bytearray()
    for y in range(h):
        raw.append(0)
        t = y / max(h - 1, 1)
        c = rgb if rgb2 is None else tuple(int(a + (b - a) * t) for a, b in zip(rgb, rgb2))
        raw.extend(bytes(c) * w)

    def chunk(tag, data):
        return struct.pack(">I", len(data)) + tag + data + struct.pack(">I", zlib.crc32(tag + data) & 0xFFFFFFFF)

    return (
        b"\x89PNG\r\n\x1a\n"
        + chunk(b"IHDR", struct.pack(">IIBBBBB", w, h, 8, 2, 0, 0, 0))
        + chunk(b"IDAT", zlib.compress(bytes(raw), 9))
        + chunk(b"IEND", b"")
    )


def media_bytes(key):
    """Synthetic image bytes for /api/v1/lark/media/<key> (emojis, avatars, pictures)."""
    h = int(hashlib.md5(key.encode()).hexdigest()[:6], 16)
    rgb = ((h >> 16) & 0xFF, (h >> 8) & 0xFF, h & 0xFF)
    if key.startswith("emoji-"):
        return png(48, 48, rgb)
    if key.startswith("avatar-"):
        return png(96, 96, rgb)
    if key.startswith("wide-"):
        return png(320, 180, rgb, (40, 40, 60))
    if key.startswith("tall-"):
        return png(180, 320, rgb, (250, 250, 250))
    if key.startswith("sticker-"):
        return png(160, 120, rgb)
    return png(240, 240, rgb, (255, 255, 255))


def push_feed(live, feed):
    """Broadcast a Lark realtime feed event to every open WebSocket."""
    for send, _ in list(live):
        try:
            send({"type": "lark", "feed_ids": [feed]})
        except Exception:
            pass


def _t(text, **meta):
    return {"kind": "text", "text": text, **({"metadata": meta} if meta else {})}


def _blk(*chain):
    return [{"id": i, "type": t, **({"listType": 0, "start": 1} if t.endswith("-list") else {})} for i, t in chain]


def _md(text, **style):
    return {"tag": "markdown", "children": [{"tag": "plain_text", "text": text, **({"style": style} if style else {})}]}


def _col(label, value, color=None):
    return {
        "tag": "column",
        "style": {"weight": 1, "backgroundStyle": "grey"},
        "children": [
            _md(label, textColor="grey-600"),
            _md(value, textAttributes=["bold"], textSize="large", **({"textColor": color} if color else {})),
        ],
    }


def _build_cards(later):
    card = {
        "kind": "card",
        "text": "发布检查",
        "metadata": {
            "theme": "green",
            "header": {
                "tag": "card_header",
                "children": [
                    {"tag": "standard_icon", "token": "succeed_filled"},
                    {"tag": "plain_text", "text": "v2.3 发布检查通过"},
                    {"tag": "text_tag", "text": "已通过", "style": {"color": "green"}},
                    {"tag": "plain_text", "text": "构建 #1842 · 用时 6 分 12 秒"},
                ],
            },
            "body": {
                "tag": "body",
                "children": [
                    {
                        "tag": "markdown",
                        "children": [
                            {"tag": "plain_text", "text": "所有检查都过了，<font color='green'>可以发布</font>。详情见 "},
                            {"tag": "link", "url": "https://example.com/builds/1842", "text": "构建记录"},
                        ],
                    },
                    {
                        "tag": "column_set",
                        "style": {"flexMode": "none", "horizontalSpacingValue": 8},
                        "children": [_col("单元测试", "1,204 / 1,204"), _col("覆盖率", "82.4%", "green"), _col("包大小", "+0.3 MB", "orange")],
                    },
                    {"tag": "hr"},
                    {
                        "tag": "collapsible_panel",
                        "expanded": False,
                        "header": _md("变更（3）"),
                        "children": [
                            {
                                "tag": "list",
                                "items": [
                                    {"type": "ul", "level": 0, "children": [{"tag": "plain_text", "text": "天气卡片支持深色模式"}]},
                                    {"type": "ul", "level": 0, "children": [{"tag": "plain_text", "text": "修复定位权限弹窗重复出现"}]},
                                    {"type": "ul", "level": 1, "children": [{"tag": "code_span", "text": "LocationManager"}, {"tag": "plain_text", "text": " 只请求一次"}]},
                                ],
                            }
                        ],
                    },
                    {
                        "tag": "action",
                        "children": [
                            {"tag": "button", "style": {"type": "primary"}, "actionId": "approve", "actionMethod": 2, "children": [{"tag": "plain_text", "text": "批准发布"}]},
                            {"tag": "button", "style": {"type": "default"}, "url": "https://example.com/builds/1842", "children": [{"tag": "plain_text", "text": "查看详情"}]},
                            {"tag": "button", "style": {"type": "text"}, "actionId": "refresh", "actionMethod": 2, "tooltip": "刷新", "children": [{"tag": "standard_icon", "token": "refresh_outlined"}]},
                            {"tag": "overflow", "options": [{"text": "重新构建", "actionId": "rebuild", "actionMethod": 2}, {"text": "打开流水线", "url": "https://example.com/pipeline"}]},
                        ],
                    },
                    {"tag": "note", "children": [{"tag": "standard_icon", "token": "time_outlined"}, {"tag": "plain_text", "text": "由构建机器人发送"}]},
                ],
            },
        },
    }
    table_card = {
        "kind": "card",
        "text": "本周值班",
        "metadata": {
            "theme": "blue",
            "title": "本周值班",
            "body": {
                "tag": "body",
                "children": [
                    {
                        "tag": "table",
                        "children": [
                            {"tag": "markdown_table_row", "children": [{"tag": "markdown_table_header", "text": "日期"}, {"tag": "markdown_table_header", "text": "值班"}, {"tag": "markdown_table_header", "text": "备份"}]},
                            {"tag": "markdown_table_row", "children": [{"tag": "markdown_table_cell", "text": "周一"}, {"tag": "markdown_table_cell", "text": "李雷"}, {"tag": "markdown_table_cell", "text": "Tom"}]},
                            {"tag": "markdown_table_row", "children": [{"tag": "markdown_table_cell", "text": "周二"}, {"tag": "markdown_table_cell", "text": "韩梅梅"}, {"tag": "markdown_table_cell", "text": "李雷"}]},
                        ],
                    },
                    {
                        "tag": "chart",
                        "chart": {
                            "type": "bar",
                            "title": {"text": "告警数"},
                            "xField": "d",
                            "yField": "n",
                            "data": {"values": [{"d": "周一", "n": 4}, {"d": "周二", "n": 7}, {"d": "周三", "n": 2}, {"d": "周四", "n": 5}]},
                        },
                    },
                ],
            },
        },
    }
    meeting = {
        "kind": "card",
        "text": "视频会议",
        "metadata": {
            "variant": "video-chat",
            "title": "设计评审",
            "eyebrow": "视频会议",
            "status": "进行中",
            "fields": [{"label": "时间", "value": later(minutes=30)}, {"label": "发起人", "value": "李雷"}],
            "actions": [{"type": "copyMeetingNumber", "value": "123 456 789"}],
        },
    }
    return card, table_card, meeting


def _apply_topic_and_rich(hub, card):
    if os.environ.get("MOCK_LARK_TOPIC"):
        def _topic(pos, who, text, mins, replies=(), **kw):
            m = hub._lm(str(pos), who, text, mine=who == "我", mins=mins)
            m.update(thread_id="omt-%d" % pos, reply_count=len(replies), thread_reply_count=len(replies), **kw)
            if who == "发布机器人":
                m.update(sender_id="bot-release", sender_type="bot")
            thread = [copy.deepcopy(m)]
            for i, (by, said) in enumerate(replies, 1):
                r = hub._lm("%d%02d" % (pos, i), by, said, mine=by == "我", mins=mins - 4 * i)
                r["id"] = "m%d-r%d" % (pos, i)
                thread.append(r)
            hub.LARK_THREADS[m["id"]] = thread
            return m

        def _topic_card(title, theme, children, tag=None):
            head = [{"tag": "plain_text", "text": title}] + ([{"tag": "text_tag", "text": tag, "style": {"color": theme}}] if tag else [])
            return [{"kind": "card", "text": title, "metadata": {"theme": theme, "header": {"tag": "card_header", "children": head},
                                                                 "body": {"tag": "body", "children": children}}}]

        notes = [
            "深色模式下的图表配色重新调过", "相册选图支持一次选 20 张", "搜索结果按最近使用排序", "设置页加了清理缓存",
            "通知可以按会话静音", "离线时草稿不再丢失", "首页加载快了约 30%", "修复横屏时键盘挡住输入框", "修复偶发的登录过期提示",
            "修复部分机型上视频没有声音", "修复日历同步重复的问题", "小组件支持锁屏", "长按消息可以引用回复",
            "表格支持左右滑动", "文件预览支持搜索", "更新了隐私说明", "图片查看支持双指缩放", "聊天记录可以按日期跳转",
            "消息支持定时发送", "群公告支持富文本", "修复弱网下图片重复上传", "修复切换账号后角标不清零",
            "修复深色模式下二维码看不清", "安装包小了 8 MB",
        ]
        hub.LARK_MESSAGES["f4"] = [
            _topic(397, "Tom", "周四上架，商店审核预计一天", mins=29 * 60, edited=True, edit_history=[
                {"edited_at": "2026-01-01T10:00:00Z", "text": "周三上架", "parts": [{"kind": "text", "text": "周三上架"}]}],
                   replies=[("Mia", "收到"), ("小周", "已留存的回复原文：我周三请假")]),
            _topic(398, "阿杰", "已留存的话题原文：周会改到周五下午", mins=28 * 60, recalled=True, retained=True,
                   parts=[{"kind": "text", "text": "已留存的话题原文：周会改到周五下午"}],
                   reactions=[{"key": "THUMBSUP", "count": 2, "users": ["Tom", "Mia"]}], replies=[("Tom", "周五下午可以")]),
            _topic(399, "小周", "不能展示的话题原文", mins=27 * 60, recalled=True, retained=False),
            _topic(400, "老王", "下周三的版本冻结时间定了吗？我这边还有两个需求在提测", mins=26 * 60,
                   replies=[("Tom", "周二晚上 8 点冻结，之后只收修复"), ("老王", "好，我让他们周二中午前提完")]),
            _topic(401, "发布机器人", "v2.4 构建通过", mins=180, type="CARD", parts=_topic_card("v2.4 构建通过", "green", [
                _md("所有检查都过了，可以开始灰度。"), {"tag": "note", "children": [{"tag": "plain_text", "text": "由发布机器人发送"}]}],
                tag="已通过")),
            _topic(402, "发布机器人", "v2.4 发版说明", mins=178, type="CARD", parts=_topic_card("v2.4 发版说明", "blue", [
                _md("本次更新 %d 项，预计周四上架。" % len(notes)),
                {"tag": "list", "items": [{"type": "ul", "level": 0, "children": [{"tag": "plain_text", "text": n}]} for n in notes]},
                {"tag": "hr"},
                {"tag": "column_set", "style": {"flexMode": "none", "horizontalSpacingValue": 8}, "children": [
                    _col("新功能", "15"), _col("修复", "7", "green"), _col("其他", "2")]},
                {"tag": "note", "children": [{"tag": "plain_text", "text": "由发布机器人发送"}]}]),
                   replies=[("Mia", "第 3 条的截图能补一下吗"), ("阿杰", "补了，在说明文档第二页"), ("小周", "安卓那边同步发吗"),
                            ("Tom", "安卓晚一天，等商店审核"), ("Mia", "收到"), ("老王", "灰度名单我今晚发出来")]),
            _topic(403, "发布机器人", "灰度 10% 已开始", mins=176, type="CARD", parts=_topic_card("灰度 10% 已开始", "orange", [
                {"tag": "column_set", "style": {"flexMode": "none", "horizontalSpacingValue": 8}, "children": [
                    _col("崩溃率", "0.02%", "green"), _col("活跃", "1.2 万"), _col("反馈", "3", "orange")]}]),
                   replies=[("Tom", "我盯着崩溃率，有异常在这里说")]),
            _topic(404, "我", "今晚 10 点开到 50%，大家留意一下反馈", mins=60),
            _topic(405, "Mia", "回归用例表在这里，有补充直接改：回归用例表", mins=30, type="POST", parts=[
                _t("回归用例表在这里，有补充直接改："), {"kind": "link", "text": "回归用例表", "url": "https://example.com/sheets/regression"}]),
        ]
        gone = hub.LARK_THREADS["m397"][2]
        gone.update(recalled=True, retained=True, parts=[{"kind": "text", "text": gone["text"]}])
        for m in hub.LARK_MESSAGES["f4"] + [r for t in hub.LARK_THREADS.values() for r in t if r["id"].startswith(("m39", "m40"))]:
            if m["sender_name"] == "Tom":
                m["sender_avatar"] = "/api/v1/lark/media/avatar-tom"
        hub.LARK_TOPIC_FEEDS.add("f4")
        hub.LARK_MEMBER_COUNT["f4"] = 7
        hub.LARK_CHATS.append({
            "id": "f4", "is_mine": False, "name": "版本发布", "is_group": True, "is_topic": True, "unread": 1,
            "at_me": False, "muted": False, "preview": "回归用例表在这里，有补充直接改", "preview_sender": "Mia",
            "read_position": "404", "updated_at": hub.ago(minutes=30),
        })
        hub.INBOX.append({
            "id": "lark:f4:405", "source": "lark", "kind": "group", "account": "lark", "account_name": "飞书", "title": "版本发布",
            "sender": "Mia", "preview": "回归用例表在这里，有补充直接改", "count": 1, "started_at": hub.ago(hours=3),
            "updated_at": hub.ago(minutes=30), "tier": "fyi", "summary": "Mia 发了回归用例表", "read": False,
            "lark": {"feed_id": "f4", "is_group": True, "is_topic": True, "start_position": "405", "read_position": "404"},
        })

    if os.environ.get("MOCK_LARK_RICH"):
        for i, m in enumerate(m for m in hub.LARK_MESSAGES["f3"] if int(m["position"]) < 300 and not m.get("is_mine")):
            if i % 9 == 0:
                m.update(type="CARD", text="v2.3 发布检查通过", sender_id="bot-build", sender_name="构建机器人", sender_type="bot",
                         parts=[copy.deepcopy(card)])
            elif i % 9 == 3:
                m.update(type="IMAGE", text="[图片]", parts=[{"kind": "image", "url": "/api/v1/lark/media/trail-photo",
                                                           "metadata": {"width": 480, "height": 320}}])
            elif i % 9 == 6:
                m.update(type="POST", parts=[
                    {"kind": "text", "text": "这周的安排", "metadata": {"blocks": _blk(("h", "heading-2"))}},
                    {"kind": "text", "text": "周六爬北坡", "metadata": {"blocks": _blk(("l", "ordered-list"), ("i1", "list-item"))}},
                    {"kind": "text", "text": "周日休息", "metadata": {"blocks": _blk(("l", "ordered-list"), ("i2", "list-item"))}},
                    {"kind": "text", "text": "装备清单见上面", "metadata": {"marks": ["italic"], "blocks": _blk(("q", "quote"))}}])


def register(d):
    d.help(HELP)
    hub = d.hub
    card, table_card, meeting = _build_cards(hub.later)
    _apply_topic_and_rich(hub, card)

    if not os.environ.get("MOCK_LARK"):
        return

    log = {"sent": [], "reads": [], "reactions": [], "actions": []}

    def msg(feed, pos, sender, text, minutes, parts=None, mine=False, kind="TEXT", **kw):
        sid = USERS.get(sender, "u_x")
        m = {
            "id": "lm_%s_%d" % (feed, pos), "position": str(pos), "sender_id": sid, "sender_name": sender,
            "sender_avatar": "/api/v1/lark/media/avatar-" + sid, "sender_type": "bot" if sid == "u_bot" else "user",
            "is_mine": mine, "type": kind, "text": text, "created_at": hub.ago(minutes=minutes), "recalled": False,
            "reply_count": 0, "parts": parts if parts is not None else [{"kind": "text", "text": text}],
        }
        m.update(kw)
        return m

    forward = {
        "kind": "card",
        "text": "聊天记录",
        "metadata": {
            "variant": "merge-forward",
            "title": "李雷和韩梅梅的聊天记录",
            "messageCount": 3,
            "previews": [{"senderName": "李雷", "text": "图标的圆角再小一点"}, {"senderName": "韩梅梅", "text": "**好的**，下午给你新版"}],
            "messages": [
                {"id": "fw1", "senderName": "李雷", "senderAvatarUrl": "/api/media/avatar-u_ll", "createdAt": hub.ago(days=1),
                 "parts": [{"kind": "text", "text": "图标的圆角再小一点"}]},
                {"id": "fw2", "senderName": "韩梅梅", "senderAvatarUrl": "/api/media/avatar-u_hmm", "createdAt": hub.ago(days=1),
                 "parts": [{"kind": "text", "text": "好的，下午给你新版"}, {"kind": "emotion", "refId": "OK", "text": "[OK]"}]},
                {"id": "fw3", "senderName": "李雷", "createdAt": hub.ago(days=1),
                 "parts": [{"kind": "image", "url": "/api/v1/lark/media/img-fw3", "metadata": {"width": 400, "height": 400}}]},
            ],
        },
    }

    messages = {
        "f1": [
            msg("f1", 90, "韩梅梅", "早，周五的发布还按计划吗？", 300),
            msg("f1", 91, "我", "按计划，今天把最后两个问题合进去", 290, mine=True),
            msg("f1", 92, "韩梅梅", "好的", 289, reactions=[{"key": "THUMBSUP", "count": 1, "mine": True, "users": ["我"]}]),
            msg("f1", 93, "韩梅梅", "[文件]", 120, kind="FILE", parts=[{"kind": "file", "text": "发布计划.pdf", "url": "/api/v1/lark/media/file-plan",
                                                                    "metadata": {"size": "245760", "extension": "pdf"}}]),
            msg("f1", 94, "韩梅梅", "[语音]", 60, kind="MEDIA",
                parts=[{"kind": "media", "url": "/api/v1/lark/media/voice-1", "metadata": {"mime": "audio/opus", "duration": 9000}}]),
            msg("f1", 95, "韩梅梅", "[公司圈]", 40, parts=[{"kind": "link", "text": "公司圈动态", "url": MOMENTS_LINK}]),
            msg("f1", 100, "韩梅梅", "周五的发布能赶上吗？下午我要和客户确认时间", 20,
                reply_to={"id": "lm_f1_91", "sender_name": "我", "text": "按计划，今天把最后两个问题合进去"}),
            msg("f1", 101, "韩梅梅", "顺便看一下这个", 18, parts=[_t("顺便看一下 "), {"kind": "docs", "text": "客户沟通记录", "url": "https://example.com/docx/abc"},
                                                              _t(" 和 "), {"kind": "link", "text": "这篇文章", "url": "https://example.com/blog/1"}]),
        ],
        "f2": [
            msg("f2", 180, "李雷", "新版图标的方向", 400, kind="POST", parts=[
                {"kind": "text", "text": "新版图标的方向", "metadata": {"blocks": _blk(("h", "heading-2"))}},
                {"kind": "text", "text": "保留现在的配色", "metadata": {"blocks": _blk(("l", "ordered-list"), ("i1", "list-item"))}},
                {"kind": "text", "text": "深色模式单独出一套", "metadata": {"blocks": _blk(("l", "ordered-list"), ("l2", "unordered-list"), ("i3", "list-item"))}},
                {"kind": "text", "text": "圆角统一成 ", "metadata": {"blocks": _blk(("l", "ordered-list"), ("i2", "list-item"))}},
                {"kind": "text", "text": "22pt", "metadata": {"inlineCode": True, "blocks": _blk(("l", "ordered-list"), ("i2", "list-item"))}},
                {"kind": "text", "text": "细节以设计稿为准", "metadata": {"marks": ["italic"], "blocks": _blk(("q", "quote"))}}]),
            msg("f2", 181, "韩梅梅", "收到 [OK] 我先出一版", 398, parts=[_t("收到 "), {"kind": "emotion", "refId": "OK", "text": "[OK]"}, _t(" 我先出一版")],
                reactions=[{"key": "OK", "count": 2, "mine": False, "users": ["李雷", "Tom"]}]),
            msg("f2", 182, "韩梅梅", "[图片]", 395, kind="IMAGE", parts=[{"kind": "image", "url": "/api/v1/lark/media/wide-icon1", "metadata": {"width": 1280, "height": 720}}]),
            msg("f2", 183, "韩梅梅", "[图片]", 395, kind="IMAGE", parts=[{"kind": "image", "url": "/api/v1/lark/media/tall-icon2", "metadata": {"width": 720, "height": 1280}}]),
            msg("f2", 184, "", "韩梅梅 把群名改成了「设计评审」", 300, kind="SYSTEM", parts=[{"kind": "text", "text": "韩梅梅 把群名改成了「设计评审」",
                 "metadata": {"system": True, "systemTemplate": "{from_user} 把群名改成了「设计评审」", "systemHolders": [{"key": "from_user", "text": "韩梅梅"}]}}]),
            msg("f2", 185, "构建机器人", "v2.3 发布检查通过", 200, kind="CARD", parts=[card]),
            msg("f2", 186, "Tom", "这段配置有问题吗", 190, kind="POST", parts=[_t("这段配置有问题吗"),
                 {"kind": "code", "text": "# 发布配置\nversion: \"2.3.0\"\nchannels: [beta, stable]\nretry: 3", "metadata": {"language": "yaml"}}]),
            msg("f2", 187, "李雷", "没问题", 188, thread_reply_count=2, reply_count=2),
            msg("f2", 188, "构建机器人", "本周值班", 150, kind="CARD", parts=[table_card]),
            msg("f2", 189, "李雷", "[聊天记录]", 140, kind="MERGE_FORWARD", parts=[forward]),
            msg("f2", 190, "Tom", "[贴纸]", 130, kind="STICKER", parts=[{"kind": "emotion", "url": "/api/v1/lark/media/sticker-cat", "text": "贴纸"}]),
            msg("f2", 191, "我", "我去看看", 125, mine=True, edited=True),
            msg("f2", 192, "韩梅梅", "[视频]", 120, kind="MEDIA", parts=[{"kind": "media", "url": "/api/v1/lark/media/video-demo", "text": "演示.mp4",
                 "metadata": {"mime": "video/mp4", "duration": 19000, "posterUrl": "/api/v1/lark/media/wide-poster", "posterWidth": 1280, "posterHeight": 720}}]),
            msg("f2", 193, "李雷", "[视频会议]", 100, kind="CARD", parts=[meeting]),
            msg("f2", 194, "Tom", "", 95, recalled=True, parts=[]),
            msg("f2", 200, "李雷", "@韩梅梅 新版图标放在这里了 设计稿", 60, kind="POST", parts=[{"kind": "at", "text": "@韩梅梅", "refId": "u_hmm"},
                 _t(" 新版图标放在这里了 "), {"kind": "link", "text": "设计稿", "url": "https://example.com/design/icons"}]),
            msg("f2", 201, "李雷", "这次改了配色，联调好了", 59, parts=[_t("这次改了配色，联调好了", lingo=[{"start": 9, "end": 11}])]),
            msg("f2", 202, "李雷", "@我 下午评审前看一眼？", 55, at_me=True, parts=[{"kind": "at", "text": "@我", "refId": "u_me"}, _t(" 下午评审前看一眼？")]),
            msg("f2", 203, "韩梅梅", "我也看看", 50, reply_to={"id": "lm_f2_200", "sender_name": "李雷", "text": "新版图标放在这里了"}),
        ],
        "f3": [msg("f3", 290 + i, ["Tom", "李雷", "韩梅梅"][i % 3], t, 600 - i * 30) for i, t in enumerate(
            ["这周六去爬山吗", "去！", "几点集合", "早上 8 点？", "可以", "地铁站见", "记得带水", "我带零食", "天气预报说晴", "那就定了"])]
        + [msg("f3", 300, "Tom", "周六早上 8 点地铁站集合，记得带水", 30)],
    }
    threads = {"lm_f2_187": [msg("f2", 1871, "Tom", "那我直接合了", 185), msg("f2", 1872, "李雷", "合吧", 184)]}
    convs = [
        {"id": "f1", "name": "韩梅梅", "avatar": "/api/v1/lark/media/avatar-u_hmm", "is_group": False, "unread": 2, "preview": "顺便看一下这个",
         "updated_at": hub.ago(minutes=18), "read_position": "99", "at_me": False, "muted": False, "is_mine": False},
        {"id": "f2", "name": "设计评审", "is_group": True, "unread": 4, "at_me": True, "preview": "我也看看", "updated_at": hub.ago(minutes=50),
         "read_position": "199", "mention_position": "202", "muted": False, "is_mine": False},
        {"id": "f3", "name": "周末徒步群", "is_group": True, "unread": 1, "preview": "周六早上 8 点地铁站集合", "updated_at": hub.ago(minutes=30),
         "read_position": "299", "at_me": False, "muted": False, "is_mine": False},
    ]

    def page_of(feed, q):
        msgs = sorted(messages.get(feed, []), key=lambda m: int(m["position"]))
        limit = int((q.get("limit") or ["40"])[0] or 40)
        before, after, around = [(q.get(k) or [""])[0] for k in ("before", "after", "around")]
        if before:
            page = [m for m in msgs if int(m["position"]) < int(before)][-limit:]
        elif after:
            page = [m for m in msgs if int(m["position"]) > int(after)][:limit]
        elif around:
            a = int(around)
            lo = [m for m in msgs if int(m["position"]) < a][-(limit // 2):]
            page = lo + [m for m in msgs if int(m["position"]) >= a][:limit - len(lo)]
        else:
            page = msgs[-limit:]
        first = int(page[0]["position"]) if page else 0
        last = int(page[-1]["position"]) if page else 0
        return {"messages": page, "has_older": any(int(m["position"]) < first for m in msgs),
                "has_newer": any(int(m["position"]) > last for m in msgs),
                "older_cursor": page[0]["position"] if page else None, "newer_cursor": page[-1]["position"] if page else None}

    def find_msg(mid):
        for ms in list(messages.values()) + list(threads.values()):
            for m in ms:
                if m["id"] == mid:
                    return m
        return None

    def convs_with_topic():
        rows = list(convs)
        have = {c["id"] for c in rows}
        rows += [c for c in hub.LARK_CHATS if c["id"] not in have]
        return rows

    def thread_of(mid, q):
        thread = hub.LARK_THREADS.get(mid)
        if thread and thread[0].get("thread_id"):
            page = hub.lark_window(thread[1:], q)
            return dict(page, messages=thread[:1] + page["messages"])
        if thread:
            return hub.lark_window(thread, q)
        root = find_msg(mid)
        return {"messages": ([root] if root else []) + threads.get(mid, []), "has_older": False}

    def get_route(h, req):
        p, q = req.path, req.query
        if os.environ.get("MOCK_LARK_UNREAD") and p in ("/api/v1/lark/conversations", "/api/v1/lark/pinned"):
            pages = max(1, min(16, int(os.environ.get("MOCK_LARK_UNREAD_PAGES", "1"))))
            rows = [dict(id="read-%03d" % n, name="Project archive %02d" % n, is_group=True, unread=0,
                         at_me=False, muted=False, preview="Notes are up to date.", is_mine=False,
                         updated_at="2026-01-02T12:00:00Z", pinned=n == 1) for n in range(1, pages * 60 + 1)]
            rows += [dict(id=feed, name=name, is_group=True, unread=count, marked_unread=marked,
                          at_me=False, muted=False, preview="A new update is waiting.", is_mine=False,
                          updated_at="2026-01-01T12:00:00Z", pinned=feed == "f1")
                     for feed, name, count, marked in [("f3", "Design review", 3, False),
                                                      ("f2", "Weekend plans", 0, True),
                                                      ("f1", "Release notes", 1, False)]]
            if p.endswith("pinned"):
                rows = [row for row in rows if row.get("pinned")]
            elif q.get("scope", ["chats"])[0] == "unread":
                rows = [row for row in rows if row["unread"] or row.get("marked_unread")]
            cursor, limit = int(q.get("cursor", ["0"])[0] or "0"), int(q.get("limit", ["60"])[0])
            if cursor:
                delay = max(0, min(3, float(os.environ.get("MOCK_LARK_UNREAD_PAGE_DELAY", "0"))))
                if delay:
                    print(f"lark-unread-page-start cursor={cursor}", flush=True)
                    time.sleep(delay)
            h.send_json({"conversations": rows[cursor:cursor + limit], "account_id": hub.LARK_ACCOUNT_ID,
                         "next_cursor": str(cursor + limit) if cursor + limit < len(rows) else ""})
            return True
        if p == "/mock/lark":
            h.send_json(log)
            return True
        if p.startswith("/api/v1/lark/media/"):
            key = p.rsplit("/", 1)[-1]
            if key.startswith("video-") or key.startswith("voice-"):
                h.send_json({"error": "no media in the fake hub"}, 404)
                return True
            data = b"%PDF-1.4\n% made-up file\n" if key.startswith("file-") else media_bytes(key)
            status, extra = 200, {}
            rng = h.headers.get("Range")
            if rng and rng.startswith("bytes="):
                a, _, b = rng[6:].partition("-")
                a = int(a or 0)
                b = min(int(b) if b else len(data) - 1, len(data) - 1)
                extra["Content-Range"] = "bytes %d-%d/%d" % (a, b, len(data))
                data, status = data[a:b + 1], 206
            h.send_response(status)
            h.send_header("Content-Type", "application/pdf" if key.startswith("file-") else "image/png")
            h.send_header("Content-Length", str(len(data)))
            h.send_header("Accept-Ranges", "bytes")
            for k, v in extra.items():
                h.send_header(k, v)
            h.end_headers()
            h.wfile.write(data)
            return True
        if p == "/api/v1/lark/conversations":
            if os.environ.get("MOCK_LARK_LIST"):
                rows = (convs_with_topic() if os.environ.get("MOCK_LARK_TOPIC") else convs) + [
                    dict(convs[-1], id="list-%03d" % n, name="Archive %03d" % n)
                    for n in range(min(2000, int(os.environ["MOCK_LARK_LIST"])))]
                cursor, limit = int(q.get("cursor", ["0"])[0] or "0"), int(q.get("limit", ["60"])[0])
                h.send_json({"conversations": rows[cursor:cursor + limit], "account_id": hub.LARK_ACCOUNT_ID,
                             "next_cursor": str(cursor + limit) if cursor + limit < len(rows) else ""})
                return True
            if os.environ.get("MOCK_LARK_TOPIC"):
                h.send_json({"conversations": convs_with_topic(), "next_cursor": "", "account_id": hub.LARK_ACCOUNT_ID})
                return True
            h.send_json({"conversations": convs, "next_cursor": ""})
            return True
        if p.startswith("/api/v1/lark/conversations/") and p.endswith("/messages"):
            feed = p.split("/")[5]
            if os.environ.get("MOCK_LARK_TOPIC") and feed in hub.LARK_TOPIC_FEEDS:
                page = hub.lark_window(hub.LARK_MESSAGES.get(feed, []), q)
                page["topic"] = True
                h.send_json(page)
                return True
            if os.environ.get("MOCK_LARK_RICH") and feed in hub.LARK_MESSAGES:
                h.send_json(hub.lark_window(hub.LARK_MESSAGES[feed], q))
                return True
            h.send_json(page_of(feed, q))
            return True
        if p.startswith("/api/v1/lark/messages/") and p.endswith("/thread"):
            mid = p.split("/")[5]
            if os.environ.get("MOCK_LARK_TOPIC"):
                h.send_json(thread_of(mid, q))
                return True
            root = find_msg(mid)
            h.send_json({"messages": ([root] if root else []) + threads.get(mid, []), "has_older": False})
            return True
        if p.startswith("/api/v1/lark/messages/") and p.endswith("/url-preview"):
            h.send_json({"title": "公司圈", "card": {"author": "Tom", "avatarUrl": "/api/v1/lark/media/avatar-u_tom", "subtitle": "工程效率",
                                                     "body": "周末徒步回来，顺手整理了一份新人上手清单，欢迎补充。", "footer": "12 赞 · 1 评论"}})
            return True
        if p.startswith("/api/v1/lark/moments/posts/") and "/mp1" not in p:
            if p.endswith("/comments"):
                h.send_json({"comments": [{"id": "c1", "userName": "李雷", "userId": "u_ll", "userAvatarUrl": "/api/v1/lark/media/avatar-u_ll",
                                           "content": {"segments": [{"kind": "text", "text": "很有用 "}, {"kind": "emoji", "key": "THUMBSUP", "text": "[赞]"}]},
                                           "createTime": time.time() * 1000 - 3600e3}]})
                return True
            h.send_json({"id": p.split("/")[-1], "userName": "Tom", "userId": "u_tom", "userAvatarUrl": "/api/v1/lark/media/avatar-u_tom",
                         "content": {"segments": [{"kind": "text", "text": "周末徒步回来，顺手整理了一份新人上手清单，欢迎补充。"},
                                                  {"kind": "emoji", "key": "SMILE", "text": "[微笑]"}]},
                         "images": [{"url": "/api/v1/lark/media/img-m%d" % i, "width": 600, "height": 600} for i in range(1, 4)],
                         "reactionGroups": [{"type": "THUMBSUP", "count": 12, "selfInvolved": True}],
                         "commentCount": 1, "createTime": time.time() * 1000 - 86400e3})
            return True
        if p.startswith("/api/v1/lark/users/"):
            uid = p.split("/")[-1]
            name = {v: k for k, v in USERS.items()}.get(uid, "同事")
            h.send_json({"displayName": name, "enName": {"u_hmm": "Meimei Han", "u_ll": "Lei Li"}.get(uid),
                         "avatarUrl": "/api/v1/lark/media/avatar-" + uid, "description": "做设计，也写一点代码",
                         "userType": "bot" if uid == "u_bot" else "user", "customStatus": {"title": "专注中"}, "timezone": "Europe/London",
                         "fields": [{"key": "B-DEPARTMENT", "value": "设计部"}, {"key": "B-LEADER", "value": "李雷", "url": "lark://client/profile?uid=u_ll"},
                                    {"key": "email", "label": "邮箱", "value": "me@example.com"}]})
            return True
        if p == "/api/v1/lark/reactions/quick":
            h.send_json({"keys": EMOJI_KEYS[:7]})
            return True
        if p == "/api/v1/lark/emojis":
            h.send_json({"emojis": {k.lower(): {"label": l, "url": "/api/v1/lark/media/emoji-" + k.lower()} for k, l in zip(EMOJI_KEYS, EMOJI_LABELS)},
                         "groups": [{"title": "默认表情", "keys": EMOJI_KEYS}]})
            return True
        return False

    def post_route(h, req):
        p, q = req.path, req.query
        if p == "/mock/lark/incoming":
            feed = (q.get("feed") or ["f1"])[0]
            msgs = messages.setdefault(feed, [])
            pos = max([int(m["position"]) for m in msgs] or [0]) + 1
            msgs.append(msg(feed, pos, "韩梅梅", (q.get("text") or ["新消息 %d" % pos])[0], 0))
            push_feed(hub.LIVE, feed)
            h.send_json({"ok": True, "position": str(pos)})
            return True
        if not p.startswith("/api/v1/lark/"):
            return False
        if p.startswith("/api/v1/lark/conversations/") and p.endswith("/messages"):
            b = req.json()
            feed = p.split("/")[5]
            log["sent"].append({"feed": feed, **b})
            msgs = messages.setdefault(feed, [])
            pos = max([int(m["position"]) for m in msgs] or [0]) + 1
            msgs.append(msg(feed, pos, "我", b.get("text", ""), 0, mine=True))
            push_feed(hub.LIVE, feed)
            h.send_json({"ok": True})
            return True
        if p.startswith("/api/v1/lark/conversations/") and p.endswith("/read"):
            log["reads"].append({"feed": p.split("/")[5], **req.json()})
            h.send_json({"ok": True})
            return True
        if p.startswith("/api/v1/lark/messages/") and p.endswith("/reactions"):
            b = req.json()
            mid = p.split("/")[5]
            log["reactions"].append({"message": mid, **b})
            m = find_msg(mid)
            if m is not None:
                rs = m.setdefault("reactions", [])
                r = next((x for x in rs if x["key"].lower() == b.get("key", "").lower()), None)
                if b.get("remove"):
                    if r and r.get("mine"):
                        r["count"] -= 1
                        r["mine"] = False
                        r["users"] = [u for u in r.get("users", []) if u != "我"]
                        if r["count"] <= 0:
                            rs.remove(r)
                elif r is None:
                    rs.append({"key": b.get("key"), "count": 1, "mine": True, "users": ["我"]})
                elif not r.get("mine"):
                    r["count"] += 1
                    r["mine"] = True
                    r.setdefault("users", []).append("我")
            h.send_json({"ok": True})
            return True
        if p.startswith("/api/v1/lark/conversations/") and p.endswith("/read-states"):
            b = req.json()
            feed = p.split("/")[5]
            members = {"f1": 2, "f2": 6, "f3": 4}.get(feed, 2)
            out = []
            for i, _m in enumerate(m for m in messages.get(feed, []) if m.get("is_mine") and m["id"] in (b.get("message_ids") or [])):
                read = members - 1 if feed == "f1" or i % 2 else 2
                out.append({"message_id": _m["id"], "read_count": read, "unread_count": members - 1 - read})
            h.send_json({"states": out})
            return True
        if p.startswith("/api/v1/lark/users/") and p.endswith("/chat"):
            uid = p.split("/")[5]
            feed = "f1" if uid == "u_hmm" else "dm-" + uid
            messages.setdefault(feed, [])
            h.send_json({"feed_id": feed})
            return True
        if "/card-actions/" in p:
            log["actions"].append({"message": p.split("/")[5], "action": p.split("/")[-1]})
            h.send_json({"ok": True})
            return True
        return False

    d.route("GET", r"(?:/mock/lark|/api/v1/lark/.*)", get_route)
    d.route("POST", r"(?:/mock/lark/incoming|/api/v1/lark/.*)", post_route)
