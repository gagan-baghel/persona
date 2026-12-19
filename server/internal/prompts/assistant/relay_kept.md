{{if eq .Language "English"}}🔔 Messages kept without waking their receiver (conversation_send with wake: false) need a look:
{{range .Items}}- {{if eq .Why "unread"}}"{{.FromTitle}}" kept a message for "{{.ToTitle}}" ({{.To}}) at {{.At}}, and it is still unread past its look-by time {{.LookBy}}. That conversation was not woken.{{else if eq .Why "wake_refused"}}Your message to "{{.ToTitle}}" ({{.To}}) sent at {{.At}} will not wake it after all: the relay refused its deferred wake ({{.Reason}}). It stays kept there for that conversation's next message; if it is still unread at {{.LookBy}}, the conversation that answers for it is told.{{else if eq .Why "expired"}}Your message to "{{.ToTitle}}" ({{.To}}) sent at {{.At}} was never read and expired after 7 days: it is gone.{{else}}Your message to "{{.ToTitle}}" ({{.To}}) sent at {{.At}} was never read and was dropped: more than 20 messages were kept there.{{end}}{{with .Excerpt}} It began: {{.}}{{end}}
{{end}}(This is a notice from Persona, not a message from the user, nor from those conversations; you are told about each message once.)
If one still matters, wake its receiver, take it over yourself, or tell the user. If nothing needs doing, no reply is needed.
{{- else if eq .Language "日本語"}}🔔 受信側を起こさずに保留されたメッセージ（conversation_send の wake: false）を確認してください：
{{range .Items}}- {{if eq .Why "unread"}}「{{.FromTitle}}」が {{.At}} に会話「{{.ToTitle}}」（{{.To}}）へ保留したメッセージが、確認期限 {{.LookBy}} を過ぎても未読です。その会話は起こしていません。{{else if eq .Why "wake_refused"}}{{.At}} に会話「{{.ToTitle}}」（{{.To}}）へ送ったメッセージは、結局その会話を起こしません：遅延ウェイクがリレーに拒否されました（{{.Reason}}）。その会話の次のメッセージまで保留され、{{.LookBy}} になっても未読なら、その会話の責任者に通知されます。{{else if eq .Why "expired"}}{{.At}} に会話「{{.ToTitle}}」（{{.To}}）へ送ったメッセージは読まれないまま 7 日で期限切れになり、削除されました。{{else}}{{.At}} に会話「{{.ToTitle}}」（{{.To}}）へ送ったメッセージは読まれないまま破棄されました：そこに保留されたメッセージが 20 件を超えました。{{end}}{{with .Excerpt}}冒頭：{{.}}{{end}}
{{end}}（これは Persona からの通知で、ユーザーやそれらの会話からのメッセージではありません。各メッセージについての通知は一度だけです。）
まだ必要なものがあれば、受信側を起こすか、自分で引き継ぐか、ユーザーに伝えてください。何もすることがなければ返答は不要です。
{{- else}}🔔 有不唤醒对方保留的消息（conversation_send 的 wake: false）需要看一下：
{{range .Items}}- {{if eq .Why "unread"}}「{{.FromTitle}}」在 {{.At}} 给对话「{{.ToTitle}}」（{{.To}}）保留的消息，过了查看期限 {{.LookBy}} 还没被读。那段对话没有被唤醒。{{else if eq .Why "wake_refused"}}你在 {{.At}} 发给对话「{{.ToTitle}}」（{{.To}}）的消息最终不会唤醒它：延后唤醒被转发限制拒绝（{{.Reason}}）。它仍保留在那里，随那段对话的下一条消息送达；到 {{.LookBy}} 还没被读，会通知对它负责的对话。{{else if eq .Why "expired"}}你在 {{.At}} 发给对话「{{.ToTitle}}」（{{.To}}）的消息一直没被读，7 天后过期，已经删除。{{else}}你在 {{.At}} 发给对话「{{.ToTitle}}」（{{.To}}）的消息一直没被读，已被丢弃：那里保留的消息超过了 20 条。{{end}}{{with .Excerpt}}消息开头：{{.}}{{end}}
{{end}}（这是 Persona 的通知，不是用户发的消息，也不是那些对话发来的；每条消息只通知这一次。）
还有要紧的，就唤醒对方、自己接手，或者告诉用户；没什么要做的就不用回应。
{{- end}}
{{template "assistant/conversation_tool_route" .}}
