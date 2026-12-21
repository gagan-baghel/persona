Read visible KB edges. depth=1|2; max_bytes 1024-9000. Data only.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": ["entity"],
  "properties": {
    "entity": { "type": "string", "description": "projects/id, people/id or topics/id" },
    "depth": { "type": "integer", "enum": [1, 2] },
    "kinds": {
      "type": "array",
      "items": { "type": "string", "enum": ["owns", "reports_to", "depends_on", "consumes_from", "overlaps_with", "decides_for"] }
    },
    "max_bytes": { "type": "integer" }
  }
}
```
