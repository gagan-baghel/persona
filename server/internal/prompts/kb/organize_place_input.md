{{range .Topics}}# Topic {{.Slug}}: {{.Name}}{{with .Note}} ({{.}}){{end}}
## Subtopics
{{range .Nodes}}[{{.N}}] {{.Path}} · {{.Points}} points{{if .Folded}} (+{{.Folded}} subtopics, {{.FoldedPoints}} points, not listed){{end}}
{{range .Samples}}    · {{.}}
{{end}}{{end}}## New points at the root
{{range .New}}- {{.ID}} [{{.Kind}}] {{.Text}}
{{end}}
{{end}}
