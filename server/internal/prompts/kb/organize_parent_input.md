# New topics
{{range .New}}- {{.Slug}}: {{.Name}}{{with .Note}} ({{.}}){{end}}
{{range .Points}}    · {{.}}
{{end}}{{end}}
# Existing topics
{{range .Parents}}- {{.Slug}}: {{.Name}}{{with .Note}} ({{.}}){{end}} · {{.Children}} topics under it
{{end}}
