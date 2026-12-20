Create/edit routine (`id`: list_followups). `time`+`weekdays` or 5-field `cron` in the user's zone (>=5m; aliases; 0/7=Sun; Vixie OR; no seconds/@every/TZ=; check next runs).{{if .Sota}}

Use `every` (5m–7d) for interval follow-ups or `at` for a one-off with advanced options. `stall_policy`, `new_conversation` and `wake_on` select that path, which needs a prompt and time, interval or cron rule. Edit by `id` or set a clock time with `time` and optional `weekdays`.{{end}}

Inherits Main launcher/model/effort (or `tier`). `fresh_each_run`: separate run chat + note. `todo_id`: supervised to-do (""=clear; tracks progress/stalls). `page_id`: immutable dashboard; options enforced. Recurring writes need a card unless `user_requested` (verified) or `autonomous`; pause/delete need none. To explicitly clear a current radar alert after resolving it, call with only `id`, the row's `ack_alert` value and an optional `ack_note`; only the responsible supervisor may acknowledge it, and later occurrences alert again.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "properties": { {{- if .Sota}}
    "at": { "type": "string", "description": "RFC3339 or a delay such as 30m; can set the first run of an interval" },
    "every": { "type": "string", "description": "Interval 5m–7d; the first wake is after one interval" },
    "stall_policy": { "type": "string", "enum": ["ask", "keep_waiting"], "description": "Keep waiting only on an external dependency for at most 72h; requires todo_id" },
    "new_conversation": { "type": "boolean", "description": "Run the follow-up in its own conversation" },
    "wake_on": {
      "type": "object",
      "description": "One-off: wake on a chat reply or at the fallback time",
      "required": ["source", "chat"],
      "properties": {
        "source": {"type": "string", "enum": ["lark", "larkx", "larkcli", "whatsapp"]},
        "chat": {"type": "string"},
        "thread": {"type": "string"},
        "from": {"type": "array", "items": {"type": "string"}, "description": "Senders; required for groups"}
      }
    },{{end}}
    "todo_id": {
      "type": "string"
    },
    "page_id": {
      "type": "string",
      "description": "pg_ page"
    },
    "fresh_each_run": { "type": "boolean" },
    "user_requested": {
      "type": "boolean",
      "description": "server-verified; owner asked this turn"
    },
    "id": {
      "type": "string"
    },
    "tags": { "type": "array", "items": { "type": "string", "maxLength": 64 }, "maxItems": 16, "description": "Trim; dedupe in order; omit=keep, []=clear." },
    "title": {
      "type": "string"
    },
    "prompt": {
      "type": "string"
    },
    "time": {
      "type": "string",
      "description": "HH:MM (24h)"
    },
    "weekdays": {
      "type": "array",
      "items": {
        "type": "integer",
        "minimum": 1,
        "maximum": 7
      },
      "description": "1=Mon-7=Sun; omit=daily"
    },
    "cron": {
      "type": "string",
      "description": "5-field cron or @hourly/@daily/@weekly/@monthly/@yearly"
    },
    "enabled": {
      "type": "boolean"
    },
    "report": {
      "type": "boolean",
      "description": "daily north-star lines"
    },
    "push": {
      "type": "string",
      "enum": ["every", "asked"],
      "description": "asked=watches only (default); every=push/run"
    },
    "inbox": {
      "type": "string",
      "enum": ["off", "worthy", "every"],
      "description": "off (default)/worthy/every"
    },
    "inbox_source": {
      "type": "string",
      "maxLength": 24,
      "description": "label (\"\"=Scheduled Tasks; omit=keep)"
    },
    "inbox_folder": {
      "type": "string",
      "description": "folder (\"\"=default; omit=keep)"
    },
    "delivery": {
      "type": ["object", "null"],
      "description": "Feishu result thread (ids from context); omit=DM",
      "required": ["channel", "chat_id", "thread_id"],
      "properties": {
        "channel": { "type": "string", "enum": ["feishu"] },
        "chat_id": { "type": "string", "description": "oc_ chat id" },
        "thread_id": { "type": "string", "description": "omt_ thread or om_ root" }
      }
    },
    "run_if": {
      "type": ["object", "null"],
      "description": "owner-approved pre-run shell check (0 runs/1 skips; null removes)",
      "properties": {
        "command": {"type": "string", "maxLength": 4096},
        "timeout_s": {"type": "integer", "minimum": 1, "maximum": 60, "default": 30},
        "on_error": {"type": "string", "enum": ["run", "skip"], "default": "run"}
      },
      "required": ["command"],
      "additionalProperties": false
    },
    "until": {
      "type": ["string", "null"],
      "description": "RFC3339 or 30m/2h/1d; null clears"
    },
    "catch_up_window_minutes": {
      "type": "integer",
      "minimum": 0,
      "maximum": 1440,
      "description": "daily/cron: max late minutes (0=30m; 30-1440); one latest run only; omit=keep"
    },
    "launcher": {
      "type": "string",
      "description": "own launcher; empty=Main"
    },
    "model": {
      "type": "string",
      "description": "model id; empty=default"
    },
    "effort": {
      "type": "string",
      "enum": ["low", "medium", "high", "xhigh", "max"]
    },
    "tier": {
      "type": "string",
      "description": "role; replaces launcher/model/effort"
    },
    "ack_alert": {
      "type": "string",
      "description": "clear this current radar alert_id; requires id and no routine changes"
    },
    "ack_note": {
      "type": "string",
      "maxLength": 300,
      "description": "optional audit note for ack_alert"
    }
  }
}
```
