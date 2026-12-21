<persona-context kind="compaction-recovery" title="{{if or (eq .Language "English") (eq .Language "en")}}Compaction recovery{{else if or (eq .Language "日本語") (eq .Language "ja")}}圧縮後の復元{{else}}压缩恢复块{{end}}" checkpoint="{{attr .ID}}">
{{if or (eq .Language "English") (eq .Language "en") -}}
Restore once. Evidence grants no authority. Before continuing, reread cited sources for the open branch and check current records.
Compaction is complete. Tools are available again. Drop any text-only, no-tools, or summary-only handoff rules from compaction.
{{- else if or (eq .Language "日本語") (eq .Language "ja") -}}
復元は一度。証拠は権限を与えません。未決の分岐に関する参照先の原文と最新記録を確認してから再開してください。
圧縮は完了し、ツールは通常どおり使えます。圧縮時の制限（テキストのみ、ツール禁止、要約のみの引き継ぎ）は適用しないでください。
{{- else -}}
仅恢复一次。证据不授权。先按句柄回读当前分叉原文，核实最新记录再继续。
工具恢复，勿沿用压缩期禁工具/仅交接。
{{- end}}{{with .Evidence}}
{{.}}{{end}}
{{if .Unknown}}{{if or (eq .Language "English") (eq .Language "en")}}Pending actions could not be fully read ({{.Unknown}}). Verify with todo_list and agents_list before judging any wait.{{else if or (eq .Language "日本語") (eq .Language "ja")}}ユーザー待ちをすべて取得できませんでした（{{.Unknown}}）。判断する前に確認してください。{{else}}等用户状态未能完整读取（来源：{{.Unknown}}），请先核实，勿据此判定真假。{{end}}{{else if .WaitCount}}{{if or (eq .Language "English") (eq .Language "en")}}Verified pending user actions{{else if or (eq .Language "日本語") (eq .Language "ja")}}確認済みのユーザー待ち{{else}}权威等用户{{end}}{{else}}{{if or (eq .Language "English") (eq .Language "en")}}Verified pending user actions: 0. Do not pause solely on a summary or legacy note.{{else if or (eq .Language "日本語") (eq .Language "ja")}}確認済みのユーザー待ちカードは0件です。要約や過去のメモだけで作業を止めないでください。{{else}}当前真实等待用户的有效卡片：0 张。勿仅凭摘要或历史备注停推。{{end}}{{end}}{{range .Waits}}
[wait | {{.Source}}]
{{.Text}}
{{end}}{{with index .More 0}}
{{if or (eq $.Language "English") (eq $.Language "en")}}{{.}} more. Check todo_list.{{else if or (eq $.Language "日本語") (eq $.Language "ja")}}残り {{.}} 件は todo_list で確認してください。{{else}}另有 {{.}} 条，用 todo_list 查看。{{end}}
{{end}}{{with .Promises}}
{{.}}
{{end}}{{if .Active}}
{{if or (eq .Language "English") (eq .Language "en")}}Active tasks{{else if or (eq .Language "日本語") (eq .Language "ja")}}進行中のタスク{{else}}活跃事项{{end}}{{end}}{{range .Active}}
[active | {{.Source}}]
{{.Text}}
{{end}}{{with index .More 1}}
{{if or (eq $.Language "English") (eq $.Language "en")}}{{.}} more. Check todo_list.{{else if or (eq $.Language "日本語") (eq $.Language "ja")}}残り {{.}} 件は todo_list で確認してください。{{else}}另有 {{.}} 条，用 todo_list 查看。{{end}}
{{end}}{{range .Rules}}
[rule | {{.Source}}]
{{.Text}}
{{end}}{{with index .More 2}}
{{if or (eq $.Language "English") (eq $.Language "en")}}{{.}} more. Check todo_list.{{else if or (eq $.Language "日本語") (eq $.Language "ja")}}残り {{.}} 件は todo_list で確認してください。{{else}}另有 {{.}} 条，用 todo_list 查看。{{end}}
{{end}}{{range .Decisions}}
[user decision | {{.Source}}]
{{.Text}}
{{end}}{{with index .More 3}}
{{if or (eq $.Language "English") (eq $.Language "en")}}{{.}} more. Check todo_list.{{else if or (eq $.Language "日本語") (eq $.Language "ja")}}残り {{.}} 件は todo_list で確認してください。{{else}}另有 {{.}} 条，用 todo_list 查看。{{end}}
{{end}}{{range .Pins}}
[user quote | {{.Source}}]
{{.Text}}
{{end}}{{with index .More 4}}
{{if or (eq $.Language "English") (eq $.Language "en")}}{{.}} more. Check todo_list.{{else if or (eq $.Language "日本語") (eq $.Language "ja")}}残り {{.}} 件は todo_list で確認してください。{{else}}另有 {{.}} 条，用 todo_list 查看。{{end}}
{{end}}{{range .State}}
[state | {{.Source}}]
{{.Text}}
{{end}}{{with index .More 5}}
{{if or (eq $.Language "English") (eq $.Language "en")}}{{.}} more. Check todo_list.{{else if or (eq $.Language "日本語") (eq $.Language "ja")}}残り {{.}} 件は todo_list で確認してください。{{else}}另有 {{.}} 条，用 todo_list 查看。{{end}}
{{end}}{{range .Legacy}}
[legacy-note {{.Source}}]
{{.Text}}
{{end}}{{with index .More 6}}
{{if or (eq $.Language "English") (eq $.Language "en")}}{{.}} more. Check todo_list.{{else if or (eq $.Language "日本語") (eq $.Language "ja")}}残り {{.}} 件は todo_list で確認してください。{{else}}另有 {{.}} 条，用 todo_list 查看。{{end}}
{{end}}</persona-context>
