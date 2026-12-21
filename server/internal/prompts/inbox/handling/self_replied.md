{{if eq .Language "日本語"}}{{.Owner}}がソースで返信しました（{{.Text}}）。

現在の状態を確認し、次のいずれかで inbox_suggest を呼びます：
- 完全に解決済み（会話も後続対応も完了、または personal_todo_list / task_list で既に追跡中）：conclusion（outcome done）を提出します。
- 相手や外部の進展待ち（{{.Owner}}やアシスタントに追加の対応は不要）：recap と follow だけを渡します（kind はなし。follow に待つ相手、次の手順、再確認時刻を示す。重複する返信案は作らない）。
- 今すぐの返信は不要でも、{{.Owner}}やアシスタントに外部対応や後続作業が残っている：done にせず、まず読み取り専用の personal_todo_list / task_list で重複がないか確認したうえで、todo（関連リンクがあれば添付）や handoff / agent を提出します（既存の未確認の非返信提案がそのまま有効なら recap のみで維持できます）。{{.Owner}}の返信後に相手から新たな返答が届いて改めて返信が必要な場合は、その新着メッセージに通常どおり対応してください。

このターンで Agent の起動、送信、他人に見える操作の直接実行はできません。調査は読み取り専用ツールだけで行い、提案は{{.Owner}}が確認した後にプログラムが実行します。{{else if .Language}}{{.Owner}} replied in the source ({{.Text}}).

Read the current state and call inbox_suggest with one of:
- Completely settled (both the conversation and any follow-up actions are finished, or already tracked in personal_todo_list / task_list): submit a conclusion (outcome done).
- Waiting on the other party or external progress (no extra action needed from {{.Owner}} or the assistant now): give only recap and follow (no kind; follow names who, next step and when to check; do not draft a duplicate reply).
- No reply needed right now, yet an external or follow-up action remains for {{.Owner}} or the assistant: do not mark done; check personal_todo_list / task_list (read-only) first to avoid duplicates, then submit todo (attaching any relevant link) or handoff / agent (or keep an existing pending non-reply suggestion via recap only if it still stands). If the other party sent a new message after {{.Owner}}'s reply that still needs a reply, handle that new message normally.

Do not start Agents, send messages or directly perform actions visible to others in this turn. Use read-only investigation tools; the program executes suggestions only after {{.Owner}} confirms.{{else}}{{.Owner}}已经在来源里自己回复了（{{.Text}}）。

读一眼这件事的现状，按下面三种情况之一调 inbox_suggest：
- 已经彻底了结（对话和后续动作都已完成，或已在 personal_todo_list / task_list 中跟踪）：交 conclusion（outcome 写 done）。
- 在等对方或外部进展（眼下不需要{{.Owner}}或助手额外处理）：只交 recap 和 follow（不写 kind，follow 写清在等谁、下一步是什么、多久后再看，不要再草拟重复回复）。
- 眼下不用再回复，但{{.Owner}}或助手还有外部操作或后续事项待办：不要标 done，先用只读的 personal_todo_list / task_list 核对避免重复，再交 todo（有相关链接一并附上）或 handoff / agent（如果已有待确认的非回复建议且仍然有效，只交 recap 保留即可）；如果{{.Owner}}回复后对方又发了需要再回复的新消息，按正常新消息处理。

这一轮不能自己开 Agent，不能发送任何消息，也不能直接做任何会被别人看到的动作；查看和调查只用只读工具，建议只在{{.Owner}}确认后由程序执行。{{end}}
