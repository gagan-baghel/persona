---
name: persona-settings
description: Use when asked to find, read, change, copy, or reset any Persona setting.
---

# Persona settings

Read only the matching reference.

| Intent | Reference |
| --- | --- |
| General, Appearance, Notifications, Shortcuts | [Preferences](references/preferences.md) |
| Assistant, Memory, Knowledge, Automation, Permissions | [Intelligence](references/intelligence.md) |
| Models, Agents, Integrations | [Capabilities](references/capabilities.md) |
| Modules, Devices, Hub, Labs | [System](references/system.md) |
| Copy between assistants, change a device preference, recover the Web UI, or reset a key | [Assistants and devices](references/multi-assistant-and-device.md) |

Call `persona_settings` on demand. If it isn't exposed, use the runtime's tool search by name.
Start with `action=list`, a narrow `query`, and an optional catalog `category`. Pass the exact returned `key` to `action=get`.
Change only what the user asks. Use the key's listed actions and values.
Use `action=batch` for one confirmation of several settings, including `tasks.trust`. Put actions in `changes` and omit single-item fields.

Never ask for passwords, keys, or tokens in chat.
Require the owner's phone confirmation card for outward-facing, credential, irreversible, and reset changes.
The `autonomous` tier can skip cards for non-sensitive changes with an audit entry for each.
Credentials and escalation to `autonomous` always need phone confirmation.
Wait for the result before reporting a change.
