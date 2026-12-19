Reconcile (mark done) or undo an Inbox item with optimistic version locking, auditable evidence, a follow-up watermark check, and reply-obligation safety guards. Use `action: "done"` (default) only when the underlying matter is already resolved and no external reply is still owed: supply `item_id`, the item's current `version`, a concise `reason`, an `http(s)` `evidence_url` or `evidence_ref`, and an RFC 3339 `resolved_at` timestamp at or after the item's latest message time. Reconciliation fails closed if the item changed, newer messages arrived after `resolved_at`, a handling turn or suggestion is active, or an external reply is still owed. Use `action: "undo"` with `item_id` (and optional `reconcile_id` from the `undo` handle) to reopen a reconciled item.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": ["item_id"],
  "properties": {
    "action": {
      "type": "string",
      "enum": ["done", "undo"],
      "description": "Operation to perform: done (default) or undo"
    },
    "item_id": {
      "type": "string",
      "description": "Inbox item id"
    },
    "version": {
      "type": "string",
      "description": "Expected optimistic-lock version of the item (required for done)"
    },
    "reason": {
      "type": "string",
      "description": "Auditable single-line reason why the item is resolved (required for done)"
    },
    "evidence_url": {
      "type": "string",
      "description": "Auditable http(s) evidence URL proving resolution (evidence_url or evidence_ref is required for done)"
    },
    "evidence_ref": {
      "type": "string",
      "description": "Auditable single-line external reference proving resolution (evidence_url or evidence_ref is required for done)"
    },
    "resolved_at": {
      "type": "string",
      "description": "RFC 3339 timestamp when resolution occurred; must be at or after the item's latest message timestamp (required for done)"
    },
    "reconcile_id": {
      "type": "string",
      "description": "Chain entry id returned in undo when reversing a specific reconciliation"
    }
  }
}
```
