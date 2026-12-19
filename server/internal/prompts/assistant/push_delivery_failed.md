{{if eq .Language "English"}}🔔 The push notification you sent with notify_user{{with .Title}} ("{{.}}"){{end}}{{with .NotificationID}} [{{.}}]{{end}} was not accepted by any device ({{.Outcome}}{{with .Reason}}: {{.}}{{end}}).{{with .BodyExcerpt}}
Summary: {{.}}{{end}}{{if .FallbackFailed}}
The automatic P0 Feishu bot DM fallback also failed{{with .FallbackReason}} ({{.}}){{end}}.{{end}}
(This is a notice from Persona, not a message from the user; you are told about this notification only once, and any retry notification sent during this turn will not wake this conversation again if it also fails.)
If the user still needs to know, reach them through another channel or leave a clear note here. If nothing else is needed, no reply is necessary.
{{- else if eq .Language "日本語"}}🔔 notify_user で送ったプッシュ通知{{with .Title}}「{{.}}」{{end}}{{with .NotificationID}}（{{.}}）{{end}}はどのデバイスにも受け取られませんでした（{{.Outcome}}{{with .Reason}}：{{.}}{{end}}）。{{with .BodyExcerpt}}
内容の要約：{{.}}{{end}}{{if .FallbackFailed}}
P0 の Feishu ボット代替 DM も送信できませんでした{{with .FallbackReason}}（{{.}}）{{end}}。{{end}}
（これは Persona からの通知で、ユーザーからのメッセージではありません。この通知についての連絡は一度だけで、このターンで再送した通知が再び失敗しても会話は再起動されません。）
まだ伝える必要がある場合は別の方法で連絡するか、この会話に分かりやすく残してください。対応不要なら返答はいりません。
{{- else}}🔔 你通过 notify_user 发送的推送通知{{with .Title}}「{{.}}」{{end}}{{with .NotificationID}}（{{.}}）{{end}}没有任何设备接收（{{.Outcome}}{{with .Reason}}：{{.}}{{end}}）。{{with .BodyExcerpt}}
通知摘要：{{.}}{{end}}{{if .FallbackFailed}}
P0 飞书机器人私信兜底也未成功{{with .FallbackReason}}（{{.}}）{{end}}。{{end}}
（这是 Persona 的系统补发说明，不是用户发来的消息；这条通知只提醒这一次，本轮里再次发送的通知如果仍未送达，只会记录而不会再次叫醒对话。）
如果这件事仍然需要告诉用户，请改用其他方式联系或在对话中留好说明；如无需处理则不必回复。
{{- end}}
