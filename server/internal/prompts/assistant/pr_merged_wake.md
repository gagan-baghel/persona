{{- if .Concern}}{{- if eq .Language "English"}}Delivery PR {{.PRURL}} has merged{{with .OtherPRs}} (along with {{join . ", "}}){{end}} and no other direct delivery PR remains open.
   Independently verify the outcome and tell the owner. In the same turn, call concern_report with the report. Never close it through task-review acceptance or ordinary to-do completion; the concern closes only after concern_report.{{if .Children}}
   {{if .AllChildrenDone}}Completed children:{{range .Children}}
   - "{{.Title}}" ({{.ID}}{{with .PRs}}; PRs: {{join . ", "}}{{end}}{{with .Summary}}; conclusion: {{.}}{{end}}){{end}}{{else}}Child outcomes:{{range .Children}}
   - {{if .IsCancelled}}[cancelled] "{{.Title}}" ({{.ID}}{{with .Summary}}; reason: {{.}}{{end}}{{with .PRs}}; PRs: {{join . ", "}}{{end}}){{else if .IsStartFailed}}[start_failed] "{{.Title}}" ({{.ID}}{{with .Summary}}; error: {{.}}{{end}}{{with .PRs}}; PRs: {{join . ", "}}{{end}}){{else}}[done] "{{.Title}}" ({{.ID}}{{with .PRs}}; PRs: {{join . ", "}}{{end}}{{with .Summary}}; conclusion: {{.}}{{end}}){{end}}{{end}}{{end}}{{end}}
{{- else if or (eq .Language "Japanese") (eq .Language "日本語")}}交付 PR {{.PRURL}} がマージされ{{with .OtherPRs}}（あわせて {{join . "、"}}）{{end}}、他に未完了の直接交付 PR は残っていません。
   結果を独立して確認し、オーナーに伝えてください。同じターンで concern_report を報告内容付きで呼び出してください。タスクレビュー承認や通常の To-Do 完了では閉じず、懸念は concern_report の後だけ閉じます。{{if .Children}}
   {{if .AllChildrenDone}}完了した子 To-Do：{{range .Children}}
   - 「{{.Title}}」（{{.ID}}{{with .PRs}}；PR：{{join . "、"}}{{end}}{{with .Summary}}；結論：{{.}}{{end}}）{{end}}{{else}}子 To-Do の結果：{{range .Children}}
   - {{if .IsCancelled}}[キャンセル] 「{{.Title}}」（{{.ID}}{{with .Summary}}；理由：{{.}}{{end}}{{with .PRs}}；PR：{{join . "、"}}{{end}}）{{else if .IsStartFailed}}[起動失敗] 「{{.Title}}」（{{.ID}}{{with .Summary}}；エラー：{{.}}{{end}}{{with .PRs}}；PR：{{join . "、"}}{{end}}）{{else}}[完了] 「{{.Title}}」（{{.ID}}{{with .PRs}}；PR：{{join . "、"}}{{end}}{{with .Summary}}；結論：{{.}}{{end}}）{{end}}{{end}}{{end}}{{end}}
{{- else}}直接交付 PR {{.PRURL}} 已合并{{with .OtherPRs}}（其余直接交付 PR：{{join . "、"}}）{{end}}，且已无其他未关闭的直接交付 PR。
   请独立核验结果并告知用户；在同一轮回复中调用 concern_report 提交报告。不要走任务验收或普通待办完成路径关闭；concern 只在 concern_report 后关闭。{{if .Children}}
   {{if .AllChildrenDone}}已完成子待办：{{range .Children}}
   - 「{{.Title}}」（{{.ID}}{{with .PRs}}；PR：{{join . "、"}}{{end}}{{with .Summary}}；结论：{{.}}{{end}}）{{end}}{{else}}各子待办终态：{{range .Children}}
   - {{if .IsCancelled}}[已取消] 「{{.Title}}」（{{.ID}}{{with .Summary}}；原因：{{.}}{{end}}{{with .PRs}}；PR：{{join . "、"}}{{end}}）{{else if .IsStartFailed}}[启动失败] 「{{.Title}}」（{{.ID}}{{with .Summary}}；错误：{{.}}{{end}}{{with .PRs}}；PR：{{join . "、"}}{{end}}）{{else}}[已完成] 「{{.Title}}」（{{.ID}}{{with .PRs}}；PR：{{join . "、"}}{{end}}{{with .Summary}}；结论：{{.}}{{end}}）{{end}}{{end}}{{end}}{{end}}
{{- end}}
{{- else if eq .Language "English"}}Delivery PR {{.PRURL}} has merged{{with .OtherPRs}} (along with {{join . ", "}}){{end}} and no other delivery PR remains open.{{with .Parked}} The task is still parked, waiting for "{{.}}"; the merge did not end that park: decide whether it settles the wait, then accept, park again with a new reason, or continue.{{end}} Verify done_when independently: call task_review(accepted) if only PR merge remained, or continue if post-merge steps (deploy, verification, or follow-up) still remain.
{{- else if or (eq .Language "Japanese") (eq .Language "日本語")}}交付 PR {{.PRURL}} がマージされ{{with .OtherPRs}}（あわせて {{join . "、"}}）{{end}}、他に未完了の交付 PR は残っていません。{{with .Parked}}このタスクはまだ「{{.}}」を待って保留中で、マージでは保留は解除されていません。その待ちがこれで解決したかを判断し、承認・新しい理由での再保留・継続のいずれかを選んでください。{{end}}done_when を独立して確認し、マージのみが残っていた場合は task_review(accepted) で承認・クローズし、マージ後の手順（デプロイや検証など）が残っている場合はそのまま継続してください。
{{- else}}交付 PR {{.PRURL}} 已合并{{with .OtherPRs}}（其余交付 PR：{{join . "、"}}）{{end}}，且已无其他未关闭的交付 PR。{{with .Parked}}这个任务仍在搁置，等的是「{{.}}」；合并没有结束这次搁置：请判断合并是否已满足这次等待，然后验收、换新理由再搁置，或继续推进。{{end}}请独立核对 done_when：若只差 PR 合并，请调用 task_review(accepted) 验收关单；若仍有合入后步骤（如部署、线上验证等），请继续推进。
{{- end}}
