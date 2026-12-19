List computers' status, resources, agents, launcher failures and builds (over 30s stale; nulls have reasons, do not infer/rank). With detail="launch", returns each online computer's runnable runtimes, channels and models (optional machine_id).{{template "shared/mcp_language" .}}

```json
{"type":"object","properties":{"detail":{"type":"string","enum":["launch"]},"machine_id":{"type":"string"}}}
```
