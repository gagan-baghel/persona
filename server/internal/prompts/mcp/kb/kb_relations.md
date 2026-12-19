Modify KB edges in a known writable space. to=kind/id; owns/decides people->project/topic, reports_to people->person, depends_on project->project/topic, consumes_from project->project, overlaps_with same kind. Agent cannot replace human.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": ["kind", "id"],
  "properties": {
    "kind": { "type": "string", "enum": ["projects", "people", "topics"] },
    "id": { "type": "string" },
    "relations_add": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["kind", "to"],
        "properties": {
          "kind": { "type": "string", "enum": ["owns", "reports_to", "depends_on", "consumes_from", "overlaps_with", "decides_for"] },
          "to": { "type": "string", "description": "target kind/id" },
          "weight": { "type": "integer" },
          "basis": { "type": "string", "description": "one line, <=160 bytes" },
          "source": { "type": "string" }
        }
      }
    },
    "relations_remove": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["kind", "to"],
        "properties": {
          "kind": { "type": "string", "enum": ["owns", "reports_to", "depends_on", "consumes_from", "overlaps_with", "decides_for"] },
          "to": { "type": "string", "description": "target kind/id" }
        }
      }
    }
  }
}
```
