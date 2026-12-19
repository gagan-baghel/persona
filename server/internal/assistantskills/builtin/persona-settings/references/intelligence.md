# Intelligence

These pages can share the same tool category. Use `{"action":"list","category":"assistant","query":"memory_dreaming"}` for a setting in the `assistant` catalog. `category` and `query` apply only to `list`. Narrow searches by topic and use the exact key returned for `get` and `set`.

| Setting | Where to look |
| --- | --- |
| Assistant | Profile and chat behavior. Search for `assistant.notes` to read or change About me. Read the existing text before replacing it. |
| Memory | Saved prompts, memory, and task lessons. Search for `assistant.memory_dreaming` or `assistant.task_lessons`. |
| Knowledge | Knowledge organization and visibility. Search for `assistant.kb_topics`. Use Knowledge in Settings for controls absent from the catalog. |
| Automation | Routines and automatic supervision. Search for `assistant.auto_supervision_mode`. Individual routines and follow-ups use their own tools. |
| Permissions | Read-only mode, outward confirmation, communication, and standing authorizations. Search for `assistant.readonly_mode`, `assistant.agent_communication`, or `assistant.standing_authorizations`. The Settings route calls this page `safety`. |

For an owner approval, explain the proposed change in plain language. Pass `reason` when useful and `user_quote` only when you have the owner's exact words. Changes to standing authorizations run from the main conversation at the current revision with the owner's phone approval. Preserve unchanged grants by ID. To replace a grant, remove it and add the replacement without its old ID. Use the requested machine, absolute directory, actions, and verifiable conditions to keep the scope exact. Use Settings to revoke grants. Tool permissions still require their own approval.

For an Agent communication grant, first enable `assistant.agent_communication` with the owner's approval; the switch defaults off and enabling it creates no grant. Then replace `assistant.standing_authorizations` at its current revision, retaining every unchanged grant. Add `messages={channel,identity:"user"|"bot",scenario:"assistant_message",target:"agent_communication",delegation:{machine_id,session_id,todo_id?,recipients:["exact ID"],topic,expires_at,allow_groups:false,allow_everyone:false}}`, with `actions:["send"]`, `reversible:true`, no conditions, and empty `machine_id`/`directory`. `expires_at` is RFC 3339 within 24 hours; a task binding also ends at task completion or detachment. `target:"agent_communication"` is a required compatibility sentinel, not a destination. Recipients are exact IDs from `delegation.recipients`; groups and everyone mentions need their explicit flags. Only the main conversation may propose this. After approval, the coding Agent lists and uses its grants with `agent_communication`.
