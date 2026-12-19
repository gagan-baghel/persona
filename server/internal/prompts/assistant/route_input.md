First message:
{{.Sentence}}

Existing supervisors (id: name):{{range .Leaders}}
- {{.ID}}: {{.Title}}{{with .Project}} (project {{.}}){{end}}{{else}}
- none{{end}}

Projects in the knowledge base:{{range .Projects}}
- {{.}}{{else}}
- none{{end}}
