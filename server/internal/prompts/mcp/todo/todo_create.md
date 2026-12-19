Record work/reminders; run via task_plan. Reuse the original to-do for the same delivery. Set part_of to the matter root for separate acceptance and after only for start prerequisites. Open title/due duplicates reuse the existing to-do. Repository bindings need IDs and revision.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": [
    "title"
  ],
  "properties": {
    "title": {
      "type": "string",
      "description": "One-line task in user's language."
    },
    "notes": {
      "type": "string",
      "description": "Details."
    },
    "topic_message_id": {
      "type": "string",
      "description": "Lark message ID."
    },
    "due": {
      "type": "string",
      "description": "YYYY-MM-DD, YYYY-MM-DD HH:MM, RFC3339, or 2h/3d."
    },
    "remind": {
      "type": "string",
      "description": "Future time/30m/2h/1d; only if asked/urgent."
    },
    "priority": {
      "type": "string",
      "enum": [
        "high",
        "normal",
        "low"
      ],
      "description": "Default normal."
    },
    "kind": {
      "type": "string",
      "enum": [
        "todo",
        "concern"
      ],
      "description": "todo (default); concern (main only, closes via concern_report)."
    },
    "audience": {
      "type": "string",
      "enum": [
        "human",
        "autonomous"
      ],
      "description": "human/autonomous."
    },
    "direction_id": {
      "type": "string"
    },
    "conversation_id": {
      "type": "string",
      "description": "Conversation ID or self."
    },
    "waiting_kind": {
      "type": "string",
      "enum": [
        "owner_decision",
        "owner_action",
        "external"
      ]
    },
    "waiting_on": {
      "type": "string",
      "maxLength": 500,
      "description": "Waited-on target (needs waiting_kind)."
    },
    "project": {
      "type": "string",
      "description": "KB slug/name."
    },
    "part_of": {
      "type": "string",
      "description": "Parent request ID."
    },
    "after": {
      "type": "array",
      "items": {
        "type": "string"
      },
      "description": "To-dos to finish first."
    },
    "repository_bindings": {
      "type": "object",
      "required": [
        "catalog_revision",
        "repositories"
      ],
      "properties": {
        "catalog_revision": {
          "type": "integer",
          "minimum": 0
        },
        "repositories": {
          "type": "array",
          "maxItems": 20,
          "items": {
            "type": "object",
            "required": [
              "repo_id"
            ],
            "properties": {
              "repo_id": {
                "type": "string"
              },
              "directory_alias": {
                "type": "string"
              },
              "requested_ref": {
                "type": "object",
                "description": "default: no value; branch/tag/commit/ref: a value.",
                "properties": {
                  "kind": {
                    "type": "string",
                    "enum": [
                      "default",
                      "branch",
                      "tag",
                      "commit",
                      "ref"
                    ]
                  },
                  "value": {
                    "type": "string",
                    "minLength": 1
                  }
                },
                "additionalProperties": false,
                "required": [
                  "kind"
                ]
              },
              "links": {
                "type": "array",
                "items": {
                  "type": "object",
                  "description": "url alone, or kind+number.",
                  "properties": {
                    "url": {
                      "type": "string",
                      "minLength": 1
                    },
                    "kind": {
                      "type": "string",
                      "enum": [
                        "issue",
                        "pull_request"
                      ]
                    },
                    "number": {
                      "type": "string",
                      "pattern": "^[1-9][0-9]{0,19}$"
                    },
                    "title": {
                      "type": "string",
                      "description": "Plain title; ≤1024 bytes.",
                      "maxLength": 1024
                    }
                  },
                  "additionalProperties": false
                },
                "maxItems": 50
              }
            },
            "additionalProperties": false
          }
        }
      },
      "additionalProperties": false
    }
  }
}
```
