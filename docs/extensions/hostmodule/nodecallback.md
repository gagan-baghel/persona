# Node Extension Hub Callbacks

This document defines the shared policy, host-bound authority model, and wire contract for machine extensions calling approved hub methods through the node relay (`plugin.node.hub_call`).

Schema contract: [`schema/extension/hostmodule/nodecallback.schema.json`](../../../schema/extension/hostmodule/nodecallback.schema.json).

## Default-Off Posture

Non-legacy node callbacks are **disabled by default**:

- Legacy knowledge-base callbacks remain enabled with their existing wire format, allowlist, and scopes.
- Version 1 opt-in migration adds only `storage.get`, `storage.list`, and `storage.transaction`.
- Enabling the opt-in switch requires an explicit manager call (`SetNodeCallbackStorageEnabled(true)`) and matching `PluginNodeStart.CallbackMethods` on the node start spec.
- When the switch is off, `PluginNodeStart.CallbackMethods` is omitted on the wire and `storage.*` callbacks return `unknown_method`.

## Closed `NodeSafe` Method Policy

`NodeSafe` is an explicit closed set shared between `server/internal/extmgr/nodecallback` and `server/internal/proto`. Hub-side extension permissions never implicitly mark a method `NodeSafe`.

### Legacy KB callbacks (always active, unchanged)

| Method | Required Scope |
| --- | --- |
| `kb.list`, `kb.get`, `kb.day`, `kb.search`, `kb.recent`, `kb.owner` | `kb.read` |
| `kb.update`, `kb.put_recording`, `kb.put_doc` | `kb.write` |
| `kb.put_speaker_turns` | `kb.put_speaker_turns` |
| `kb.read_recording_audio` | `kb.read_recording_audio` |
| `kb.ack_recording_audio` | `kb.ack_recording_audio` |
| `kb.regenerate_recap` | `kb.regenerate_recap` |

### V1 opt-in storage callbacks (default off)

| Method | Required Scope |
| --- | --- |
| `storage.get` | `storage` (public runtime + granted `permissions.storage`) |
| `storage.list` | `storage` (public runtime + granted `permissions.storage`) |
| `storage.transaction` | `storage` (public runtime + granted `permissions.storage`) |

### Permanently excluded from `NodeSafe`

The following capability families are never marked `NodeSafe`, regardless of grants or opt-in switches, and are always rejected as `unknown_method` on both the node relay and the hub router:

- **Credential broker**: `secrets.*`, `connector.secrets.*`, `connector.credentials.gh_token`, `lark_tokens.*`.
- **Other machines and device relay**: `nodes.call`, `machines.*`, `browser.*`, `device.relay.*`.
- **Agent control, assistant, and host CLI**: `assistant.*`, `model.complete`, `cli.call`, `review.run`, `activity.read`, `style.*`, `transcription.*`.
- **Cross-extension and hub-internal methods**: `extension.call`, `kb.extension_*`, `kb.forget`, `hub.context`, `notify.compat`, `sent.record`, `quota.http`, `gateway.*`, `usage.*`.
- **Non-v1 storage methods**: `storage.request`, `storage.queue.*`, `storage.blob.*`.

## Host-Bound Authority and Machine-Bound Storage Runs

Machine extensions have no `hub_api` URL and no hub token. Every authority input is bound by the host, never accepted from guest parameters:

1. **Machine**: taken solely from the authenticated node connection on the manager, never a payload field.
2. **Installation and identity revision**: verified against `extension.Registry.SnapshotExact` and `nodeRevisionActive`. Upgrades, reinstalls, disables, or renames immediately invalidate stale revisions.
3. **Process run**: populated by the node host from `host.InvocationRun(ctx)` on non-legacy callbacks (and omitted on legacy KB callbacks).
4. **Lease**: enforced on both the node relay (synchronous lease check before forwarding) and the hub router (host-tracked lease deadline and `lease_expired` state).
5. **Machine-bound storage run**: for v1 storage callbacks, the hub derives a deterministic length-prefixed SHA-256 run token (`node:<40 hex chars>`) over `(machine_id, storage_key, installed_at, effective_revision, process_run)`. Two machines, two installations, stale revisions, or restarted processes never share a storage run token, and `storage.Scope.Run` is enforced atomically in the storage backend.
6. **Optional lifecycle guard**: attaching a `hostmodule.Guard` fences admitted calls by active generation, live permission grants, cancellation on disable/revoke, and fail-closed audit recording.

## Admission Order

Every relayed callback passes through these ordered checks before parameter decoding or backend execution:

1. **Closed-set method policy**: reject non-`NodeSafe` or disabled opt-in methods with `unknown_method`.
2. **Host identity and selection**: verify known machine, active installation, matching revision, enabled state, and `nodeRunsOn`.
3. **Host lease**: reject expired leases (and missing leases for non-legacy callbacks) with `permission_denied`.
4. **Scope check before parameters**: verify required KB scope or public-runtime storage grant before touching or validating `params`. Unauthorized calls with malformed or schema-invalid parameters still fail with `permission_denied`, never `invalid_params`.
5. **Host run and optional guard admission**: derive machine-bound storage run and execute under `hostmodule.Guard` when configured.
6. **Parameter validation and execution**: validate method parameters and dispatch to the shared hub handler (`extensionKBCall` or `nodeStorageCall`).

## Legacy KB Wire Compatibility

Legacy KB callbacks keep the exact `plugin.node.hub_call` JSON structure (`identity_revision`, `id`, `method`, optional `params`). The optional `run` field is omitted on all legacy KB calls, and `PluginNodeStart.callback_methods` is omitted when the v1 storage opt-in is off.
