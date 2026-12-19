# Delegating within a space

For Agents that report only to this space, check the target computer's bindings, roles and presets with
`a2a_sessions(presets: true)`. When collaboration roles are enabled, select the best matching worker handle in `tier` or omit it to use the
default role. Persona tries its ordered fallback configurations on the selected computer. With roles disabled,
`tier` is a preset shortcut.

Dispatch with `a2a_send` using `machine_id` and the project's `cwd`, then check `a2a_get`. With roles enabled, set `model`, `effort`, or `speed` only if explicitly requested by the user. Respect the requested capability. Pass a requested model verbatim in `model`. If the computer cannot run it, use the options in the error to retry with the same role, model, and scope.

Follow the role contract: `delegation_mode: prefer` may leave one-turn work in this chat, while `always` hands it to that role's Agent. A `readonly: true` role is a hard boundary and refuses a write request; do not retry it with a write permission.
