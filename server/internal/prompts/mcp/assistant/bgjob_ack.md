Acknowledge your current incident, or snooze until an RFC 3339 time within 24 hours.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": [
    "job_id"
  ],
  "properties": {
    "job_id": {
      "type": "string"
    },
    "incident_seq": {
      "type": "integer"
    },
    "until": {
      "type": "string"
    },
    "note": {
      "type": "string"
    }
  },
  "additionalProperties": false
}
```
