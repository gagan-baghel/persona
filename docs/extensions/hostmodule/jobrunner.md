# Storage Queue Job Runner (Host Module)

The storage queue job runner (`server/internal/extmgr/jobrunner`) dispatches due `pending` jobs from extension business storage queues to hub-hosted `on_call` extension processes without requiring a long-running polling process.

## Default-Off and Opt-In Policy

Automatic dispatch is strictly opt-in and off by default:

- A queue is automatically dispatched only when it explicitly declares `dispatch: true` in its queue dispatch declaration (`schema/extension/hostmodule/jobrunner.schema.json`).
- Any undeclared queue, or any queue with `dispatch: false`, remains 100% pull-only and continues to use `storage.queue.claim` unchanged.
- The runner itself starts disabled and starts no background goroutines until explicitly enabled.

## V1 Execution Scope

V1 dispatches exclusively to hub-hosted `on_call` processes:

- Target must be `hub_on_call` (the default when omitted). Machine/node targets are rejected.
- An extension is eligible only when it is enabled, has no compatibility problem, runs on the hub (not remote/attached), speaks RPC, declares `on_call` activation, and holds granted `permissions.storage` with `queues: true` covering the declared queue key.
- Mesh members never dispatch jobs.
- When a due job is claimed for an idle `on_call` process, the manager wakes the process on demand through `host.Proc.Call` (`storage.queue.dispatch`) and releases its hold after settlement so the process can return to idle.

## Non-Replay Safety and Lease Semantics

The job runner preserves the storage queue safety invariants defined in `docs/extensions/extensions.md` and `schema/extension/storage.schema.json`:

- **Pending only**: only jobs with `state == "pending"` and `not_before <= now` are eligible for automatic claim and dispatch, ordered deterministically by `(not_before, id)`.
- **Never auto-replay unknown or expired leases**: jobs in `state == "unknown"` are never dispatched. Any `leased` job whose `lease_until <= now` transitions durably to `unknown` and is never re-enqueued or replayed automatically.
- **Uncertain outcomes freeze to unknown**: RPC errors, timeouts, process crashes, malformed outcomes, expired leases at settle time, or mid-flight disables freeze the lease as `unknown` rather than retrying a possibly applied external effect.
- **Explicit bounded retry**: only a live, unfenced handler returning `{"action": "retry", "not_before": <ms>}` with `not_before` within `[now, now + 24h]` returns the job to `pending` under its original job ID and dedup identity.
- **Dedup and single dispatch**: shared durable storage serializes `ClaimDue` atomically so two concurrent managers dispatch a due job at most once, and completed or unknown jobs with the same dedup identity are not re-dispatched across manager restarts.

## Lifecycle and Generation Fencing

The runner builds on the P3-P1 `hostmodule.Guard` (`server/internal/extmgr/hostmodule`):

- Each enablement assigns a fresh monotonic generation scoped to `storage.queues.dispatch`.
- Disabling an extension immediately cancels in-flight dispatch contexts, blocks any pending dispatch before claim or invocation, and prevents stale generations from completing work.
- A dispatch fenced before invoking the extension releases its unstarted lease back to `pending`; a dispatch fenced after invocation started freezes the lease as `unknown`.

## Schema and Contract References

- `schema/extension/hostmodule/jobrunner.schema.json`
- `schema/extension/storage.schema.json`
