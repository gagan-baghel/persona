<persona-context kind="context" title="{{if eq .Language "zh-Hans"}}接上旧方向对话{{else if eq .Language "ja"}}前の方向チャットを引き継ぐ{{else}}Continuing direction conversation{{end}}" url="">
{{if eq .Language "zh-Hans"}}这是接替旧方向对话（{{.FromID}}）的新方向对话{{with .DirectionName}}（「{{ctx .}}」）{{end}}：用户在 {{.Until}} 将上一段方向对话交接给了这一段，原方向下所有开放待办和 Agent 督办权已原子移交给你。下面是上一段留下的背景，只作参考，按这条消息本身要做的来；要看更多就用 conversation_read 读 {{.FromID}}。不用专门回应这段背景。
{{- if .Summary}}

上一段压缩时的摘要：
{{ctx .Summary}}
{{- end}}
{{- if .Recent}}

{{if .Summary}}摘要之后{{else}}上一段最后{{end}}的几条消息：
{{- range .Recent}}
{{if eq .Role "user"}}用户{{else}}你{{end}}：{{ctx .Text}}
{{- end}}
{{- end}}
{{- if and (not .Summary) (not .Recent)}}

上一段没有能带过来的内容。
{{- end}}
{{- else if eq .Language "ja"}}これは前の方向チャット（{{.FromID}}）を引き継いだ新しい方向チャット{{with .DirectionName}}（「{{ctx .}}」）{{end}}です。ユーザーは {{.Until}} にこのチャットへ引き継ぎ、未完了の To-do と担当 Agent の監督権限はすべてあなたに移譲されました。以下は前段の背景情報です。参考として使い、このメッセージ本来の要件に従って進めてください。詳細が必要なら conversation_read で {{.FromID}} を読んでください。この背景自体に返答する必要はありません。
{{- if .Summary}}

前回の圧縮サマリー：
{{ctx .Summary}}
{{- end}}
{{- if .Recent}}

{{if .Summary}}サマリー以降{{else}}前段の最後{{end}}のやり取り：
{{- range .Recent}}
{{if eq .Role "user"}}ユーザー{{else}}あなた{{end}}：{{ctx .Text}}
{{- end}}
{{- end}}
{{- if and (not .Summary) (not .Recent)}}

前段から引き継げる内容はありませんでした。
{{- end}}
{{- else}}This conversation continues the previous direction conversation ({{.FromID}}){{with .DirectionName}} ("{{ctx .}}"){{end}}, handed off at {{.Until}}. All open to-dos and supervised Agents under the direction have been transferred to this conversation. Use the background below as reference and focus on the request in this message; use `conversation_read` on {{.FromID}} if you need more history. Do not reply to this background note itself.
{{- if .Summary}}

Latest compaction summary from the previous conversation:
{{ctx .Summary}}
{{- end}}
{{- if .Recent}}

Recent messages {{if .Summary}}after that summary{{else}}at the end of the previous conversation{{end}}:
{{- range .Recent}}
{{if eq .Role "user"}}User{{else}}You{{end}}: {{ctx .Text}}
{{- end}}
{{- end}}
{{- if and (not .Summary) (not .Recent)}}

No transcript context was available to carry over from the previous conversation.
{{- end}}
{{- end}}
</persona-context>
{{.Text}}
