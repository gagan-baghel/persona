Split an open to-do atomically. Children inherit direction_id and project and record split_from. Use only for an explicit split.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": [
    "id",
    "children"
  ],
  "properties": {
    "id": {
      "type": "string",
      "description": "Open source to-do ID."
    },
    "children": {
      "type": "array",
      "minItems": 1,
      "maxItems": 20,
      "items": {
        "type": "object",
        "required": [
          "title"
        ],
        "properties": {
          "title": {
            "type": "string",
            "description": "Short child title."
          },
          "notes": {
            "type": "string",
            "description": "Optional details."
          },
          "priority": {
            "type": "string",
            "enum": [
              "high",
              "normal",
              "low"
            ],
            "description": "normal when omitted."
          },
          "after_indices": {
            "type": "array",
            "items": {
              "type": "integer",
              "minimum": 0
            },
            "description": "Zero-based indices of prerequisite children in this batch. No cycles."
          },
          "after": {
            "type": "array",
            "items": {
              "type": "string"
            },
            "description": "IDs of existing prerequisite siblings."
          },
          "move_blocker_ids": {
            "type": "array",
            "items": {
              "type": "string"
            },
            "description": "Move these active blockers from the source."
          },
          "copy_repo_links": {
            "type": "boolean",
            "description": "Copy source repository links as references."
          }
        },
        "additionalProperties": false
      }
    }
  },
  "additionalProperties": false
}
```
