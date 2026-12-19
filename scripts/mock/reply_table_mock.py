"""A long reply with a four-column table in its middle (#21184), for the table's fitted columns and its height.

MOCK_REPLY_TABLE=1: Persona's conversation ends with a long Chinese reply whose table sits between paragraphs and
headings: about ten rows, a first column wider than the rest, and a last-column cell broken in two by `<br>`. On
an iPhone the table does not fit as it is, so its long columns share the width and wrap. =en: the same reply in
English. =wide: a table with too many columns to fit, which scrolls sideways to its last column. =long: an Agents chat
on the MacBook ("批次进度") whose answer is long enough to be drawn in parts, its 20-row table ending the first part.
=late: that chat answered with the table late in a long answer, on screen at its end. =ask: that chat with the question
only, for a preset to answer. /mock/say?preset=reply_table (reply_table_en, reply_table_long, reply_table_late,
reply_table_wide) streams a reply into the open conversation, as a reply arrives. Made-up content.
"""
import os

MODE = os.environ.get("MOCK_REPLY_TABLE", "")
HELP = ("MOCK_REPLY_TABLE=1|en|wide|long|late|ask  Persona's conversation ends with a long reply with a four-column table in its "
        "middle whose cells wrap on a phone (wide: one that scrolls; long, late: an Agents chat whose answer is drawn in parts); "
        "/mock/say?preset=reply_table streams it (#21184)")

QUESTION_ZH = "剩下的几批要跑多久？"
REPLY_ZH = """按现在的速度，剩下 9 批预计**明天下午 1–3 点**全部跑完，也就是再过 13–15 小时。前提是校对环节顺利；如果校对排队，会拖到明天晚上。

### 生成已经不是瓶颈

现在 9 批合计每小时生成约 52,000 段（最小的一批只有约 1,000）。在跑的各批生成大多再要 0.4–2 小时：

| 批次 | 并发 | 已生成 | 生成还要 |
| --- | --- | --- | --- |
| 第 3 部分 A-1042 | 128 | 6,120 / 14,800 | 约 0.8 小时 |
| 第 1 部分 A-1047 | 128 | 3,410 / 14,800 | 约 1.2 小时 |
| 第 2 部分 A-1049 | 128 | 3,388 / 14,800 | 约 1.1 小时 |
| 第 1 部分 B-1051 | 256 | 452 / 9,100 | 约 1.3 小时 |
| 第 2 部分 D-1053 | 256 | 641 / 4,400 | 约 0.5–1.5 小时<br>（后半部分较慢） |
| 第 1 部分 D-1044 | 128 | 1,230 / 4,400 | 约 2 小时 |
| 第 2 部分 B-1038 | 64 | 3,470 / 9,100 | 约 1.8 小时 |
| 第 1 部分 C、第 3 部分 C | 64 | 2,050 / 6,200 | 约 1.6 小时 |
| 第 2 部分 C-1036 | 64 | 1,980 / 6,200 | 约 1.7 小时 |
| 第 3 部分 B-1055 | 32 | 210 / 9,100 | 约 4 小时 |

### 校对决定完工时间

一批要等全部段落生成完才开始校对。到现在还没有一批在新设置下校对完，下面的耗时是按之前补跑时的实际情况推的：

- 每批校对约 1.5–2.5 小时，可以三批同时进行；
- 最后一批大约在明天中午开始校对；
- 校对完还要 20 分钟左右汇总。

### 能不能更快

把校对的并发从 3 提到 5，大约能提前 2 小时；再往上提收益很小，而且容易被限流。要我现在改吗？"""

QUESTION_EN = "How long will the remaining batches take?"
REPLY_EN = """At the current pace the remaining nine batches should all finish **tomorrow between 1 and 3 pm**, about 13–15 hours from now. That assumes the review step goes smoothly; if review queues up, it slips to tomorrow evening.

### Generation is no longer the bottleneck

The nine batches together now generate about 52,000 passages an hour (the smallest batch only about 1,000). Most running batches need another 0.4–2 hours:

| Batch | Workers | Generated | Time left |
| --- | --- | --- | --- |
| Part 3 batch A-1042 | 128 | 6,120 / 14,800 | about 0.8 h |
| Part 1 batch A-1047 | 128 | 3,410 / 14,800 | about 1.2 h |
| Part 2 batch A-1049 | 128 | 3,388 / 14,800 | about 1.1 h |
| Part 1 batch B-1051 | 256 | 452 / 9,100 | about 1.3 h |
| Part 2 batch D-1053 | 256 | 641 / 4,400 | about 0.5–1.5 h<br>(the second half is slower) |
| Part 1 batch D-1044 | 128 | 1,230 / 4,400 | about 2 h |
| Part 2 batch B-1038 | 64 | 3,470 / 9,100 | about 1.8 h |
| Part 1 C and part 3 C | 64 | 2,050 / 6,200 | about 1.6 h |
| Part 2 batch C-1036 | 64 | 1,980 / 6,200 | about 1.7 h |
| Part 3 batch B-1055 | 32 | 210 / 9,100 | about 4 h |

### Review decides when it is done

A batch is reviewed only once all its passages are generated. None has finished review under the new settings yet, so these times come from the earlier rerun:

- each batch takes about 1.5–2.5 hours to review, three at a time;
- the last batch should start review around noon tomorrow;
- after review, the summary takes about 20 minutes.

### Can it go faster

Raising review from 3 to 5 at a time would save about 2 hours; beyond that the gain is small and it is likely to be rate-limited. Shall I change it now?"""

QUESTION_WIDE = "把各批的情况列全一点"
REPLY_WIDE = """各批的完整情况：

| 批次 | 并发 | 已生成 | 总段数 | 生成还要 | 校对状态 | 校对还要 | 失败重试 | 备注 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| A-1042 | 128 | 6,120 | 14,800 | 约 0.8 小时 | 未开始 | 约 2 小时 | 3 | 第 3 部分 |
| A-1047 | 128 | 3,410 | 14,800 | 约 1.2 小时 | 未开始 | 约 2 小时 | 0 | 第 1 部分 |
| D-1053 | 256 | 641 | 4,400 | 约 0.5–1.5 小时 | 未开始 | 约 1.5 小时 | 12 | 后半部分较慢 |

最右边一列是备注，往左滑能看到。"""

# A reply long enough to be drawn in parts in an Agents chat (`AnswerParts`: 6,000 bytes or 80 lines), its 20-row table
# the last block of the first part, the heading after it the first of the second.
LONG_ROWS = """| 第 1 部分 A-1030 | 32 | 2,852 / 14,800 | 约 1.1 小时 |
| 第 2 部分 B-1033 | 64 | 3,434 / 9,100 | 约 1.8 小时 |
| 第 3 部分 C-1036 | 128 | 298 / 4,400 | 约 0.8 小时 |
| 第 1 部分 D-1039 | 256 | 2,394 / 6,200 | 约 0.8 小时 |
| 第 2 部分 A-1042 | 32 | 3,195 / 14,800 | 约 0.5–1.5 小时<br>（后半部分较慢） |
| 第 3 部分 B-1045 | 64 | 675 / 9,100 | 约 1.6 小时 |
| 第 1 部分 C-1048 | 128 | 639 / 4,400 | 约 0.8 小时 |
| 第 1 部分 C、第 3 部分 C | 256 | 552 / 6,200 | 约 1.3 小时 |
| 第 3 部分 A-1054 | 32 | 3,625 / 14,800 | 约 0.8 小时 |
| 第 1 部分 B-1057 | 64 | 2,171 / 9,100 | 约 0.8 小时 |
| 第 2 部分 C-1060 | 128 | 1,328 / 4,400 | 约 1.3 小时 |
| 第 3 部分 D-1063 | 256 | 442 / 6,200 | 约 2 小时 |
| 第 1 部分 A-1066 | 32 | 4,832 / 14,800 | 约 0.8 小时 |
| 第 2 部分 B-1069 | 64 | 2,028 / 9,100 | 约 1.8 小时 |
| 第 3 部分 C-1072 | 128 | 1,484 / 4,400 | 约 1.6 小时 |
| 第 1 部分 D-1075 | 256 | 453 / 6,200 | 约 1.6 小时 |
| 第 2 部分 A-1078 | 32 | 4,996 / 14,800 | 约 1.3 小时 |
| 第 3 部分 B-1081 | 64 | 606 / 9,100 | 约 1.1 小时 |
| 第 1 部分 C-1084 | 128 | 295 / 4,400 | 约 1.6 小时 |
| 第 2 部分 D-1087 | 256 | 745 / 6,200 | 约 1.2 小时 |"""
REPLY_LONG = ("按现在的速度，剩下 20 批预计**明天下午 1–3 点**全部跑完，也就是再过 13–15 小时。前提是校对环节顺利；"
              "如果校对排队，会拖到明天晚上。\n\n"
              "### 生成已经不是瓶颈\n\n"
              "现在各批合计每小时生成约 52,000 段（最小的一批只有约 1,000）。在跑的各批生成大多再要 0.4–2 小时：\n\n"
              "| 批次 | 并发 | 已生成 | 生成还要 |\n| --- | --- | --- | --- |\n" + LONG_ROWS + "\n\n"
              "### 校对决定完工时间\n\n"
              "一批要等全部段落生成完才开始校对。到现在还没有一批在新设置下校对完，下面的耗时是按之前补跑时的实际情况推的：\n\n"
              + "\n".join("- 第 %d 组：校对约 %s 小时，%s。" % (n, ["1.5", "2", "2.5"][n % 3], ["可以和前一组同时进行", "要等前一组校对完", "排在最后，明天中午开始"][n % 3])
                          for n in range(1, 31))
              + "\n\n### 能不能更快\n\n"
              + "\n\n".join("第 %d 个办法：把校对的并发从 %d 提到 %d，大约能提前 %d 小时；再往上提收益很小，而且容易被限流，"
                             "所以建议先改这一处，跑一轮看看效果，再决定要不要继续往上调。" % (n, 2 + n, 4 + n, 1 + n % 3) for n in range(1, 9))
              + "\n\n要我现在改吗？")
LONG_SESSION = "a1f3c2d4-0000-4000-8000-000000021184"
# The same table late in a long answer, so it is on screen at the answer's end: earlier paragraphs fill the first parts,
# the table ends the part it is in, and a short ending follows.
REPLY_LATE = ("\n\n".join("第 %d 段说明：这一批的生成速度比上一轮快了一些，主要是并发从 %d 提到了 %d；"
                            "失败重试的次数也少了，日志里没有再出现超时。" % (n, 32 * n, 64 * n) for n in range(1, 25))
              + "\n\n### 生成已经不是瓶颈\n\n在跑的各批生成大多再要 0.4–2 小时：\n\n"
              "| 批次 | 并发 | 已生成 | 生成还要 |\n| --- | --- | --- | --- |\n" + LONG_ROWS + "\n\n"
              "### 校对决定完工时间\n\n一批要等全部段落生成完才开始校对。\n\n要我现在改吗？")

PRESETS = {"reply_table": REPLY_ZH, "reply_table_long": REPLY_LONG, "reply_table_late": REPLY_LATE, "reply_table_en": REPLY_EN, "reply_table_wide": REPLY_WIDE}


def register(d):
    d.help(HELP)
    hub = d.hub
    # Streamed on demand (/mock/say?preset=reply_table&stream=1), whatever the switch.
    hub.SAY_PRESETS.update(PRESETS)
    if not MODE:
        return
    if MODE in ("long", "late", "ask"):
        # An Agents chat on the MacBook (Persona's own conversation draws a long answer as one row); =ask: the question
        # only, for /mock/say?preset=reply_table_long&stream=1 to answer.
        reply = {"long": REPLY_LONG, "late": REPLY_LATE}.get(MODE)
        answer = [hub.it("assistant", "text", 5, text=reply)] if reply else []
        hub.ITEMS[LONG_SESSION] = [hub.it("user", "text", 6, text=QUESTION_ZH)] + answer
        hub.SESSIONS.append(hub.sess("macbook", LONG_SESSION, "批次进度", "/Users/me/code/weather", "done", "unread", "weather", 1,
                                     "reply-table", 23, 5, "要我现在改吗？"))
        return
    question, reply = {"en": (QUESTION_EN, REPLY_EN), "wide": (QUESTION_WIDE, REPLY_WIDE)}.get(MODE, (QUESTION_ZH, REPLY_ZH))
    hub.ITEMS[hub.ASK1] = hub.ITEMS[hub.ASK1] + [hub.it("user", "text", 2, text=question), hub.it("assistant", "text", 1, text=reply)]
