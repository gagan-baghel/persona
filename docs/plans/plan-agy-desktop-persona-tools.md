# Design: Scoped Persona Tools for Antigravity Desktop Conversations

## 1. Goal & Audience

**Audience**: People who open conversations directly in the Antigravity Desktop app on their own computer and want those conversations to use a narrow, safe set of Persona capabilities — starting with `web_publish` — without manual binding, terminal setup, or engineering steps.

Everyday-facing experiences stay simple:
- On a single-owner hub, Desktop conversations on the owner's confirmed computers can call allowed tools automatically once the updated node / companion is running, with an audit trail.
- Publishing a page from a Desktop conversation still creates a pending draft (`source_kind: "agent_session"`) and goes through the existing phone/web owner confirmation card (`OutwardWrite: true`, hard-blocked from `agent.delegate`). No extra preview checkbox or UI flow is added.
- When a call is refused, the error explains clearly **why** it was refused and **where** to fix it, without leaking hub topology details.

## 2. Current State & Gaps (Verified on `main`)

Much of the foundation already exists on `main`:
- **Desktop session visibility**: `integrations/antigravity/desktop.mjs` (`lib/desktop.js`) connects to `~/.persona/runtime.sock` as local runtime `antigravity-desktop` (auto-supervised on macOS by `server/internal/node/agydesktopbridge.go`) and publishes Desktop conversations as `desktop-agy-<uuid>`.
- **Agent-session web publishing**: `server/internal/assistant/webpublishadapt/{origin.go,port.go,card.go}`, `server/internal/hub/artifacts_bus.go`, and `server/internal/db/artifacts.go` already allow eligible Agent sessions to draft published pages (`source_kind: "agent_session"`), enforce fail-closed external-origin exclusions, auto-bind single-owner hubs (`ResolveArtifactManagerOwner` with `system:auto` audit), and expose `action: "publish"`, `"list"` (scoped strictly to the calling Agent session's own pages and drafts), and `"withdraw"` (own pending drafts) while keeping `unpublish` and `from_view` assistant-only.
- **Initial node caller plumbing**: `server/internal/node/clicall.go` (`runtimeAgentCaller`), `server/internal/node/agy_desktop_pids.go`, and `server/internal/mcpserver/mcpserver.go` already support `host_pids`, `hub_<port>.json` PID fallback, `ANTIGRAVITY_CONVERSATION_ID`, and `params._meta` conversation IDs.

Seven concrete gaps remain before Desktop-opened conversations work reliably and safely end to end:
1. **No MCP mounting / tool discovery**: Nothing writes a Persona MCP server entry into Antigravity's MCP configuration (`~/.gemini/config/mcp_config.json`), so Desktop conversations never discover `web_publish`.
2. **No Desktop tool allowlist enforcement**: Mounting `persona-node mcp` or invoking `persona-node tool` as-is exposes the full non-assistant Agent tool catalog (`phone_*`, `mail_*`, `dispatch_*`, `task_spawn`, `a2a_*`, `file_transfer`, `kb_*`, `secret_store`, `onepassword_*`, `resource_*`, `agent_communication`). In addition, manager `tool_folding` would hide `web_publish` behind `persona_tools_search` instead of advertising it directly.
3. **Companion does not report `host_pids` & no PID-reuse guard**: `integrations/runtime-sdk` has no `rt.hostPids(...)` API, `integrations/antigravity/lib/desktop.js` never emits `runtime.host_pids` (nor clears them when Desktop exits), and `node` stores raw PIDs without `osproc.ProcIdentity` start marks or fallback liveness checks.
4. **Ended / archived / deleted conversations remain authorized**: `runtimeRegistry.owns(h, id)` and `uniqueSessionWithSuffix` fall back to historical `b.known[id]` (up to 8,192 past sessions) even after a conversation leaves `b.owner`. Lingering child processes or stale calls can still pass after a conversation ends.
5. **Shared MCP attribution without `_meta`, Turn-1 polling lag, and macOS Hardened Runtime / SIP env hiding**:
   - If Antigravity Desktop's `language_server` does not attach `conversationId` in MCP `tools/call` `params._meta`, a shared MCP process cannot attribute the call.
   - On Turn 1 of a newly opened Desktop conversation, `desktop.js`'s 30 s `refreshMs` interval may not have pushed `desktop-agy-<uuid>` to `node` and the manager yet, causing both `node` and `webpublishadapt` (`lookupSession`) to reject the call.
   - On macOS, Apple SIP `/bin/zsh` and Hardened Runtime release-signed `persona-node` binaries hide environment blocks from `kern.procargs2` / `ps -E`, preventing `paneEnvOfPID` from reading `ANTIGRAVITY_CONVERSATION_ID` for CLI calls (`persona-node tool web_publish`).
6. **Refusal messages lack actionable guidance**: Refusals do not explain why a Desktop or external call failed or how to fix it.
7. **Unified publishing across entry/member hubs**: Reuses the general unified web-publishing forwarding mechanism (Section 6).

## 3. Identity, Vouching, and Anti-Impersonation

### 3.1 Who Vouches for Desktop Conversations

Only a **local, non-daemon** `antigravity-desktop` companion runtime connected to `~/.persona/runtime.sock` (mode `0600`, same OS user) may vouch for Antigravity Desktop conversations (`h.daemon == ""` and `h.isAgyDesktopRuntime()`). Remote daemons never vouch for local processes.

The companion vouches for two facts:
1. **Live Desktop host PID (`host_pids`)**: `desktop.js` discovers `<desktopDir>/daemon/hub_<port>.json` (regular file, `O_NOFOLLOW`, owned by current UID, mode `0600`, size `<= 16 KiB`, filename matching `hub_<httpPort>.json`), verifies the PID is alive and `127.0.0.1:<httpPort>` answers authenticated RPCs with `csrfToken`, and emits `rt.hostPids([hub.pid])` (`runtime.host_pids`). When Desktop exits or restarts, `desktop.js` clears (`[]`) or updates `host_pids`.
   - `node` records `osproc.Identify(pid)` (`hostProcIDs`) alongside `hostPIDs` so an OS-recycled PID cannot match after `language_server` exits.
   - Fallback `agyDesktopHostPIDs()` (`agy_desktop_pids.go`) is used only when a connected `antigravity-desktop` runtime has never sent `runtime.host_pids` (older companion) and verifies live process + listening loopback port.
2. **Active conversation ownership**: `node` checks **strict live ownership** (`ownsLive(h, sessionID)`): `b.owner[sessionID] == h`, row status is not `offline`/`deleted`, `!row.Archived`, and `!h.closed[sessionID]`. It **never** falls back to historical `b.known[sessionID]`.

### 3.2 Process Lineage & Per-Conversation Attribution (No Self-Reporting)

When a connection arrives on `~/.persona/node.sock`, `node` obtains `peerPID(c)` from the OS kernel (`SO_PEERCRED` / `LOCAL_PEERPID`) and walks `lineage(peerPID, parentPID)`:

1. **Host ancestry check (mandatory)**: A live verified `hostPID` (matching its recorded `ProcIdentity`) of a currently connected local `antigravity-desktop` runtime `h` MUST appear as a strict ancestor at `runtimeIdx >= 1`. Any other local process (Terminal, cron, another IDE, arbitrary script) fails immediately.
2. **Per-conversation attribution (never from tool arguments or self-reported `session_id`)**:
   - **Direct shared MCP child (`runtimeIdx == 1`, `ppid == language_server_pid`, no intermediate shell)**:
     - **Tier 1 (MCP `_meta`)**: Accept `params._meta.{conversationId, conversation_id, cascadeId, cascade_id, sessionId, session_id}` injected directly by `language_server` over the stdio pipe (`req.MCPConversationID`). Model tool arguments cannot populate `_meta`, and processes with `runtimeIdx >= 2` can never supply or override it.
     - **Tier 2 (Companion live-step correlation when `_meta` is absent)**: If `language_server` omits `_meta` on `tools/call`, `node` invokes `session.resolve_call` (`{kind: "mcp", tool_name, args_sha256}`) on the connected `antigravity-desktop` companion `h`. `desktop.js` queries `language_server` (`GetAllCascadeTrajectories` + `GetCascadeTrajectorySteps`) across currently running cascades and returns a conversation ID **only if strictly one** running cascade has an active `CORTEX_STEP_TYPE_MCP_TOOL` step matching `(tool_name, args_sha256)`. Zero matches or `>= 2` concurrent matches **fail closed**.
   - **CLI shell descendant (`runtimeIdx >= 2`, `language_server` -> shell -> `persona-node tool`)**:
     - **Tier 1 (Outermost OS environment)**: Walk `line[runtimeIdx-1 .. 0]` outermost-first via `paneEnvOfPID`. Take `ANTIGRAVITY_CONVERSATION_ID` from the outermost process whose env is readable. Deeper child processes cannot override an outer shell's `ANTIGRAVITY_CONVERSATION_ID`, and any mismatched `claimed` session is rejected.
     - **Tier 2 (macOS SIP shell + Hardened Runtime binary fallback)**: Only when `paneEnvOfPID` returns empty for every process in `line[runtimeIdx-1 .. 0]`, `node` invokes `session.resolve_call` (`{kind: "cli", tool_name}`) on `h`. `desktop.js` returns a conversation ID **only if strictly one** running cascade has an active `run_command` step invoking `persona-node tool <tool_name>` / `personad tool <tool_name>`. Zero or `>= 2` matches fail closed.
3. **On-demand Turn-1 verification & publication (`caps.verify_session`)**:
   - If `h` declares `caps.verify_session`, `node` calls `session.verify {session_id}` on `h`:
     - If the conversation was just created on Turn 1 and is not yet in `b.owner`, `desktop.js` verifies via `language_server` that it exists and is active, immediately pushes updated `runtime.sessions` to `node`, and `node` publishes the updated list to the hub/manager before forwarding `mcp.call` — eliminating the 30 s polling gap.
     - If the conversation has been archived, deleted, or is no longer active in `language_server`, `desktop.js` returns `{active: false}` and evicts it immediately.
   - If `h` does not declare `caps.verify_session` (for example, a minimal test runtime), `ownsLive(h, sessionID)` is authoritative.

### 3.3 Threat Matrix & Lifecycle Termination

| Scenario | Behavior |
| --- | --- |
| Arbitrary local process calls `persona-node tool web_publish` or `mcp.call` with forged `ANTIGRAVITY_CONVERSATION_ID` / `session_id` / `mcp_conversation_id` | Refused: `language_server` is not an ancestor in kernel `lineage(peerPID)`. |
| Child shell in Desktop conversation A overrides `ANTIGRAVITY_CONVERSATION_ID=<B>` | Refused or locked to A: outermost OS env wins; mismatched claim rejected; `runtimeIdx >= 2` cannot use `mcp_conversation_id`. |
| Two Desktop conversations call `web_publish` concurrently with identical args when `_meta` is absent | Refused (fail-closed): `session.resolve_call` requires strictly 1 matching running step. |
| Desktop conversation ends (archived, deleted, closed, marked `offline`, or dropped from `runtime.sessions`) | Refused immediately: `ownsLive` ignores stale `b.known`; `session.verify` confirms inactive and evicts. |
| `antigravity-desktop` companion disconnects or crashes | Refused immediately: `runtimeRegistry.remove(h)` drops `h` from `b.conns` and clears `b.owner`. |
| Antigravity Desktop exits and OS recycles its old PID | Refused immediately: `desktop.js` clears `host_pids`, and `osproc.ProcIdentity` start-mark mismatch rejects recycled PIDs. |
| Desktop process sets `PERSONA_ASSISTANT=1` or omits `PERSONA_MCP_SCOPE=desktop` | Refused / constrained: `antigravity-desktop` lacks `caps.assistant`, and `node` enforces the Desktop tool allowlist from verified process lineage regardless of caller env. |
| Prompt-injected Desktop conversation calls `mail_send`, `persona_settings`, `dispatch_start`, `a2a_send`, `phone_*`, `secret_store`, etc. | Refused at `node` (never reaches hub/manager) and excluded from `tools/list`. |

## 4. Narrow Tool Allowlist

### 4.1 Phase 1 Allowlist (Recommended Default)

- **`web_publish`** (only):
  - `action: "publish"` (default): drafts or updates a static site (`source_kind: "agent_session"`, machine + `desktop-agy-<uuid>` provenance). First publish always requires owner confirmation on phone or web (`OutwardWrite: true`, hard-blocked from `agent.delegate`). Same-session auto-update applies only if explicitly opted in by the owner for that exact Desktop session and no boundary widens.
  - `action: "list"`: read-only listing of **this Desktop conversation's own** published pages and pending drafts (no capability tokens, no other sessions' pages). Covers reading published pages without adding a separate tool.
  - `action: "withdraw"`: cancels a pending draft created by this Desktop session before confirmation.
  - `action: "unpublish"` and `from_view`: remain strictly assistant-only (already enforced in `webpublishadapt`).

### 4.2 Proposed Optional Additions (Deferred Unless Approved)

- **`phone_notify`**: Owner-only push notification when a long Desktop job finishes. Already gated by Persona's notification gate (`evaluatePhoneNotifyGate`, push cap, privacy redaction, audit log) and never messages third parties. However, Antigravity Desktop has local notifications and `persona-node notify` already exists separately, so keeping Phase 1 to `web_publish` alone minimizes surface area.
- **Reading published pages**: Already provided by `web_publish` with `action: "list"` (session-scoped); no separate tool is needed.

### 4.3 Explicitly Excluded (Never Opened to Desktop Conversations)

- Settings (`persona_settings`), mail and external messaging connectors (`mail_*` and connector tools), phone personal data (`phone_contacts`, `phone_calendar*`, `phone_reminders*`, `phone_location`, `phone_health`, `phone_photos`, `phone_clipboard*`), task dispatch and agent control (`dispatch_*`, `task_spawn`, `task_plan`, `task_review`, `agents_*`, `a2a_*`, `agent_communication`), credentials (`secret_store`, `onepassword_*`), `file_transfer`, knowledge base (`kb_*`), and assistant-only tools (`ask_user`, `notify_user`, `schedule_followup`, `home_terminal_read`).

### 4.4 Server-Side Enforcement & Audit Trail

- `node` enforces `desktopAllowedTools` unconditionally for any verified Antigravity Desktop caller on `mcp.tools`, `mcp.call`, and `cli.call`.
- On `mcp.tools`, `node` passes `tool_set: "desktop"` so the manager skips phone/connector/agent discovery (fast local-first `tools/list`, no unnecessary phone RPC retries), then `node` independently filters the reply to `desktopAllowedTools` and clears `Folding` / `DeferLoading` so `web_publish` is exposed directly.
- Every Desktop tool decision (allowed or refused) writes a structured node audit log entry `(session_id, tool, transport, attribution_tier, outcome/reason)` without logging page contents or secrets; `web_publish` additionally persists `source_kind: "agent_session"`, `source_machine_*`, `source_session_*`, and `published_artifact_audit` rows on the hub.

## 5. Mounting & Tool Discovery

### 5.1 Comparing Mounting Options

1. **Option A — Reconcile `"persona-desktop"` in `~/.gemini/config/mcp_config.json` (Recommended)**:
   - Universally read by Antigravity Desktop and IDE (including machines where `~/.gemini/config/mcp_config.json` currently exists as a 0-byte file).
   - Safe merge semantics:
     - Missing or empty/whitespace-only file -> initialize `{"mcpServers": {}}`.
     - Existing valid JSON object -> preserve all top-level keys and all other `mcpServers` entries verbatim; upsert only `"persona-desktop"`. Never overwrite a user's own `"persona"` entry.
     - Malformed/non-object JSON -> log a warning and leave the file untouched.
     - Atomic temp-file + rename write, resolving symlinks first (preserving dotfiles symlinks, matching `agyhooks.go`).
   - Entry written:
     ```json
     {
       "mcpServers": {
         "persona-desktop": {
           "command": "/Users/alice/.persona/bin/persona-node",
           "args": ["mcp"],
           "env": {
             "PERSONA_MCP_SCOPE": "desktop"
           }
         }
       }
     }
     ```
     (`command` uses `stableAgyHookBinIn(n.bin, n.dir, n.home)` so upgrades do not leave stale paths and `persona-node`-only machines work; `PERSONA_HOME` is added only when `n.dir` is non-default.)
   - Opt-out & test isolation:
     - Respects `~/.persona/agy-desktop-mcp.off` and `persona-node node agy-desktop-mcp [status|install|uninstall]` (mirroring `agy-hooks`).
     - Reconciles only when `n.sessionScope == nil` and Antigravity Desktop is present (`~/.gemini/antigravity`, `~/.gemini/antigravity-ide`, `ANTIGRAVITY_APP_DATA_DIR`, or an `antigravity-desktop` runtime connects). Tests run with temporary `n.home` / `n.dir` and never touch real user config.
2. **Option B — Native Antigravity Plugin (`~/.gemini/config/plugins/persona-desktop/{plugin.json, mcp_config.json}`)**:
   - Never edits `~/.gemini/config/mcp_config.json` and lets users toggle the plugin in Antigravity Settings -> Plugins (matching `agyhooks.go`'s `persona-agy` plugin and `media-guard.js`).
   - Trade-off: depends on plugin-scoped `mcp_config.json` loading in every Desktop build and may prefix/namespace tool names.
3. **Option C — CLI / env injection only (Not recommended as primary; kept as secondary)**:
   - Persona does not spawn Antigravity Desktop or its user-opened conversations, so it cannot inject per-conversation env or tool declarations. Without MCP mounting, Desktop conversations cannot discover `web_publish` automatically.
   - Keeping `persona-node tool web_publish` working as a **secondary** path ensures explicit CLI calls inside Desktop `run_command` work with the exact same verification and allowlist.

### 5.2 Coexistence with Antigravity CLI (`agy` & `agy acp`)

`~/.gemini/config/` is shared between Antigravity Desktop and `agy` CLI:
- Naming the entry `"persona-desktop"` avoids colliding with `agy acp`'s per-session `"persona"` MCP server.
- Because the entry sets `PERSONA_MCP_SCOPE=desktop`, when `agy` CLI or `agy acp` spawns `"persona-desktop"`, `node` sees that its peer does **not** descend from Antigravity Desktop's `language_server` and returns `tools: []`. CLI/ACP sessions get zero duplicate tools, and isolated Inbox/Guest sessions already pass `--include-default-customizations=false`.

### 5.3 How the Shared MCP Server Tells Which Conversation Is Calling

Antigravity Desktop spawns one shared `persona-node mcp` process as a direct child of `language_server` (`runtimeIdx == 1`):
- `tools/list` has no conversation context; `node` verifies direct Desktop `language_server` ancestry and returns the narrow allowlisted catalog (`[web_publish]`) if web publishing is available on the hub.
- `tools/call` attributes the caller conversation per invocation via the 2-tier fail-closed chain in Section 3.2: (1) host-supplied JSON-RPC `params._meta` (`conversationId`/`cascadeId`/`sessionId`), or (2) if `_meta` is omitted, `session.resolve_call` against the connected `antigravity-desktop` companion matching a strictly unique live `RUNNING` `MCP_TOOL` step in `language_server`. Ambiguity or ended sessions always fail closed.

## 6. Entry-Hub / Unified Web Publishing Integration

Web publishing must land in one unified place regardless of which hub a computer connects through, with no visible difference between hubs in UI or error messages.

Desktop conversations do **not** introduce separate entry-hub-to-center routing. Instead, Desktop `web_publish` calls flow through the standard `node -> hub -> assistant/webpublishadapt` path and reuse the general unified web-publishing forwarding mechanism (where a member/entry hub without `artifacts.public_origin` configured forwards artifact API and bus operations transparently to the center hub).

### Integration Contract with Unified Web Publishing

1. **Manager bus RPC forwarding**: `webpublishadapt.Port` checks `artifacts.config` (`Available`) and calls `artifacts.blobs.has`, `artifacts.blob.put`, `artifacts.draft.submit`, `artifacts.draft.bind_card`, `artifacts.draft.withdraw`, and `artifacts.conversation.list` on its hub. Unified web publishing (#26468) forwards all of these bus RPCs — plus `EventArtifactDraftSettled` settlement events and confirmation card answers — transparently from entry/member hubs to the configured publishing hub.
2. **Topology-free errors**: Refusals when web publishing is unconfigured or temporarily unreachable must never leak "entry hub" / "member hub" / "center hub" wording; they should tell the user plainly what is unconfigured or unavailable and where to enable it.
3. **Provenance preservation**: Forwarding must preserve `source_kind: "agent_session"`, `source_machine_id`, `source_machine_name`, `source_session_id` (`desktop-agy-<uuid>`), and `source_session_title` so confirmation cards, published-page listings, `action: "list"`/`"withdraw"`, and same-session auto-update match cleanly.
4. **Local `source_path` reads**: `webpublishadapt` reads local files via the node connection on the manager hosting the Desktop computer and uploads only deduplicated content-addressed blobs over `artifacts.blob.put`, so the center hub does not need direct node connectivity to that computer.
5. **Single-owner auto-bind**: `ResolveArtifactManagerOwner` on the publishing hub must allow single-owner auto-binding for forwarded drafts from an entry hub's built-in assistant manager with zero manual binding.

## 7. Actionable Refusal Messages

| Refusal condition | Error message direction |
| --- | --- |
| Arbitrary local process calls `web_publish` | `web_publish requires a verified local Persona session: run it from Persona Assistant, a Persona-managed Agent session, or an active Antigravity Desktop conversation with Persona Link / persona-node running on this computer.` |
| Desktop caller invokes disallowed tool `<tool>` | `<tool> is not available in Antigravity Desktop conversations (allowed tools: web_publish). Use Persona Assistant or a Persona-managed Agent session for this tool.` |
| Desktop companion disconnected / offline | `web_publish is unavailable in Antigravity Desktop: the Antigravity Desktop companion is not connected to the Persona node on this computer. Check that Persona Link / persona-node is running.` |
| Conversation ended / archived / ambiguous attribution | `web_publish is unavailable: this Antigravity Desktop conversation is no longer active or could not be uniquely identified. Continue the conversation in Antigravity Desktop and try again.` |
| Web publishing disabled or owner unbound | Reuses existing unified/localized `web_publish` and `artifacts.manager_owner_unbound` errors (pointing to Settings / Hub Admin, with no hub-topology jargon). |

## 8. Planned Code Changes by Area

Note: **No changes** to model selection (`model pick` / `requested_model`) in `server/internal/assistant` or `server/internal/node`.

- **`server/internal/node`**:
  - `agy_desktop_tools.go`: Desktop allowlist (`desktopAllowedTools`), Desktop lineage & caller resolution (shared MCP + CLI + live-step correlation + Turn-1 `session.verify`), audit logging, actionable refusals.
  - `agy_desktop_mcp.go`: Safe reconciliation of Antigravity MCP config (`~/.gemini/config/mcp_config.json`), opt-out file, `node agy-desktop-mcp` CLI subcommand, test-isolated under `n.home`/`n.dir`.
  - `agy_desktop_pids.go`: Liveness check for fallback `hub_<port>.json` PIDs; yield to explicit `runtime.host_pids`.
  - `runtimes.go`, `runtimes_registry.go`, `runtimehost.go`: `hostProcIDs` (`osproc.ProcIdentity`), `hostPIDsSet`, `ownsLive` / `uniqueLiveSessionWithSuffix` (never falling back to `b.known`), `caps.verify_session` & `caps.resolve_call`.
  - `clicall.go`, `hooks.go`, `node.go`, `agydesktopbridge.go`: Enforce Desktop allowlist on `mcp.tools`, `mcp.call`, `cli.call`; handle `mcp_scope: "desktop"` (`tools: []` for non-Desktop callers, no folding on Desktop); trigger Turn-1 verify/publish; trigger MCP config reconciliation when Desktop is present.
- **`server/internal/mcpserver` & `server/internal/nodeclient` & `server/internal/assistantwire`**:
  - Forward `PERSONA_MCP_SCOPE` as `mcp_scope` on `mcp.tools` / `mcp.call`; define `ToolSetDesktop = "desktop"` on `MCPToolsQuery`.
- **`server/internal/assistant`**:
  - `fleet_tools.go` & `fleet_events.go`: Support `tool_set: "desktop"` in `sessionMCPToolsVisible` to return only allowlisted Desktop tools (`web_publish`, gated by `AgentDiscoveryAllowed`) without phone/connector discovery or folding.
- **`server/internal/hub`**:
  - No separate entry-hub routing (reuses the unified web-publishing forwarding mechanism). Existing `artifacts_bus.go` and `db/artifacts.go` already record `agent_session` provenance and single-owner auto-bind audit.
- **`integrations/runtime-sdk` & `integrations/antigravity`**:
  - `runtime-sdk/lib/runtime.js`: Add `rt.hostPids(pids)` (`runtime.host_pids` + `hello.host_pids`), optional driver `verifySession` (`caps.verify_session`) and `resolveCall` (`caps.resolve_call`).
  - `antigravity/lib/desktop.js`: Emit/clear `rt.hostPids([hub.pid])` on hub discovery/offline; implement `verifySession` and `resolveCall` against the local Desktop `language_server`.
  - Regenerate embedded `server/internal/runtimepkg` (`go generate ./internal/runtimepkg`).
- **Tests**:
  - Node unit tests (`server/internal/node`): Desktop-derived MCP and CLI calls succeed for `web_publish` and attribute `desktop-agy-<uuid>`; arbitrary local processes are refused; disallowed tools (`mail_send`, `persona_settings`, `dispatch_start`, `a2a_send`, etc.) are refused; cross-conversation spoofing and PID reuse are refused; `mcp_config.json` merge preserves existing entries, handles empty/corrupt files, and never touches real user config.
  - End-to-end test (fake hub + fake Desktop runtime + real `node.sock` / `mcpserver` / `cli.call`): works with zero owner binding; creates a pending draft whose source is `agent_session` (`desktop-agy-<uuid>`); only allowlisted tools work; once the conversation ends (unlisted / `offline` / archived) or the runtime disconnects, calls fail again.
  - JS unit tests (`integrations/antigravity/test/desktop.test.js`, `integrations/runtime-sdk/test/`): `hostPids`, `verifySession`, and `resolveCall` (unique match, 0 matches, ambiguous 2 matches).
