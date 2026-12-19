{{if .Supervisory}}Card ({{.Source}}) routed to you for a decision.{{else if eq .Language "zh-Hans"}}请审核这张内部卡片（{{.Source}}）。{{else if eq .Language "ja"}}この内部カード（{{.Source}}）を審査してください。{{else}}Non-owner card ({{.Source}}) routed to you for a decision.{{end}}
interaction_id={{.InteractionID}} kind={{.Kind}}{{with .Machine}} machine={{.}}{{end}}{{with .SessionID}} session_id={{.}}{{end}}{{with .Tool}} tool={{.}}{{end}}
{{- if .ConfirmOutbound}}
{{if eq .Language "zh-Hans"}}请核实发起请求的对话是否已获授权向其负责的目标 Agent 委派任务。为保护隐私，消息正文不对审核方显示。{{else if eq .Language "ja"}}発信元の会話に、担当する対象Agentへ作業を委任する権限があるか確認してください。プライバシー保護のため、メッセージ本文は伏せられています。{{else}}Review whether the caller is authorized to delegate to the owned target Agent. The message content is withheld for privacy.{{end}}
{{- with .Target}}
{{- if and .Machine .SessionID}}
{{if eq $.Language "zh-Hans"}}目标 Agent{{else if eq $.Language "ja"}}対象Agent{{else}}Target Agent{{end}} machine={{printf "%q" .Machine}} session_id={{printf "%q" .SessionID}}
{{- end}}
{{- if .TodoID}}
{{if eq $.Language "zh-Hans"}}进行中的待办{{else if eq $.Language "ja"}}進行中のTo-do{{else}}Open to-do{{end}} todo_id={{printf "%q" .TodoID}} caller_owns_or_supervises={{.CallerOwnsOrSupervises}} main_owns_or_supervises={{.MainOwnsOrSupervises}}
{{- else}}
{{if eq $.Language "zh-Hans"}}尚未核实进行中的待办授权。{{else if eq $.Language "ja"}}進行中のTo-doによる委任権限は確認できていません。{{else}}Open to-do authorization could not be verified.{{end}}
{{- end}}
{{- end}}
{{- else if .Ask}}
{{.Ask}}
{{- end}}
{{- if .Answer}}

{{if .A2A}}{{if eq .Language "zh-Hans"}}这是你派出的 Agent 的卡，等你决定：用 a2a_send 在这个任务（task_id）上回复，{{if .Approval}}第一个词写 allow（允许）或 deny（拒绝），后面写理由{{else}}回复的文字就是答案{{end}}。不回复，它会在几分钟后交到上一级。{{else if eq .Language "ja"}}あなたが起動したAgentのカードが、あなたの判断を待っています。このタスク（task_id）に a2a_send で返信してください。{{if .Approval}}最初の語を allow（許可）か deny（拒否）にし、続けて理由を書きます。{{else}}返信の文がそのまま回答になります。{{end}}返信がなければ数分後に上の段へ回ります。{{else}}A card of an agent you started waits for your decision: reply on this task (its task_id) with a2a_send, {{if .Approval}}starting with allow or deny, then the reason{{else}}your reply's text being the answer{{end}}. Without a reply it goes one level up in a few minutes.{{end}}
{{- else}}{{if eq .Language "zh-Hans"}}调用 interaction_answer，使用下方卡片发起方的 machine 和 session_id，并在 reason 中简要说明理由。{{if .Approval}}allow 为 true 表示允许，为 false 表示拒绝。{{else}}在 answers 中填每个问题的选项；无选项时填自由文本。{{end}}仅用文字回复会让卡片继续等待。处理后调用 supervision_finish（visibility="silent"）；工具返回后仍要输出一句极短收尾（简要复述处理结果）再结束，切勿返回空正文——Gemini/Antigravity 会把空终结判为生成错误并连续重试失败。该收尾句按 silent 折叠、不会推送。
{{else if eq .Language "ja"}}以下のカード発信元の machine と session_id で interaction_answer を呼び出し、reason に理由を簡潔に記入してください。{{if .Approval}}allow は承認なら true、拒否なら false です。{{else}}answers には選択肢、選択肢のない質問には自由文を指定してください。{{end}}テキストだけの返信ではカードは保留のままです。処理後は supervision_finish（visibility="silent"）を呼び、結果が返ったら処理内容を一言で言い換えた短い締めの文を必ず1文出力してから終了してください。空の本文のまま終わると Gemini/Antigravity が生成エラーとして扱い、再試行が連続して失敗します。その文は silent として折りたたまれ、通知されません。
{{else}}Call interaction_answer using the card origin's machine and session_id below, and give a brief reason. {{if .Approval}}Set allow to true to approve or false to deny.{{else}}Use answers for each chosen option, or free text when no options are offered.{{end}} A plain-text reply leaves the card pending. After handling it, call supervision_finish with visibility="silent"; once its result returns, still output one very short closing sentence restating the outcome, then stop. Never end on an empty final reply: Gemini/Antigravity discards it as a generation error and the retries fail. That sentence is folded with the silent record and is not pushed.
{{end -}}
{"interaction_id":{{printf "%q" .InteractionID}},"machine":{{printf "%q" .Machine}},"session_id":{{printf "%q" .SessionID}},{{if .Approval}}"allow":true{{else}}"answers":{"<question>":"<option>"}{{end}},"reason":"<reason>"}
{{- end}}
{{- end}}
