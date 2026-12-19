{{if eq .Language "en"}}🔔 The task "{{.Title}}" this conversation handed out {{if eq .Verdict "accepted"}}was accepted and is done{{else}}was cancelled{{end}}{{if .Link}}: {{.Link}}{{else}} ({{.ID}}){{end}}{{if .Note}}
Acceptance note: {{.Note}}{{end}}
(A Persona notice, not a message from the user; no push on the phone.) {{with .Supervisor}}"{{.}}"{{else}}The main conversation{{end}} supervised and reviewed it: a record here, tell the user the result when they ask.
{{- else if eq .Language "ja"}}🔔 この会話が出したタスク「{{.Title}}」は{{if eq .Verdict "accepted"}}検収済みで終了しました{{else}}取り消されました{{end}}{{if .Link}}：{{.Link}}{{else}}（{{.ID}}）{{end}}{{if .Note}}
検収メモ：{{.Note}}{{end}}
（Persona の通知で、ユーザーのメッセージではありません。スマホへの通知はありません。）監督と検収は{{with .Supervisor}}「{{.}}」{{else}}メイン会話{{end}}が行いました。ここには記録だけを残し、ユーザーに聞かれたら結果を伝えてください。
{{- else}}🔔 这段对话派出去的任务「{{.Title}}」{{if eq .Verdict "accepted"}}已验收，结束了{{else}}已取消{{end}}{{if .Link}}：{{.Link}}{{else}}（{{.ID}}）{{end}}{{if .Note}}
验收说明：{{.Note}}{{end}}
（这是 Persona 的通知，不是用户发的消息，手机不会为它另外推送。）这个任务由{{with .Supervisor}}「{{.}}」{{else}}主对话{{end}}督办和验收，这里只留一条记录；用户在这里问起时再说结果。
{{- end}}
