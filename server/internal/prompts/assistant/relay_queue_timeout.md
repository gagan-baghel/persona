{{if eq .Language "English"}}⏱ Queued message timeout alert: your message to "{{.ToTitle}}" ({{.To}}) sent at {{.At}} has been waiting in queue for {{.Waited}} without delivery.
- Current reason: {{.Reason}}.{{with .Excerpt}}
- Excerpt: {{.}}{{end}}
(This is a one-time notice from Persona, not a message from the user or that conversation.)
You can keep waiting, inspect that conversation with conversation_read, send an urgent update if the urgent relay channel is enabled, or inform the user. No reply is needed if waiting is fine.
{{- else if eq .Language "日本語"}}⏱ キュー待機タイムアウト通知：{{.At}} に会話「{{.ToTitle}}」（{{.To}}）へ送ったメッセージは、{{.Waited}} 待機しても未配信です。
- 現在の理由：{{.Reason}}。{{with .Excerpt}}
- 冒頭：{{.}}{{end}}
（これは Persona からの一度きりの通知で、ユーザーや相手先の会話からのメッセージではありません。）
このまま待機するか、conversation_read で相手の状況を確認し、緊急リレーが有効なら優先再送するか、ユーザーに伝えてください。待つだけでよければ返答は不要です。
{{- else}}⏱ 排队超时提醒：你在 {{.At}} 发给对话「{{.ToTitle}}」（{{.To}}）的消息已在队列中等待 {{.Waited}}，仍未送达。
- 当前原因：{{.Reason}}。{{with .Excerpt}}
- 消息开头：{{.}}{{end}}
（这是 Persona 发来的一次性提醒，不是用户或对方对话发来的消息，本条消息不会重复提醒。）
你可以继续等待、用 conversation_read 查看对方进展；若已开启紧急通道可改发高优先级消息，或告知用户。如果无需处理，不用回应。
{{- end}}
