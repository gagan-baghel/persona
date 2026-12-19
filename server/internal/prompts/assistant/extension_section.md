<!-- plugin {{.Extension}} section {{.Section}} -->
{{if eq .Lang "en"}}From the extension “{{.Name}}” the user installed:{{else if eq .Lang "ja"}}ユーザーがインストールした拡張機能「{{.Name}}」より：{{else}}以下来自用户安装的扩展「{{.Name}}」：{{end}}
{{.Body}}
