# Herdr App (herdr-core): how the node drives it

Audience: maintainers and contributors working on the Herdr App engine. What a user sees is in [engines.md](engines.md);
this page is how the node drives herdr-core, the runtime behind the Herdr desktop app: why it is a host of its own, the
connection, the mapping, the findings, the layout document and the cautions. Code: client `server/internal/herdrcore`, host
`server/internal/node/hostherdrcore.go` (starting and renaming: `hostherdrcore_launch.go`).

## herdr-core host

herdr-core (command `hc`) is the terminal runtime behind the Herdr desktop app. It has the same author as herdr, but is a rewrite and incompatible: different socket, `terminal.*` methods,
and environment variables. It is therefore a separate host, kind `herdr-core`, storing panes as `herdr-core:<address>` (such as `herdr-core:t7`).
Checked against herdr-core 0.1.16 source and `hc schema`; starting and renaming (#2532) against 0.1.19. Passive live/color viewing (#22329) is checked against 0.1.22 schema, tagged source and an owned Windows instance.

### One engine per machine

Each machine used to select one "engine" (a set of hosts): herdr (default, one host), herdr-core, orca ([orca.md](orca.md)), and
`herdr-both`, added 2026-11-03 (herdr + herdr-core side by side, "Combined engine" below). Since #2576 a machine enables any set of hosts with a
default one ([engines.md](engines.md), "Host sets"), on the per-host isolation the combined engine brought. Users choose per machine in the app
(during pairing, **Settings › Machines**). hub persists the choice and sends `engine.use` when node connects (API/storage in
`docs/protocol/protocol.md`, "Engines"; node code `server/internal/node/engine.go`). What follows is how the single engines came about.

- **Why not combine by default**: initially both hosts registered together. Review found this slowed herdr: slow herdr-core delayed herdr refresh/send too (up to about 4 seconds);
  if herdr died while herdr-core remained, stale herdr Agents stayed online; herdr-core events triggered unnecessary herdr snapshots; TRAE CLI in herdr-core
  forced herdr to poll every second. Selecting only one registers only that host and avoids all four. The combined engine is explicit and addresses them individually with parallelism and per-host isolation.
- **herdr selected**: node's host table, refresh, polling, and event stream remain exactly as before; no herdr-core client or subscription. The sole exception is `node.info`,
  which checks herdr-core availability once to fill `engines`.
- **On connection**: for a machine with a saved choice, hub's first call is `engine.use`. node waits for the engine to be settled (`engine.use`, hub listing sessions directly, or at most 3 seconds)
  before polling/subscribing, so herdr-core machines never briefly flash herdr sessions. Machines using herdr (no saved choice) receive no `engine.use`.
  With herdr-core selected, `node.info` does not query herdr either; the herdr version comes from `herdr --version`.
- **Runtime switching**: `engine.use` replaces the host table, discards old Agents, space names, and process caches (invalidating refreshes begun before the switch), ends every terminal stream
  (pushes `terminal.end`), stops old event streams and starts new ones, then pushes the session list. Each event stream has its own live marker; stopped old streams cannot clear new-stream state.
- **Operations without a host**: operations not deriving a host from a pane, such as creating sessions or renaming spaces, use `defaultHost` / `defaultHostKind`: herdr-core when selected,
  returning `unsupported` for unavailable capabilities (worktrees), not "No herdr on this machine". Combined mode always defaults to classic herdr. herdr-selected machines are unchanged.
- **Nested herdr**: with herdr-core selected, a terminal whose foreground is classic herdr is not an Agent, even if inner claude OSC 7501 escapes through.
- **Nested ptys** (#5463): processes in a pty a program in the pane made (tmux, zellij, screen, `script`, a node-pty) inherit its `ORCA_PANE_KEY` and are each "in front" of that pty while the pane itself may show a shell. They are not the pane's: the scan walks up from each candidate to the first ancestor on another terminal (the pty's owner) and drops the candidate when that owner carries the same pane key; in an Orca pane the owner is Orca's terminal host, which has none (seen on a Mac 2026-11-06: `claude → bash → bash → login → orca-terminal-host`, versus `claude → bash → bash → tmux server` with the key). No owner found: not taken. Not by `TMUX=`: Orca's own Claude agent teams set it in a real pane. Without this, an agent's `tmux new-session -d` workers running `claude -p` took the pane from the claude that started them, which was then listed as interrupted.
  Combined mode registers such terminals under herdr-core with no Agent; the inner claude belongs to a herdr pane and is not counted twice.

### Combined engine (herdr-both, 2026-11-03)

Reason: Herdr App can connect remotely to another machine's terminals (`herdr remote-client-bridge`), so classic herdr (local terminals) and
herdr-core (Herdr App remote access) can both run on one machine. Selecting either hides the other's sessions. `herdr-both` registers both,
isolating the four issues in "Why not combine by default":

- **Refreshes do not wait for each other**: `refreshHosts` changes from sequential to per-host parallel, with each call bounded by its client timeout (herdr-core list: 2 seconds).
  One stuck host does not block the other; partial refresh replaces only that host's Agent cache, retaining the other's last result.
- **Events do not trigger each other**: each watcher host has its own `watcherSignals` (live marker + kick channel, `herdrevents.go`). The polling loop selects all kicks,
  adding only the emitting host to that round's due list; hosts without events retain their own slow-snapshot cadence (10 seconds). herdr-core events no longer trigger herdr snapshots.
- **Online state is per-host**: Agent cache is `map[hostKind][]Agent`; a host returning `not_running` clears only its own group.
- **TRAE CLI does not slow the other host**: `hostHasTraex(kind)` counts its sessions only in the given host's panes and decides whether that host needs a snapshot every second.
- **Default host is herdr**: create / continue / rename use herdr; pane actions still route by PaneRef kind. herdr-core capabilities and restrictions are the same as when herdr-core alone is selected.
- Orca was not part of herdr-both (no event stream, one-second polling, the heaviest model). Since #2576 it sits in a host set beside any other
  host, kept apart by the same per-host refresh, events and online state ([engines.md](engines.md), "Host sets").

### Connection

- Socket location follows `hc` rules: `$HC_SOCKET`, otherwise top-level `socket` in `$XDG_CONFIG_HOME/herdr-core/config.toml`, otherwise `<session>.sock` in the runtime directory
  (`$XDG_RUNTIME_DIR/herdr-core`, or `/run/user/<uid>/herdr-core` if it exists), otherwise state directory
  `$XDG_STATE_HOME/herdr-core/<session>/<session>.sock` (usually `~/.local/state/herdr-core/default/default.sock` on macOS). Session name is `$HC_SESSION`, default `default`.
  On Windows herdr-core has no socket file: it serves the named pipe `\\.\pipe\herdr-core-<user>-<session>.sock` (`%USERNAME%`, then the session; the holder beside it is `…-<session>.holder.<id>.sock`), which the node checks and dials instead (#11189); `$HC_SOCKET` and `config.toml` are not read there unless `$HC_SOCKET` is already a pipe name.
- Protocol: JSON-RPC 2.0, one message per line. Ordinary calls open a fresh connection; `terminal.list` and `doc.get` have 2-second limits (every refresh), sending 20 seconds
  (`terminal.send` waits for 3 seconds without typing on the computer), keys 8 seconds, others 5 seconds. Errors carry stable `data.kind` (`not_found`, `blocked`, etc.).
- `events.subscribe` does not use framed mode: after its response, the ordinary connection sends only notifications (`event`, `heartbeat` every 15 seconds, `missed` plus a new snapshot when behind).
  No message for 45 seconds means disconnected; reconnect with backoff. Only `terminal.attach` needs `hello {framed:true}`.
- Only a missing socket file or refused connection (no listener) means not running (`host.ErrNotRunning`): immediately answer "No terminal", clear sessions, no logs.
  Connection timeouts and similar failures mean it is still there but busy; retain the last sessions. If previously connected, log one line at the start of each outage and one on recovery.
  Opening Herdr later requires no node restart.

### Mapping

| Persona requirement | herdr-core implementation | Status |
| --- | --- | --- |
| List panes | `terminal.list`: local terminals only (address has no `/`) with `state: live` | ✅ |
| Agent type | `status.app` (program's own OSC 7501 value, unchanged): `claude-code` → claude, `codex` → codex, others are not Agents (left to internal-variant detection). If no status yet, check foreground `argv[0]` for `claude` / `codex`. Foreground shell, classic herdr, or no foreground process is not an Agent: herdr-core retains an exited Agent's last status until the terminal's own program ends | ✅ |
| State | `status.state`: working / blocked / done / idle unchanged; `error` and claude without status → unknown (error says an error occurred, not what it is doing now) | ✅ |
| Dialog detection | Carry the OSC 7501 kind and optional message with the host report. A report attributable to the foreground Claude Code or Codex gates periodic dialog reads. Read a blocked Claude pane immediately, then retry if the dialog has yet to draw. Resting Claude reporters get a 30-second check for dialogs and rewinds that emit no status. Missing or unusable reports keep the original polling cadence | ✅ |
| Map pane to session | Foreground `foreground.pid` is claude's own pid; read `sessions/<pid>.json`; herdr-core reports no session ID | ✅ |
| Spaces / slots | Herdr-created terminals have labels `herdr.space`, `herdr.tab` (space/tab IDs in layout document `doc.get {name:"herdr-app"}`), and `where` (space / tab display name). Use document names, then `where`, then directory basename / index; indices follow document order. Non-Herdr terminals (`hc run`) group by directory into space `dir:<directory>`, with empty slot | ✅ |
| Read screen | `terminal.read {terminal, lines:0}`: plain text only, soft wraps already joined, current screen only. History reads make herdr-core send wheel events to full-screen programs and withhold user keys, so `recent` also returns only the current screen, without scrolling back | ✅ Plain text; colored current screen through passive attach, no history |
| Send message | First `terminal.get` verifies an Agent remains (reject after exit so the shell cannot execute the message as a command), then `terminal.send {terminal, text}`: paste then Enter (bracketed paste if enabled), waiting for 3 seconds without computer typing. Rejection delivers no input: `blocked` → `dialog_open`; `status_mismatch` / `unavailable` / `finished` / `not_found` → `not_delivered` (all `delivered:none`, safe to resend) | ✅ |
| Special keys | `terminal.keys`: names match Persona (`enter`, `esc`, `shift+tab`, `ctrl+u`, `up`, etc.), forwarded unchanged | ✅ |
| Type without Enter | Not possible; see below. "Text + Enter" and `/effort` use `terminal.send`; other text input (including dialog options requiring keys to open an input field first) rejects before any keys (`cannot_type`, Chinese explanation) | Partial |
| Recognize hook pane | All terminal processes have `HC_TERMINAL_ID` (the address); without `HERDR_PANE_ID`, `personad hook` reports `herdr-core:<address>` | ✅ |
| Push changes | One `events.subscribe` connection covers all terminals; any change (except size, keep, and other-machine changes) immediately requests a snapshot | ✅ |
| Live terminal | Passive `terminal.attach` with size notifications; server-side VT emulation produces complete mobile grid frames. Older cores fall back to screen reads | ✅ (#22329) |
| Close | Like herdr, send ctrl+c twice, then `terminal.kill` (hangup → terminate → force kill, returning terminal state after at most about 3 seconds). Herdr App also closes panes with only `terminal.kill`; when the terminal ends as `killed`, the app removes the pane (or tab if last), without `terminal.rm`. We likewise only kill, retaining the ended record. Ended or absent (`not_found`) counts as closed; still `live` after kill is an error | ✅ |
| Rename | Space and tab names live in Herdr App's layout document: `RenameSpace` / `RenameSlot` set `name` there (see "Layout document"). A directory group (`dir:`) has no name to change (`unsupported`). Session titles (`/rename`) work normally | ✅ (#2532) |
| Create | `Launcher` (#2532): `terminal.run` with no argv (the machine's shell, as the app opens one), `keep`, `no_parent`, the app's terminal identity (`TERM=xterm-256color`, `COLORTERM=truecolor`, `TERM_PROGRAM=ghostty`) and labels (`herdr.space`, `herdr.tab`, `where`, `herdr.seen: 0`), then a tab added to the layout document; the launcher goes in through the start file, as on herdr (`terminal.send` pastes into the same canonical tty). `Run` refuses unless a shell is in front. `NameAgent` does nothing (a terminal's name is set only as it starts) | ✅ |
| Takeover | No `Controller` (see "Live terminal" above) | ❌ |

### Findings

- **Are addresses reused?** No. Addresses use an ever-increasing counter (`t1`…`t9`, `t10`, `t1b`, etc.), never recycled when terminals are deleted, persisted in the state directory across restarts.
  Only clearing the state directory (or detecting a cloned disk) restarts from `t1`. Pane IDs therefore use the address directly, without `created_ms`: clearing state is a rare manual operation,
  and session recognition checks `sessions/<pid>.json` first, using old bindings only when process identification fails.
- **Can it read colors?** Yes through passive attach (#22329); `terminal.read` remains plain text on 0.1.22.
  The node emulates the first complete paint and returns SGR/text rows. Both reads and live observation use
  `observe:true`, `history:0`, and `resize_notifications:true`; they never send input, focus or resize to the core.
  The node learns framed attach and resize support from one hello on the event connection. Capability checks read
  that result from memory. A disconnect clears it and the next connection checks again. Older cores and hosts still
  connecting use the plain-text fallback. The plain read uses `terminal.read {lines:0}` and never scrolls the program.
- **Can it paste without Enter?** No safe standalone operation exists on 0.1.22. `terminal.send` always submits;
  `terminal.keys` accepts named keys, not arbitrary Unicode text. An owned Windows test confirms observer DATA is
  ignored. An active attach accepts raw text without Enter, but changes the grid (200 × 120 to 47 × 11 in the fixture)
  and becomes an active viewer. Matching its initial size cannot prevent races with a desktop resize or restore its
  input ownership semantics. `CanTypeText:false` and pre-key `cannot_type` refusal remain. Herdr needs a guarded
  paste-without-submit RPC that preserves viewer size/focus and the quiet-input policy.
  Tracked upstream: [herdr-core #215](https://github.com/herdrdev/herdr-core/issues/215); dialog input also needs an
  explicit mode that permits the targeted blocked dialog, rather than the ordinary message-send refusal.
- **What format is the stream?** The 9-byte little-endian header is channel:u32, kind:u8, length:u32 (16 MiB maximum).
  Channel zero carries JSON-RPC; DATA/CREDIT/CLOSE/RESIZE are kinds 0/1/2/3. Observation acknowledges consumed DATA
  bytes with CREDIT and handles ordered core-to-observer RESIZE. A complete paint is followed by arbitrary PTY output.
  `server/internal/herdrcore/observe_screen.go` uses `github.com/charmbracelet/x/vt` to handle scrolling, alternate
  screens and split sequences on the node, then emits only complete redraws in the existing client subset. Terminal
  query replies are drained locally and never sent to the program. Existing node frame coalescing bounds slow viewers.
  Initial paint completion uses the Win32-mode CSI appended after the grid by 0.1.22's `viewers.rs::paint_state`,
  including across DATA chunks; an absent marker times out instead of returning a partial colored screen.
  Cancellation/disconnect closes the attach; the existing terminal watcher reconnects. No Controller is advertised.
  Evidence: `TestObservedScreenNormalizesPTY`, `TestObserveFramedCreditsResizeAndClose`,
  `TestHerdrCorePhoneStreamAndColor`, and opt-in `TestHerdrCoreLivePhoneObserve` (`-tags hclive`, `HC_BIN` set).
  Source: [0.1.22 wire](https://github.com/herdrdev/herdr-core/blob/v0.1.22/crates/herdr-core/src/wire.rs),
  [viewer semantics](https://github.com/herdrdev/herdr-core/blob/v0.1.22/crates/herdr-core/src/viewers.rs), and
  [VT emulator](https://github.com/charmbracelet/x/tree/main/vt).
- **Can keep terminals close?** Yes, but ctrl+c alone is insufficient. Herdr App Agent terminals run `sh -ic '"$@"; exec "$0" -i' sh <agent>` with `keep`:
  the shell continues after Agent exit and the terminal remains `live`. `keep` starts a replacement shell only if a program is "lost" (killed by signal, holder gone, etc.); normal exit with an exit code and
  `terminal.kill` are final (herdr-core `terminals.rs` tests `keep_preserves_losses…`, `terminal.keep` documentation). Always follow two ctrl+c sends
  with `terminal.kill`. Tested on an owned instance: after ctrl+c terminal stayed `live` with a foreground shell; after kill it was `finished`,
  with no revival after the keep grace period (`TestHerdrCoreLiveCloseKeep`).

### Windows program starts (#22310)

On Windows, Claude/Codex starts and resumes prepare their launch before creating a terminal
(`node/hostherdrcore_program_windows.go`, `control.go`, `codex_start.go`, `retire.go`). The Create row above describes
the unchanged Unix path. Windows `terminal.run` receives explicit `argv`, `cwd`, `env`, and `no_parent`, retaining
layout placement and conflict cleanup. There is no shell settling, start script or command paste. Only Persona's
generated launcher line is unquoted, without executing shell expansions.

Cold Codex lookup and Claude's plugin-version check also use on-disk discovery. PowerShell functions are not probed
as POSIX aliases. Managed provider source headers remain verified; an unverified profile endpoint receives no inferred
source header. Windows menu navigation followed by Enter waits for the selection redraw between keys, because native
Claude can discard an Enter batched with the movement.

- Claude starts its native executable with the existing settings, MCP config, plugins, model, permissions and
  session/resume arguments. Its first prompt still follows readiness and transcript verification (`firstprompt.go`).
- Codex starts `personad codex-start <private file>` directly. The existing helper claims the file and passes the
  first message as one native argument, preserving source/provider handling and the Windows command-line limit.
  Discovery includes the usual Windows CLI locations. Managed providers retain `personad launch`, its node RPC,
  provider environment and sandbox handling. Secret-ticket launches also use native arguments.
- The core supplies `HC_TERMINAL_ID`. Persona overlays `PERSONA_HOME`, `PERSONA_AGENT`, terminal identity, profile and
  guard variables, and blanks inherited assistant-only variables. Hooks/MCP still name the node binary and directory.
- Shell-dependent launchers use PowerShell 7 on PATH or in its standard installation, then system Windows PowerShell.
  Literal arguments travel through `-EncodedCommand`; the selected PowerShell loads its own profile. Bash rc functions
  must move to that profile or become managed launchers. There is no Git Bash fallback.
- Native terminals use `keep: false`: exit, process loss and Close finish the terminal without a replacement shell.
  Resume opens a fresh terminal with the saved launcher/session. Exited panes reject messages. Reusing a shell pane
  (Run Agent Here / a failed start's kept pane) is refused before launch; select a new tab. Generic `Run` retains its
  shell guard. Close stays `terminal.kill`, leaving the finished record for the app.

Colored current-screen reads and passive live view are available when the core advertises observer support on the
event connection (checked against 0.1.22, #22329); older cores, and the window after a disconnect before the next connection
re-negotiates, fall back to plain `terminal.read` screen reads. Phone takeover / a `Controller` and arbitrary text
without Enter remain unsupported: `CanTypeText` is false, `terminal.send` always submits, and the passive observer
never sends input, focus or resize. An active attach could take raw text but changes the viewer's grid and ownership,
which is why it is not used (see "Can it paste without Enter?").

Focused Windows tests: `go test ./internal/node -run '^TestHerdrCoreNative' -count=1 -v`. Real-agent checks are opt-in:
set `PERSONA_TEST_HERDR_NATIVE=1`, `HC_BIN` to hc and `PERSONA_TEST_BIN` to the candidate personad. The test uses an
owned session with isolated HC/XDG paths, exercises both installed CLIs and stops only that session.

### Layout document

Herdr App keeps its spaces and tabs in the core's `herdr-app` document (`doc.get` / `doc.set`, checked 2026-11-09 on 0.1.19):
`{spaces: [{id, name, folder, tabs: [{id, name, root}]}]}`, where `root` is a tree of `row` / `column` nodes (`children`, a `size.weight`
per child) whose `block` leaves hold `content: {terminal: "t7"}`. Ids are a kind prefix and 32 hex digits (`sp…`, `tb…`, `p…`, `s…`); a tab's
root shares the tab's id. A space for a folder has `folder` set and an empty `name` (the app shows the folder's name); a named space may
have no folder.

- **Edited, never replaced**: decoded as generic JSON (numbers kept as written), only a space, a tab or a `name` is added or changed, so
  whatever the app keeps that Persona does not know is written back as it was. `doc.set` writes at the version read; `conflict` (the app wrote
  meanwhile) reads it again and redoes the change, at most 4 times.
- **Only a known form is written**: no document (the app never ran on this core), `spaces` not a list, a space or tab without an id or `tabs`
  / `root` of another type: nothing is written, and an automatic or directory-group start opens its terminal unplaced (its directory's `dir:`
  group, like `hc run`). An explicit app-space target is refused before opening a terminal if that layout cannot resolve it.
- **Folder identity**: automatic starts match the space's `folder` to the cleaned directory path, not its mutable display name. Each conflict
  retry repeats that match so concurrent first starts reuse the same space; `terminal.label` keeps the terminal's space and `where` labels
  consistent with the selected space. Explicit targets keep their space id even if another space matches the directory.
- **Order**: the terminal starts first (its address goes in the block), then the document; a document the core refuses ends that terminal
  rather than leave it running where the app does not show it. Cleanup errors, including a terminal still live after kill, accompany the
  placement error. A space that disappeared meanwhile refuses the start (`not delivered`).
- **The app removes closed tabs itself**: `Close` stays `terminal.kill`; Persona does not delete blocks.

### Cautions

- herdr-core has no hooks; status comes only from the program's own OSC 7501 (Claude Code sends it). Programs that do not emit it have no status.
- herdr-core does not discard `terminal.send` / `terminal.keys` abandoned by the caller: they wait for 3 seconds without computer typing and may arrive after Persona times out.
  Key timeout was shortened to 8 seconds to reduce this window; dialog answers do not recheck revision just before delivery.
- Known minor differences (not addressed yet): our parser and `hc` may differ on malformed `config.toml`; a snapshot can take about 4 seconds (`terminal.list` + `doc.get`,
  affecting only herdr-core-selected machines); pane IDs omit core identity, so clearing state restarts addresses at `t1` (process-first recognition limits impact).
- `terminal.list` also lists other machines connected to this core (addresses contain `/`); they have their own node, so skip them here.
- Live checks use only owned instances: point `HC_SOCKET`, `HC_SESSION`, `XDG_STATE_HOME`, and `XDG_CONFIG_HOME` under `/tmp`, then `hc server stop` afterward.
  `TestHerdrCoreLivePhoneObserve` also uses a unique session, a named pipe on Windows, isolated XDG state/config,
  and an owned fixture process; its active-attach comparison changes only that fixture.
  On the default instance, use read-only calls only (`terminal.list`, `terminal.get`, `doc.get`); terminal-ending actions such as close are tested only on owned instances. See `server/internal/node/hostherdrcore_live_test.go` (`-tags hclive`).
