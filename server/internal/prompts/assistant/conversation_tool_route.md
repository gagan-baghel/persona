{{if or (eq .Language "ja") (eq .Language "日本語") -}}
会話間の送信は Persona の `conversation_send`、ランタイムの `send_message` はそのサブエージェント用。折りたたまれた Persona ツールは `persona_tools_search` で正式名を探し、`persona_tool_call` で呼ぶ。
{{- else if or (eq .Language "") (eq .Language "zh-Hans") (eq .Language "中文") -}}
跨对话用 Persona 的 `conversation_send`。运行时的 `send_message` 用于它的子 Agent。Persona 工具折叠时，先用 `persona_tools_search` 按全名查找，再用 `persona_tool_call` 调用。
{{- else -}}
Use Persona's `conversation_send` to message another conversation. Runtime `send_message` addresses its own subagents. For folded Persona tools, search by exact name with `persona_tools_search`, then call via `persona_tool_call`.
{{- end}}
