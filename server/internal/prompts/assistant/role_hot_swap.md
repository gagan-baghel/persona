(Persona collaboration role handoff: {{.FromRole}} → {{.ToRole}}, stage {{.Index}}/{{.Total}}. Keep this workspace and your permission ceiling; take over in this session. Write replies and findings in {{or .Language "Simplified Chinese"}} unless the user requests another language. Preserve quotations, identifiers and protocol values.
{{if .Summary}}What the previous stage concluded: {{.Summary}}
{{end}}{{if .Findings}}What still needs handling: {{.Findings}}
{{end}}{{if .Reason}}Why the role changed: {{.Reason}}
{{end}})
{{.Prompt}}
