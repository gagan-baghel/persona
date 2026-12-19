{{if eq .Language "zh-Hans"}}… 另省略 {{.Count}} 条未结待办{{else if eq .Language "ja"}}… 他 {{.Count}} 件の未完了タスクを省略{{else}}... ({{.Count}} more open to-dos omitted){{end}}
