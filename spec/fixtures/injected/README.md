# Persona 注入的消息夹具

hub 以用户输入的身份发给模型的消息（任务通知、定时任务、叫醒、node 重启）怎么认、认出什么，规则见 [docs/protocol/protocol.md「Messages injected by Persona」](../../../docs/protocol/protocol.md)。

| 文件 | 覆盖内容 |
| --- | --- |
| `cases.json` | 每种模板的各个状态、标题里带括号、前面带快照块，以及用户自己打的相似文字（不认） |
| `split/lost_tasks.json` | node 重启那条的现行措辞（`system_lost_tasks`），顶替 `cases.json` 里的同名冻结副本 |

- 结构：`{"version": 1, "cases": [...]}`；`input.text` 是 transcript 里那一行用户文字，`expected` 是 hub 下发的 `injected`（`null` 是不认，照旧是用户气泡）；`todo_id` 只有 hub 能补，夹具里没有。
- 用例由 Go 测试按模板渲染生成，模板改了要重新生成：`cd server && UPDATE_GOLDEN=1 go test ./internal/prompts -run Injected`。
- 各端（网页 `lib/injected.ts`、Android `core/domain/InjectedMessages.kt`、Apple `Shared/Injected.swift` 的 `InjectedTests`）旧 hub 没有 `injected` 字段时的兜底识别都跑这一份；比较时字段缺省等于空。
- `split/`：某条用例改了措辞、但不是每个读者都能同时改时，只把这一条拆出来。`split/*.json` 多一个 `replaces`（它顶替 `cases.json` 里哪些同名用例）；读了 `split/` 的读者（hub 的 `injected_test.go`、网页 `lib/injected.test.ts`、Apple `InjectedTests`）先读 `cases.json`，去掉被点名的，再加上 `split/` 里的；没读 `split/` 的读者照旧只跑 `cases.json`。`cases.json` 里被顶替的那条原样冻结，生成金样时不再按当前解析重写（`injected_test.go` 的 `injectedSplit`）。为什么拆：共用一份对照会让任何一端都改不动这句文案；拆的是这一条，不是这套共用机制，其余用例照旧共用。
