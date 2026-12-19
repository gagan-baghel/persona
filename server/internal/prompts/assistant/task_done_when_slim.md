{{- if .Criteria -}}
{{if eq .Language "日本語"}}受け入れ条件{{else if .Language}}Acceptance criteria{{else}}验收条件{{end}}
{{range .Criteria}}- {{.}}
{{end -}}
{{- end -}}
{{- if eq .Language "日本語"}}各条件の結果と証拠を報告してください。{{else if .Language}}Report the outcome and evidence for each criterion.{{else}}逐项报告验收结果和证据。{{end -}}
