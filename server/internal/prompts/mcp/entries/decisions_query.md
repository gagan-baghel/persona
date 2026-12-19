{{if eq .Lang "ja"}}channel auto|work|portrait|life|people|all。project は原則 work。scope.personal はプロフィール優先。tag=space:slug{{else if eq .Lang "en"}}channel auto|work|portrait|life|people|all. project defaults to work. scope.personal favors portraits. tag=space:slug{{else}}channel auto|work|portrait|life|people|all project→work scope.personal→portrait tag=space:slug{{end}}{{if ne .Lang "en"}}{{template "shared/mcp_language" .}}{{end}}

```json
{"type":"object","properties":{"after":{"type":"string"},"limit":{"type":"integer"},"by":{"type":"string"},"trust":{"type":"string"},"status":{"type":"string"},"tag":{"type":"string"},"project":{"type":"string"},"channel":{"type":"string"},"scope":{"type":"object"},"domain":{"type":"string","enum":["work","life","health","general"]},"layers":{"type":"array","items":{"type":"string","enum":["interaction_rule","domain_principle","stance","portrait","fact"]}}},"additionalProperties":false}
```
