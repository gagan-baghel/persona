{{if eq .Language "zh-Hans"}}用户点通过时交付记录已经变化，通过被安全拒绝。任务 {{.TodoID}} 的用户验收卡保留并等待你复核。变化类别：{{.Reason}}。
请检查当前最新交付，重新调用 task_review verdict=accepted、user_check=true，并带 delivery_review_key="{{.Key}}"。这个 key 仅确认这一版交付；若已过期，重读最新请求。不要把本次复核当作用户已通过，也不要为此再次要求用户转告。
{{else if eq .Language "ja"}}ユーザーの承認時に成果物が変更されていたため、安全のため承認を拒否しました。タスク {{.TodoID}} のカードを保持し、再確認を待っています。変更の種類: {{.Reason}}。
最新の成果物を確認し、task_review verdict=accepted、user_check=true、delivery_review_key="{{.Key}}" を指定してください。古いキーでは再確認できません。ユーザー自身の承認を代行せず、ユーザーに伝言を依頼しないでください。
{{else}}The delivery changed when the owner pressed Pass, so acceptance was safely refused. Task {{.TodoID}} keeps its owner-verification card while awaiting your re-review. Change category: {{.Reason}}.
Inspect the latest delivery and call task_review with verdict=accepted, user_check=true and delivery_review_key="{{.Key}}". This key confirms only this delivery; read the latest request if it is stale. Do not consume the owner's Pass or ask the owner to relay this request.
{{end}}
