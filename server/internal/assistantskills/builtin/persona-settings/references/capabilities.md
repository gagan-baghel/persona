# Capabilities

| Setting | Where to look |
| --- | --- |
| Models | Providers, model groups, and profiles. Search `model_config` for group bindings or `model_profiles` for profile settings. Set up provider credentials in Settings. |
| Agents | Runtime and launcher settings. Search `agents` for directory rules such as `agents.blocked_claude_dirs` and `agents.blocked_codex_dirs`, or `execution` for discovered external launcher opt-in (`execution.discovered_opt_in`). Use the Agents settings page for launcher controls absent from the catalog. |
| Integrations | Extensions, connectors, and mail accounts. Search `extension` for extension settings or `mail.accounts` for mail. Use the integration's Settings page for sign-in. |

For a model group, list with `{"action":"list","category":"model_config","query":"translate"}`. Get the returned key, such as `model_config.translate`, to see its binding and compatible `purpose.provider_ids`. If requested, `test` with a listed provider ID as `value` checks the connection. `set` with a listed provider ID requests a change and clears the group's previous model, effort, and permission mode.

Get `assistant.capability_usage` for the main chat's last seven days of calls, its always-loaded context budget, and each item's pin or fold recommendation. Get `assistant.capability_pinning` for current overrides. To change one, set that key with `value={"kind":"tool","name":"example_tool","mode":"pinned"}`. Use kind `mcp_server` for a Persona-managed external server or `skill` for a shared skill. Modes are `default`, `pinned`, and `folded`. Omit `scene` for all eligible conversations and for managed external servers. External server overrides apply at Assistant startup or resume. Use `{"reset_all":true}` to clear all overrides. The owner's phone confirms each write. To undo a change, submit the returned `restore` call for approval.

Get `assistant.sota_tool_surface` to see the saved and effective tool modes and their source. Set it to `"compact"` or `"legacy"` with the owner's confirmation. It applies to the main chat and, when the status includes `includes_directions: true`, direction chats. If `manager.json` explicitly sets `assistant.sota_tool_surface`, the operator's value wins and this tool cannot edit the mode until the override is removed. `assistant.load_all_tools` pauses compact mode. The returned `restore` call checks the saved mode before undoing a change.

Use a catalog entry's supported `add` or `remove` action for individual items. `remove` uses the item's `id` from `get`. Use the owner's phone card for credential fields and report only the outcome.
