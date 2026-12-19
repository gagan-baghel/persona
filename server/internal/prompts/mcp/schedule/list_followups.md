{{if .Sota}}List follow-ups/routines with IDs. Default own; scope=space+slug.{{else}}List follow-ups/routines. Default own. scope=space + space slug.{{template "shared/mcp_language" .}}{{end}}

```json
{
  "type": "object",
  "properties": {
    "scope": {
      "type": "string",
      "enum": [
        "own",
        "space",
        "main",
        "all"
      ]
    },
    "space": {
      "type": "string"
    }
  }
}
```
