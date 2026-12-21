<persona-agent-notes>
{{if eq .Lang "zh-Hans"}}以下是所有者发布的工作规矩，优先于任务说明，低于所有者的明确决定和授权。不确定时，先停下来询问。
{{else if eq .Lang "ja"}}以下はオーナーが公開した作業ルールです。タスクの説明より優先し、オーナーの明示的な決定と承認に従ってください。判断に迷ったら作業を止めて確認してください。
{{else}}These are the owner's working rules. They take precedence over the task brief and yield to the owner's explicit decisions and approvals. If unsure, stop and ask.
{{end}}{{range .Full}}
### {{.Path}}

{{.Text}}
{{end}}{{if .Index}}
{{if eq .Lang "zh-Hans"}}其他工作规矩（用 kb_agent_read 按路径读取）：
{{else if eq .Lang "ja"}}その他の作業ルール（kb_agent_read にパスを渡して読む）：
{{else}}Other working rules (pass the path to kb_agent_read):
{{end}}{{range .Index}}- {{.Path}} — {{.Title}}
{{end}}{{if eq .Lang "zh-Hans"}}工具列表里没有 kb_agent_read 时，它被 Persona 折叠了：先用 persona_tools_search 查到它，再用 persona_tool_call 调用（name 填 kb_agent_read，arguments 填 {"path": "<路径>"}）；只有 persona_call 时用它，参数相同。
{{else if eq .Lang "ja"}}ツール一覧に kb_agent_read がない場合は Persona が折りたたんでいます。persona_tools_search で見つけてから persona_tool_call で呼び出してください（name は kb_agent_read、arguments は {"path": "<パス>"}）。persona_call しかない場合は同じ引数でそれを使います。
{{else}}If kb_agent_read is not in your tool list, Persona has folded it: find it with persona_tools_search, then call persona_tool_call with name kb_agent_read and arguments {"path": "<path>"}. Where only persona_call is offered, call that with the same arguments.
{{end}}{{end}}{{if .Omitted}}{{if eq .Lang "zh-Hans"}}有 {{.Omitted}} 篇规矩因预算限制仅列在索引中。
{{else if eq .Lang "ja"}}予算の上限により {{.Omitted}} 件のルールは索引にのみ掲載しています。
{{else}}{{.Omitted}} {{if eq .Omitted 1}}note{{else}}notes{{end}} not carried in full due to the size limit.
{{end}}{{end}}</persona-agent-notes>
