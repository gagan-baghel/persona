{{range .}}
- {{.Name}}{{with .Aliases}} ({{join . ", "}}){{end}}{{with .OneLine}}: {{.}}{{end}}{{with .Pinned}}; confirmed facts (read-only, authoritative): {{.}}{{end}}{{else}}(none yet){{end}}
