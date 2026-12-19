{{- if .Concern}}{{- if eq .Language "English"}}{{if .AllDone}}This concern's real part_of child to-dos are now done.
   Independently verify the outcome and tell the owner. In the same turn, call concern_report with the report. Never close it through ordinary to-do completion before reporting it.
   Completed children:{{range .Children}}
   - "{{.Title}}" ({{.ID}}{{with .PRs}}; PRs: {{join . ", "}}{{end}}{{with .Summary}}; conclusion: {{.}}{{end}}){{end}}{{else}}All {{len .Children}} real part_of child to-dos of this concern have ended ({{if .DoneCount}}{{.DoneCount}} done{{end}}{{if .CancelledCount}}{{if .DoneCount}}, {{end}}{{.CancelledCount}} cancelled{{end}}{{if .StartFailedCount}}{{if or .DoneCount .CancelledCount}}, {{end}}{{.StartFailedCount}} failed to start{{end}}; no active child remains).
   Independently verify what succeeded, what was cancelled or failed to start, and tell the owner. In the same turn, call concern_report with the report. Never close it through ordinary to-do completion before reporting it.
   Child outcomes:{{range .Children}}
   - {{if .IsCancelled}}[cancelled] "{{.Title}}" ({{.ID}}{{with .Summary}}; reason: {{.}}{{end}}{{with .PRs}}; PRs: {{join . ", "}}{{end}}){{else if .IsStartFailed}}[start_failed] "{{.Title}}" ({{.ID}}{{with .Summary}}; error: {{.}}{{end}}{{with .PRs}}; PRs: {{join . ", "}}{{end}}){{else}}[done] "{{.Title}}" ({{.ID}}{{with .PRs}}; PRs: {{join . ", "}}{{end}}{{with .Summary}}; conclusion: {{.}}{{end}}){{end}}{{end}}{{end}}{{with .MergedPRs}}
   Merged direct delivery PRs: {{join . ", "}}{{end}}{{with .Notes}}
   Concern notes:
{{chomp (indent "   " .)}}{{end}}
{{- else if or (eq .Language "Japanese") (eq .Language "日本語")}}{{if .AllDone}}この懸念の実際の part_of 子 To-Do はすべて完了しました。
   結果を独立して確認し、オーナーに伝えてください。同じターンで concern_report を報告内容付きで呼び出してください。報告前に通常の To-Do 完了で懸念を閉じないでください。
   完了した子 To-Do：{{range .Children}}
   - 「{{.Title}}」（{{.ID}}{{with .PRs}}；PR：{{join . "、"}}{{end}}{{with .Summary}}；結論：{{.}}{{end}}）{{end}}{{else}}この懸念の実際の part_of 子 To-Do {{len .Children}} 件はすべて終了状態になりました（{{if .DoneCount}}完了 {{.DoneCount}} 件{{end}}{{if .CancelledCount}}{{if .DoneCount}}、{{end}}キャンセル {{.CancelledCount}} 件{{end}}{{if .StartFailedCount}}{{if or .DoneCount .CancelledCount}}、{{end}}起動失敗 {{.StartFailedCount}} 件{{end}}；進行中の子 To-Do は残っていません）。
   完了・キャンセル・起動失敗それぞれの結果を独立して確認し、オーナーに伝えてください。同じターンで concern_report を報告内容付きで呼び出してください。報告前に通常の To-Do 完了で懸念を閉じないでください。
   子 To-Do の結果：{{range .Children}}
   - {{if .IsCancelled}}[キャンセル] 「{{.Title}}」（{{.ID}}{{with .Summary}}；理由：{{.}}{{end}}{{with .PRs}}；PR：{{join . "、"}}{{end}}）{{else if .IsStartFailed}}[起動失敗] 「{{.Title}}」（{{.ID}}{{with .Summary}}；エラー：{{.}}{{end}}{{with .PRs}}；PR：{{join . "、"}}{{end}}）{{else}}[完了] 「{{.Title}}」（{{.ID}}{{with .PRs}}；PR：{{join . "、"}}{{end}}{{with .Summary}}；結論：{{.}}{{end}}）{{end}}{{end}}{{end}}{{with .MergedPRs}}
   マージ済みの直接交付 PR：{{join . "、"}}{{end}}{{with .Notes}}
   懸念のメモ：
{{chomp (indent "   " .)}}{{end}}
{{- else}}{{if .AllDone}}这个 concern 的真实 part_of 子待办均已完成。
   请独立核验结果并告知用户；在同一轮回复中调用 concern_report 提交报告。报告前绝不要走普通待办完成路径关闭 concern。
   已完成子待办：{{range .Children}}
   - 「{{.Title}}」（{{.ID}}{{with .PRs}}；PR：{{join . "、"}}{{end}}{{with .Summary}}；结论：{{.}}{{end}}）{{end}}{{else}}这个 concern 的 {{len .Children}} 个真实 part_of 子待办均已进入终态（{{if .DoneCount}}已完成 {{.DoneCount}} 个{{end}}{{if .CancelledCount}}{{if .DoneCount}}、{{end}}已取消 {{.CancelledCount}} 个{{end}}{{if .StartFailedCount}}{{if or .DoneCount .CancelledCount}}、{{end}}启动失败 {{.StartFailedCount}} 个{{end}}，已无活跃未结子待办）。
   请独立核验已完成、已取消与启动失败的真实结果并告知用户；在同一轮回复中调用 concern_report 提交报告。报告前绝不要走普通待办完成路径关闭 concern。
   各子待办终态：{{range .Children}}
   - {{if .IsCancelled}}[已取消] 「{{.Title}}」（{{.ID}}{{with .Summary}}；原因：{{.}}{{end}}{{with .PRs}}；PR：{{join . "、"}}{{end}}）{{else if .IsStartFailed}}[启动失败] 「{{.Title}}」（{{.ID}}{{with .Summary}}；错误：{{.}}{{end}}{{with .PRs}}；PR：{{join . "、"}}{{end}}）{{else}}[已完成] 「{{.Title}}」（{{.ID}}{{with .PRs}}；PR：{{join . "、"}}{{end}}{{with .Summary}}；结论：{{.}}{{end}}）{{end}}{{end}}{{end}}{{with .MergedPRs}}
   已合并的直接交付 PR：{{join . "、"}}{{end}}{{with .Notes}}
   concern 备注：
{{chomp (indent "   " .)}}{{end}}
{{- end}}
{{- else if eq .Language "English"}}{{if .AllDone}}All {{len .Children}} part_of child to-dos are now done.
   Completed children:{{range .Children}}
   - "{{.Title}}" ({{.ID}}{{with .PRs}}; PRs: {{join . ", "}}{{end}}{{with .Summary}}; conclusion: {{.}}{{end}}){{end}}{{else}}All {{len .Children}} part_of child to-dos have reached a terminal state ({{if .DoneCount}}{{.DoneCount}} done{{end}}{{if .CancelledCount}}{{if .DoneCount}}, {{end}}{{.CancelledCount}} cancelled{{end}}{{if .StartFailedCount}}{{if or .DoneCount .CancelledCount}}, {{end}}{{.StartFailedCount}} failed to start{{end}}; no active child remains).
   Child outcomes:{{range .Children}}
   - {{if .IsCancelled}}[cancelled] "{{.Title}}" ({{.ID}}{{with .Summary}}; reason: {{.}}{{end}}{{with .PRs}}; PRs: {{join . ", "}}{{end}}){{else if .IsStartFailed}}[start_failed] "{{.Title}}" ({{.ID}}{{with .Summary}}; error: {{.}}{{end}}{{with .PRs}}; PRs: {{join . ", "}}{{end}}){{else}}[done] "{{.Title}}" ({{.ID}}{{with .PRs}}; PRs: {{join . ", "}}{{end}}{{with .Summary}}; conclusion: {{.}}{{end}}){{end}}{{end}}{{end}}{{with .Notes}}
   Parent notes:
{{chomp (indent "   " .)}}{{end}}
   {{if .AllDone}}Closeout rule: if this parent is a pure aggregation container grouping those subtasks, close it with todo_complete and summarize the result for the owner. {{if .Personal}}This parent has no owning conversation (plain personal to-do): do not silently auto-complete it if it awaits the owner's review; present the completed deliverables and leave it open for the owner.{{else}}If this parent represents a personal item awaiting the owner's review, keep it open for the owner instead of silently auto-completing it.{{end}}{{else}}Closeout rule: not all subtasks succeeded (some were cancelled or failed to start). Do not report this parent as fully completed. Review the cancelled or failed children and decide whether to retry, replace, cancel, or close the parent with an accurate summary for the owner.{{if .Personal}} This parent has no owning conversation (plain personal to-do): do not silently auto-complete it; present each child outcome and leave it open for the owner.{{end}}{{end}}
{{- else if or (eq .Language "Japanese") (eq .Language "日本語")}}{{if .AllDone}}配下の part_of 子 To-Do {{len .Children}} 件がすべて完了しました。
   完了した子 To-Do：{{range .Children}}
   - 「{{.Title}}」（{{.ID}}{{with .PRs}}；PR：{{join . "、"}}{{end}}{{with .Summary}}；結論：{{.}}{{end}}）{{end}}{{else}}配下の part_of 子 To-Do {{len .Children}} 件はすべて終了状態になりました（{{if .DoneCount}}完了 {{.DoneCount}} 件{{end}}{{if .CancelledCount}}{{if .DoneCount}}、{{end}}キャンセル {{.CancelledCount}} 件{{end}}{{if .StartFailedCount}}{{if or .DoneCount .CancelledCount}}、{{end}}起動失敗 {{.StartFailedCount}} 件{{end}}；進行中の子 To-Do は残っていません）。
   子 To-Do の結果：{{range .Children}}
   - {{if .IsCancelled}}[キャンセル] 「{{.Title}}」（{{.ID}}{{with .Summary}}；理由：{{.}}{{end}}{{with .PRs}}；PR：{{join . "、"}}{{end}}）{{else if .IsStartFailed}}[起動失敗] 「{{.Title}}」（{{.ID}}{{with .Summary}}；エラー：{{.}}{{end}}{{with .PRs}}；PR：{{join . "、"}}{{end}}）{{else}}[完了] 「{{.Title}}」（{{.ID}}{{with .PRs}}；PR：{{join . "、"}}{{end}}{{with .Summary}}；結論：{{.}}{{end}}）{{end}}{{end}}{{end}}{{with .Notes}}
   親 To-Do のメモ：
{{chomp (indent "   " .)}}{{end}}
   {{if .AllDone}}クローズ方針：子タスクをまとめるだけの集約用親 To-Do であれば todo_complete で完了にしてオーナーへ要約報告してください。{{if .Personal}}この親 To-Do には担当会話がありません（個人の普通 To-Do）：オーナーの確認待ちであれば自動で閉じず、完了した成果物を提示して未完了のまま残してください。{{else}}オーナーの確認待ちの個人 To-Do であれば、黙って自動クローズせずオーナー確認のため開いたままにしてください。{{end}}{{else}}クローズ方針：すべての子タスクが正常完了したわけではありません（キャンセルまたは起動失敗を含みます）。すべて完了したとは報告せず、キャンセル・起動失敗の子タスクを確認したうえで、再実行・差し替え・キャンセル、または正確な結果要約を添えたクローズを判断してください。{{if .Personal}}この親 To-Do には担当会話がありません（個人の普通 To-Do）：自動で閉じず、各子タスクの結果をオーナーへ提示して未完了のまま残してください。{{end}}{{end}}
{{- else}}{{if .AllDone}}全部 {{len .Children}} 个 part_of 子待办均已完成。
   已完成子待办：{{range .Children}}
   - 「{{.Title}}」（{{.ID}}{{with .PRs}}；PR：{{join . "、"}}{{end}}{{with .Summary}}；结论：{{.}}{{end}}）{{end}}{{else}}全部 {{len .Children}} 个 part_of 子待办均已进入终态（{{if .DoneCount}}已完成 {{.DoneCount}} 个{{end}}{{if .CancelledCount}}{{if .DoneCount}}、{{end}}已取消 {{.CancelledCount}} 个{{end}}{{if .StartFailedCount}}{{if or .DoneCount .CancelledCount}}、{{end}}启动失败 {{.StartFailedCount}} 个{{end}}，已无活跃未结子待办）。
   各子待办终态：{{range .Children}}
   - {{if .IsCancelled}}[已取消] 「{{.Title}}」（{{.ID}}{{with .Summary}}；原因：{{.}}{{end}}{{with .PRs}}；PR：{{join . "、"}}{{end}}）{{else if .IsStartFailed}}[启动失败] 「{{.Title}}」（{{.ID}}{{with .Summary}}；错误：{{.}}{{end}}{{with .PRs}}；PR：{{join . "、"}}{{end}}）{{else}}[已完成] 「{{.Title}}」（{{.ID}}{{with .PRs}}；PR：{{join . "、"}}{{end}}{{with .Summary}}；结论：{{.}}{{end}}）{{end}}{{end}}{{end}}{{with .Notes}}
   父待办备注：
{{chomp (indent "   " .)}}{{end}}
   {{if .AllDone}}收口指引：若该父待办仅用于聚合这些子任务，请调用 todo_complete 关闭父待办并向用户汇总结果。{{if .Personal}}该父待办没有归属会话（用户个人普通待办）：若仍需用户审阅，切勿静默自动关闭，请向用户汇总已完成交付并保持父待办打开等待确认。{{else}}若该父待办属于等待用户审阅的个人待办，请保持打开等待用户确认，不要静默自动关闭。{{end}}{{else}}收口指引：并非所有子任务都成功完成（包含已取消或启动失败的子待办），切勿回报为全部成功完成。请核对已取消或启动失败的子待办，决定重试、补充替代任务、取消父待办，或向用户如实汇总各子单终态后再收口。{{if .Personal}}该父待办没有归属会话（用户个人普通待办）：切勿静默自动关闭，请向用户如实汇总各子单结果并保持父待办打开等待确认。{{end}}{{end}}
{{- end}}
