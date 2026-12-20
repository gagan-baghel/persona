# persona-ext-traex

The first full-capability external driver plugin for Persona: a standalone Go
program that drives the **TRAE CLI** (the Codex-family `traex` / `trae`
command) over the Persona `runtime.sock` protocol. It is a reference样板 for
external, independently versioned driver plugins built on the two public Go
SDK modules:

- [`runtime-sdk-go`](../runtime-sdk-go) — `runtime.hello` negotiation,
  reconnect, session push helpers and the typed driver SPI.
- [`codex-sdk-go`](../codex-sdk-go) — TRAE/Codex rollout and history readers,
  home/path resolution and the JSON-RPC app-server client.

The module depends only on the Go standard library and those two local
replaced modules. It never imports `server/internal`.

## What it does

| Area | Implementation |
| --- | --- |
| Descriptor | Strongly typed `runtimesdk.DriverDescriptor` for family `traex`, display name `TRAE CLI`, the built-in vocabulary and affordances; dynamic `driver.descriptor.changed` pushes after a CLI version probe. |
| Discovery | Scans `$TRAE_HOME/sessions/YYYY/MM/DD/rollout-*.jsonl`, `history.jsonl`, `session_index.jsonl` and live `thread-writer-locks/*.owner.json` metadata. |
| Read-only history | `session.list`, `session.history` (`sessions.history`), `session.read`/`session.items`, and offset-accurate incremental tails that park a half-written line until its newline arrives. |
| Live control | Spawns `traex app-server --stdio`, performs `initialize`, `thread/start`/`thread/resume`, `turn/start`, `turn/interrupt` and `thread/close`; bridges `session.start`, `session.send`, `session.interrupt` and `session.close`. |
| Streaming | App-server `item/agentMessage/delta` notifications become `session.delta`; completed items become `session.items`. |
| Approvals | Every app-server approval request is forwarded to a pluggable `Approver`. With no approver (or on error/timeout) it fails closed with an explicit JSON-RPC error — it never auto-allows. |
| Resilience | The runtime SDK reconnects automatically and re-sends `runtime.hello`; the driver re-pushes the session snapshot on every hello and resumes disk cursors. |

## Build

```sh
cd integrations/traex
go build ./cmd/persona-ext-traex
```

Go 1.24 or newer is required. No third-party modules are downloaded: the
`replace` directives point at the sibling SDK modules.

## Run

The node normally launches the plugin with `PERSONA_RUNTIME_SOCKET` set to its
relay socket. For manual runs:

```sh
persona-ext-traex \
  --socket /path/to/runtime.sock \
  --home  "$HOME/.trae/cli" \
  --bin   traex
```

Flags and environment:

| Flag | Env | Default |
| --- | --- | --- |
| `--socket` | `PERSONA_RUNTIME_SOCKET` | SDK default (`$PERSONA_HOME/runtime.sock`, else `~/.persona/runtime.sock`) |
| `--home` | `TRAE_HOME` | `~/.trae/cli` |
| `--bin` | `TRAEX_BIN`, `TRAE_BIN` | `traex` on `PATH`, then `trae` |
| `--app-args` | — | comma-separated extra arguments before `app-server --stdio` |
| `--poll-interval` | — | `2s` |
| `--version` | — | print version and exit |

SIGINT/SIGTERM trigger a graceful shutdown: the runtime client stops, the
app-server child and its process group are terminated, and all goroutines
drain.

## Tests

The E2E suite is fully isolated and needs no real TRAE CLI or host state. It
builds the test binary and re-executes it as a fake `traex app-server`
(`TRAEX_FAKE_APP_SERVER=1` via `TestMain`), and runs an in-process fake
`runtime.sock` node. Seven phases are verified end to end:

1. `runtime.hello` + `driver_spi` negotiation and `driver.descriptor`.
2. Runtime `PublishDescriptor` → `driver.descriptor.changed` and updated query.
3. Rollout + history discovery, read-only history and half-line-safe cursor
   continuation.
4. New `Start` + first message → fake `thread/start` + `turn/start`, streamed
   deltas and completion boundary.
5. Consecutive `Send` and `Interrupt` → `turn/interrupt`.
6. Explicit Accept/Decline approval round trips and fail-closed behavior with
   no approver.
7. Node disconnect → automatic reconnect/re-hello/session recovery, and clean
   subprocess/goroutine shutdown after `Close`.

```sh
go test -race -count=1 ./...
```

## Wire protocol

The descriptor and every `runtime.hello` carry `driver.protocol: "app-server"`,
the closed `runtimesdk.DriverProtocol` enum value that matches the plugin's actual
transport: it spawns `traex app-server --stdio` and speaks the app-server JSON-RPC
channel. Using the closed enum means a typed decode preserves the token
losslessly; an out-of-set value such as the Codex dialect name `"codex"` would
collapse to `""` on decode. The Codex-family wire dialect itself (OpenAI
Responses over that JSON-RPC channel) is advertised separately through
`runtime.wire_protocols: ["openai_responses"]` and the Codex takeover kind, not
through the launch-mechanism `protocol` field. The built-in in-repo adapter's
terminal path reports `cli`; this plugin is the app-server driver and reports
`app-server`.

## Scope

This is the external plugin slice. The in-repo built-in
`server/internal/node/traex_*.go` adapter is intentionally untouched and is
replaced by this plugin in the later W7-3c cutover.
