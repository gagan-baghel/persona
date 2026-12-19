# System

| Setting | Where to look |
| --- | --- |
| Modules | Optional features and their settings. List with `{"action":"list","category":"modules"}` and get the `modules` key before proposing a change. Preserve other module selections. The change takes effect when the manager next starts. |
| Devices | Paired devices and computers. Open Devices in Settings for pairing, removal, and device management. |
| Hub | Hub status, version, update, and recovery. Open Hub in Settings for controls absent from the catalog. |
| Labs | List with `{"action":"list","category":"labs"}`, then get or set the exact `labs.<id>` key. The catalog and get result show the current value, default, tier, and reversibility. Terminal rendering and local output are device-local and managed in Settings. |

Use the catalog's exact key and advertised actions for shared changes. Identify the assistant, hub, or device affected and explain when the change takes effect. For a risky change use the setting owner's phone card, or direct the owner to its Settings control when the tool cannot request it.

In Settings under Safety approvals, the owner can let the Assistant change reversible settings directly. The switch
`assistant.auto_approve_reversible_settings` is off by default. Changes to the switch itself, `labs.visual_answers_lane2b`,
and `labs.workspace_checkpoint_rewind` always need the owner's explicit confirmation.
`features.channel` sets how early this assistant turns on new features: `stable` or `beta` (`dev` is chosen in Labs).
Moving back to `stable` follows the switch; moving to `beta` always needs the owner's confirmation, and its card lists
the features it turns on.

With the switch enabled, Tier 1 Labs changes are recorded in decision history with the original saved value. To undo
one, use the exact restore arguments in that decision, including an unset value when recorded. Read the current value
before retrying after a conflict.
