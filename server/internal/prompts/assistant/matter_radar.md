{{if eq .Language "日本語"}}進行中 {{.Matters}} 件、引き継ぎ漏れ {{.Violations}} 件、引き継ぎ遅延 {{.Overdue}} 件、バックグラウンド作業 {{.Jobs}} 件（警告 {{.Alerts}} 件）{{else if or (eq .Language "中文") (eq .Language "简体中文") (eq .Language "zh-Hans") (not .Language)}}活跃事项 {{.Matters}}，无载体 {{.Violations}}，交接超时 {{.Overdue}}，后台作业 {{.Jobs}}（告警 {{.Alerts}}）{{else}}Open matters {{.Matters}}, unassigned {{.Violations}}, overdue handoffs {{.Overdue}}, background jobs {{.Jobs}} (alerts {{.Alerts}}){{end}}
{{- if or .PrivateViolations .PrivateOverdue .PrivateAlerts}}
{{if eq .Language "日本語"}}非公開スペース内の件数{{else if or (eq .Language "中文") (eq .Language "简体中文") (eq .Language "zh-Hans") (not .Language)}}其中私密空间{{else}}Of which private{{end}} · violations={{.PrivateViolations}} overdue={{.PrivateOverdue}} alerts={{.PrivateAlerts}}{{end}}
{{- range .Items}}
- {{.Kind}} {{.ID}} {{printf "%q" .Title}} · {{.Owner}}{{with .Destination}} → {{.}}{{end}} · {{.State}}{{with .Reason}} ({{.}}){{end}} · {{.Minutes}}m{{end}}
