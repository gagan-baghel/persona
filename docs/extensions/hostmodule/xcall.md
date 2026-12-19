# Cross-extension versioned JSON-RPC services (`xcall`)

`xcall` is an opt-in host module for authenticated, schema-validated, generation-fenced JSON-RPC calls between hub-hosted extensions.

It builds on the host module invocation guard (`server/internal/extension/hostmodule` and `server/internal/extmgr/hostmodule`) and leaves legacy raw HTTP forwarding (`extensions.call:<id>` under `/api/v1/extensions/<id>/...`) completely unchanged.

## Scope and default-off posture

- **Off by default.** A zero-value or newly constructed `xcall.Router` and `extmgr.XCallHost` start disabled and refuse all registrations and calls with `xcall_disabled`.
- **Legacy HTTP preserved.** Existing `extensions.call:<id>` HTTP routing, `X-Persona-*` caller headers, and scope checks remain untouched.
- **No aggregate cursor.** Read-only cross-source aggregation cursors are out of scope for `xcall`.
- **No automatic retries.** The router executes each admitted call at most once. Requests declared with `side_effect: "external"` are never marked retryable and are never automatically replayed after timeout, disconnect, upgrade, or disable.

## Security and admission boundaries

Every call must satisfy all of the following checks in fail-closed order before the target runtime is invoked:

1. **Hub runtime only (v1).** Only extensions running on the hub runtime (`runtime: "hub"`) may register as callers or invoke `xcall.invoke`. Node callers (`runtime: "node"`) are explicitly refused with `node_caller_refused`.
2. **Host-injected caller identity.** The caller-to-host request (`xcall.invoke`) contains no caller identity fields and rejects unknown fields strictly. The host derives `caller` (`extension`, `runtime`, `generation`, `run`, `version`, `invocation_id`, `depth`) from the authenticated runtime transport and injects it into `xcall.dispatch`.
3. **Explicit dependency and version match.** The caller extension must declare a dependency on the target extension, and the target's active extension version must satisfy the caller's dependency version range. If the request specifies a service version constraint (`version`), the target's declared `service_version` must satisfy it as well.
4. **Explicit service, method, and caller allowlist.** Only explicitly declared services, methods, and per-method `allowed_callers` lists are admitted. Wildcards are not accepted.
5. **Strict request and response schemas.** Every declared method must provide both `request_schema` and `response_schema` as strict JSON object schemas (`additionalProperties` cannot be `true`, duplicate JSON keys and trailing tokens are refused, and payloads are capped at 256 KiB). Invalid requests are refused (`invalid_request`) before reaching the target; invalid responses are refused (`invalid_response`) before reaching the caller.
6. **Cycle and depth bounds.** Direct self-calls and transitive cycles (`A -> B -> A`) are refused with `cycle_detected`. Call chains are bounded to a maximum depth of `4` hops (`depth_exceeded`). The host keeps a bounded in-flight table for every dispatched call and issues an opaque `call_token` on `xcall.dispatch`; a nested `xcall.invoke` that echoes it inherits the real parent frames and deadline only after the host checks that the token is active and bound to the authenticated caller (`extension` + `generation` + `run`). A caller that omits the token while exactly one dispatch is in flight inherits it automatically; omitting it while several dispatches are in flight is refused with `call_token_required`. Forged, stolen, ended or mismatched tokens are refused with `call_token_invalid`. Call chain frames are never trusted from request payloads.
7. **Three-way minimum deadline.** The effective call timeout is `min(caller_timeout, target_declared_timeout, host_cap)` (with `host_cap <= 30000 ms`), further bounded by any earlier parent context deadline. Exceeding the deadline cancels the target context and returns `timeout`.
8. **Generation fencing on upgrade or disable.** Each active target extension is fenced by a monotonic `hostmodule.Guard` generation. Upgrading or disabling the target immediately cancels in-flight invocations and refuses stale generations with `target_fenced`.

## Wire contract

Schema: [`schema/extension/hostmodule/xcall.schema.json`](../../../schema/extension/hostmodule/xcall.schema.json)
Wire definitions: `server/internal/extwire/extension_calls.go`

| Method | Direction | Params | Result |
| --- | --- | --- | --- |
| `xcall.invoke` | Caller extension -> Host | `XCallInvokeParams` | `XCallInvokeResult` |
| `xcall.dispatch` | Host -> Target extension | `XCallDispatchParams` | `XCallDispatchResult` |

`xcall.dispatch` carries an optional host-issued `call_token`; a nested `xcall.invoke` may echo it to continue the same call chain. The token is opaque and carries no caller identity.

### Error codes

| Code | Meaning |
| --- | --- |
| `xcall_disabled` | The `xcall` host module is disabled. |
| `invalid_request` | Malformed envelope, unknown envelope field, invalid bounds, or request schema violation. |
| `invalid_response` | Target returned a payload violating its declared `response_schema`. |
| `node_caller_refused` | A node runtime attempted to register or invoke `xcall` in v1. |
| `dependency_required` | Caller does not declare a dependency on the target extension. |
| `version_mismatch` | Target extension version or service version does not satisfy the caller's constraint. |
| `service_not_found` | Target extension has not declared the requested service. |
| `method_not_found` | Service has not declared the requested method. |
| `caller_not_allowed` | Caller extension is not registered or not listed in the method's `allowed_callers`. |
| `cycle_detected` | Target extension is already present in the active call chain (including self-calls). |
| `depth_exceeded` | Call chain depth exceeded the v1 limit of 4. |
| `timeout` | Effective call deadline expired before the target answered. |
| `target_fenced` | Target or caller generation was retired by an upgrade, disable, or revocation while in flight. |
| `target_unavailable` | Target extension is not active or admission audit failed closed. |
| `handler_failed` | Target handler returned an application error (never auto-retried on external side effects). |
| `call_token_required` | A nested call omitted `call_token` while the caller had more than one in-flight dispatch. |
| `call_token_invalid` | The `call_token` is unknown, ended, or bound to a different authenticated caller. |

## Implementation layout

- `server/internal/extwire/extension_calls.go`: Typed wire contracts, closed enums, bounds, and `buswire.Method` descriptors (`XCallInvokeMethod`, `XCallDispatchMethod`).
- `server/internal/extmgr/xcall/contracts.go`: Contract aliases, structured `CallError`, version constraint matcher, and strict bounded JSON Schema validator.
- `server/internal/extmgr/xcall/router.go`: Default-off `Router` enforcing admission, caller identity injection, depth/cycle limits, three-way deadline clamping, `hostmodule.Guard` generation fencing, and a bounded host-side in-flight table that carries call-chain frames and parent deadlines across the extension process boundary.
- `server/internal/extmgr/extension_xcall.go`: Opt-in manager bridge (`XCallHost`) binding `Router` to live hub extension runtimes (`host.Proc` and `host.InvocationRun`) without touching legacy HTTP forwarding.
