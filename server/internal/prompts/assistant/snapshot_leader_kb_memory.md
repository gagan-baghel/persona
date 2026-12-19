{{if eq .Language "日本語"}}- この方向のプロジェクト記録・教訓（{{.Project}}）：{{range .Entries}}
  - {{.Text}}{{end}}{{else if .Language}}- Direction project decisions, pitfalls & lessons ({{.Project}}):{{range .Entries}}
  - {{.Text}}{{end}}{{else}}- 本方向项目的决策、踩坑与经验（{{.Project}}）：{{range .Entries}}
  - {{.Text}}{{end}}{{end}}
