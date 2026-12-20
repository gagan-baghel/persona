# Codex Go SDK (`codex-sdk-go`)

Strongly typed, standard-library-only Go primitives for the Codex-family
protocol and file formats used by the Codex CLI and compatible forks such as
the TRAE CLI. It is the public protocol SDK for external Codex-family driver
plugins (for example the standalone TRAE extension), mirroring the standalone
`runtime-sdk-go` module pattern.

- Module: `github.com/nwverse/persona/integrations/codex-sdk-go`
- Go: 1.24
- Dependencies: Go standard library only; it does not import `server/internal`
  or any other Persona module.

## Packages

| Package | Purpose |
| --- | --- |
| `rollout` | Typed JSONL rollout events (session meta, user/assistant messages, reasoning, tool calls, token usage, turn lifecycle), byte-offset cursors and half-line-safe incremental reads. |
| `appserver` | JSON-RPC 2.0 frames over line-delimited stdio, a correlated `Client` (initialize handshake, `thread/start`/`resume`, `turn/start`/`interrupt`), streaming notifications and explicit approval replies. |
| `paths` | Configurable Codex-family home resolution (`.codex`, `.trae/cli`, custom brand/env), rollout discovery and canonical filename/thread-id parsing, cross-platform path normalization. |
| `history` | Read-only access to `history.jsonl` prompt records and `session_index.jsonl` thread index rows, with the same resumable cursor semantics. |

## Rollout incremental reading

```go
r, err := rollout.NewReaderAt("/home/u/.codex/sessions/2026/01/02/rollout-….jsonl", cursor.Offset)
// ...persist r.Cursor().Offset after each event...
ev, err := r.Next()
if errors.Is(err, jsonline.ErrPartialLine) {
    // The writer has not flushed the final line yet; retry later.
}
```

The offset advances only past complete newline-terminated lines, so a
persisted cursor never skips a half-written event. `rollout.ReadAll` decodes a
closed file in one call and accepts a final line without a trailing newline.

## App-server client

```go
tr := appserver.NewStdioTransport(stdout, stdin) // the app-server subprocess pipes
client := appserver.NewClient(tr,
    appserver.WithEventHandler(func(method string, ev *appserver.EventParams) { /* deltas, completion */ }),
    appserver.WithApprovalHandler(func(ctx context.Context, req *appserver.ServerRequest, p *appserver.ApprovalRequest) (any, error) {
        // Ask the user here. The SDK never allows on its own.
        return appserver.Accept(), nil // or Decline(reason), Cancel(), ...
    }),
)
go client.Run()
init, err := client.Handshake(ctx, appserver.ClientInfo{Name: "my-driver", Version: "1.0"}, true)
thread, err := client.StartThread(ctx, appserver.ThreadStartParams{Cwd: "/work"})
turn, err := client.StartTurn(ctx, appserver.TurnStartParams{
    ThreadID: thread.Thread.ID,
    Input:    []appserver.InputItem{appserver.TextInput("hello")},
})
```

Approval answers are explicit: `Accept`, `AcceptForSession`, `Decline`,
`Cancel`, the legacy `Approved`/`Abort` names, and typed exec/network
policy amendments. A missing approval handler fails closed with a JSON-RPC
error.

## Configurable homes

```go
home := paths.Codex.HomeFrom(os.Getenv("CODEX_HOME")) // or paths.Trae, or a custom Brand
files, _ := paths.FindRollouts(home)
id := paths.RolloutID(files[0])
```

No brand directory is hard-coded inside parsing logic: construct a
`paths.Brand{Name, Dir, Env}` for any Codex-family fork.

## Contract tests

The rollout package includes a fixture contract test that decodes the real
Codex 0.163 rollout and usage-window fixtures maintained under
`server/internal/transcript/testdata` and `server/internal/node/testdata`
when the module is checked out inside the Persona repository. In a standalone
`go get` checkout those tests skip; the synthetic tests cover the same wire
shapes.

## Scope

This SDK reads and speaks the documented Codex-family file and app-server
protocols. It does not launch or manage CLI processes, enforce Persona policy,
or depend on Persona core; process supervision belongs to the consuming
driver/runtime layer.
