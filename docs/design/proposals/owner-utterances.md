# Proposal: the owner's own words, sorted into tasks, and a progress conversation on return

Status: proposal for #22393. It joins two proposals already in flight: the To-dos redesign
(`docs/design/proposals/todos-redesign.md`, #10174) and the split of tasks into a Task Kernel and two modules (#19908).
It builds on the `owner_messages` read tool and its source rule (#22324), which it reuses rather than repeats.

Audience: the owner who works with many Agents at once on several computers (the Agents tab and the main chat). Nothing
here adds a setting or a word to the Assistant experience; the result shows up as one card in the main chat.

## 1. The problem

The owner sends an Agent a message in herdr, and the Agent works on it for an hour. Meanwhile they hand three other
Agents other work, from the phone, the web and the terminal. Then:

- they forget what they asked of whom;
- an Agent asked them something and nobody answered;
- back after lunch, they cannot rebuild the picture without opening every pane.

**Goal**: every request gets an answer, and every matter has a place. Back after a while, one screen tells the owner:

1. what they care about right now (the matters, in their own words);
2. how far each one got;
3. what is waiting for their decision;
4. which of their messages got no answer.

**Not in this version**: changing how Agents work; deciding for the owner; sending messages to a run from the task page
through a steward (stage 3 of #10174, see section 8).

## 2. What changes in the starting point

The To-dos redesign starts from the to-do: a paper, a timeline of what happened to it, and a steward that relays
messages to it. That keeps the to-do as the unit the owner has to create, file and keep up to date. In practice the
owner rarely creates a to-do; they **say things**, in the main chat and in terminals, and the to-do is at best a
container someone filed afterwards.

This proposal starts from the owner's own words instead:

- **The source of truth is what the owner said.** Every message the owner wrote, in Persona or at a terminal, is kept
  as an utterance.
- **Matters are derived from the words.** A model sorts each utterance into a task, a new task, "not a task" or "not
  sure". The tasks live in the Task Workspace module of #19908, each carrying the owner's own words.
- **Progress is read, not reported.** A progress conversation reads the Agents' sessions after the owner's last
  message and writes back, per utterance, what the Agent answered, and per task, how far it got.

The to-do paper of #10174 remains the place to look at one task; this proposal changes what feeds it.

## 3. Principles

1. **Code moves and records; it does not judge meaning.** Code collects, stores, deduplicates, keeps cursors,
   triggers, delivers and enforces permissions.
2. **The model reads the original text for every semantic question**: which task a message belongs to, what the Agent
   answered, how far a task got, whether it waits for the owner, whether it is done, whether it is stuck. Code may hand
   the model evidence, never a verdict. There is no rule such as "a finished turn means answered" or "quiet for 60
   seconds means done".
3. **Facts with a record are settled by code.** "Who typed this line" has records: Persona's send ledger, relay
   envelopes, notices, another session's earlier tool call carrying the same words. An exact match on those is more
   accurate and cheaper than a model.
4. **Default to the owner only where nothing says otherwise, and say so.** A terminal line with no evidence of another
   sender counts as the owner's, marked "no sender evidence".
5. **The owner's words stay private.** They are kept only in the manager's database, never pushed, and not readable by
   extensions.

## 4. The pipeline

```mermaid
flowchart LR
  A[Persona chats<br/>phone, watch, web] --> C
  B[Agent sessions<br/>on each computer] -->|node, private report| C
  C[Source rule<br/>#22324, by code] -->|owner's words only| Q[(owner_utterances<br/>core)]
  Q --> T[Triage batch<br/>inbox.triage model]
  T --> W[(Task Workspace<br/>tasks, progress)]
  W --> P[Progress conversation<br/>on return or on request]
  P -->|reads| B
  P -->|writes| R[(utterance_responses<br/>task progress)]
  P --> K[Live card<br/>in the main chat]
```

## 5. Capture

### 5.1 Sources

- **Persona conversations** (phone, watch, web): the manager already has every user line. The owner's own app send is
  proven by the hub's principal; a line carrying a message source (relay, notice, A2A, meeting, weekly review) is not
  the owner's (`prompts.ItemSource`, `searchtext.IndexText`, #22046).
- **Messages the owner sent an Agent from the app**: recorded since #22076 (`owner_agent_words.go`, work event
  `owner_input`).
- **Lines typed at a computer into an Agent session**: new. The node reports them, privately, as they arrive
  (section 5.3). Claude Code gives the text in its `UserPromptSubmit` hook; runtimes without such a hook (Codex and
  others) are read from their transcript when the turn is written, measured per runtime before it is relied on.

### 5.2 Who wrote it: reuse #22324, do not fork it

#22324 (`owner_messages`) already settles, for any user line, which of these it is: the owner's app send
(`owner_app`), typed at the computer (`owner_typed`), Persona's send route without the owner's record
(`persona_send`), a relay, another Agent (`agent`), or the system. Its order of evidence, strongest first:

1. the owner-input record of the owner's own app send;
2. another session's tool call that carried the same words before the line arrived (herdr or tmux typing into a pane,
   `agent_send`, a message file), matched on whitespace-free windows of the words; only calls **before** the line
   count, because Agents copy the owner's words into reports afterwards;
3. the send route's client message id without the owner's record;
4. nothing: typed at the computer, "no sender evidence".

It was measured on one real hub over the fixed window [2026-11-20, 2026-12-04) UTC and on two days of one computer's
Claude Code sessions (`#22324`, its lane report): 4,816 Agent-session lines sent by other Agents against 1,978 typed with
no sender evidence; 18 of 20 sampled rows right, the two misses being lanes whose sender session had already left the
node's session list. Widening the sender search from live sessions to every transcript on disk is in progress there.

This proposal **uses that rule as is**, in two new places:

- **at arrival**, so each new line is judged once and stored (section 6), instead of re-reading every transcript per
  question;
- **on the node**, which sees every local transcript and can gather the sender evidence (rule 2) without the manager
  reading other sessions through the network.

The rule's code moves to one shared place when #22324 merges, so `owner_messages`, the weekly review and the queue call
the same functions. Changes to the rule are made with #22324, not here.

### 5.3 The node's private report

A new node-to-manager report, sent only to the manager and never in the session events the apps receive (today
`node/hooks.go` `promptSource` sends no text for exactly that reason):

- computer, session id, runtime, herdr workspace and tab title, directory, session title;
- time, text, the transcript item id;
- **evidence** the node gathered: an envelope, relay mark or notice mark on the line; and the same-computer tool calls
  of other sessions in the 30 minutes before arrival that carried the same words (session id, time, matched window).
- Cross-computer `agent_send` is recorded by the hub before it is sent; the manager adds that evidence itself.

Reliability: the node queues reports while offline and replays them when it reconnects; the idempotency key is
(computer, session, item id); copies made by `resume` and `fork` are merged on (computer, second, text). Directories
the owner already excluded stay excluded; text that looks like a secret or token is masked before it leaves the node.
The node saves queue changes and new copy keys immediately in `owner-lines.json`. Reader positions are saved with
those changes, at most once a minute on their own, or when the node shuts down cleanly.

**As built (#22405)**: `agents.owner_lines` (docs/protocol/protocol.md, its row; `server/internal/node/ownerlines.go`);
the manager's intake joins it in the assistant's `ownerwords` subpackage with the queue (#22402).
The text comes from the transcript, not the `UserPromptSubmit` hook: the hook's event reaches the apps, fires only where
Persona's or the global hooks run, and comes before the line has an item id; the transcript has every runtime's lines
(Claude Code and Codex share one parser). The report carries the line's own marks and, for a typed line without one,
the sender found by the node's one matcher (`findSenders`, #22324), so the node never matches words with a rule of its
own.

Measured on one Mac's Claude Code transcripts over [2026-11-20, 2026-12-04) UTC with #22324's rule over every
same-computer tool call: 1,491 user lines in 127 sessions (57 more were resume or fork copies), 1,242 another Agent's
(1,098 carried by a herdr call, 124 by a message or brief file, 20 Claude Code peer messages), 247 with no sender
evidence, 2 other. Of 54 lines checked by hand, every Agent verdict was right; of 20 "no sender evidence" lines, 3 were
sent by an Agent on another computer and 2 more probably by the assistant on the hub, so about 2.5–4% of all lines, and
15–25% of the lines counted as the owner's, are another sender's. The manager's own evidence of the assistant's sends
(cross-computer `agent_send`, above) is what closes most of that gap. One finding for the shared matcher: when the
candidates are capped, ranking them only by time let calls that share boilerplate with a line (a lane's name, a brief's
opening) crowd the real sender out; ranking by how much of the line a call carries kept it.

### 5.4 Can herdr mark its own input?

Checked on 2026-12-04 (#22324's measurements): the herdr server log records only the request id prefix of
`agent.prompt` (`persona:` or `cli:`), not the target pane, the text, or `pane run`, `send-text` and `send-keys`, and
keeps about a day. So herdr cannot yet tell keyboard input from input sent through its API. The better long-term fix
is sender-side marking: herdr keeps a short ring of what each API call typed into which pane, and the node compares
exactly instead of by text windows. That is a request to herdr, tracked separately; until it exists the text-window
match of section 5.2 stands.

### 5.5 What is still wrong, and how it gets fixed

Lines the rule cannot see through: `send-keys` after `ssh` to another computer, an Agent that rewrites the owner's words
before sending, text written to a file and then `cat`-ed in. The triage model may mark a line that clearly reads as an
Agent's relay as "not sure"; the owner's correction becomes a **new evidence rule** (a prefix, a sender), not a
permanent job for the model.

## 6. Storage

### 6.1 `owner_utterances` (core, in the manager's database)

Core, because the weekly review and the progress conversation both read it and neither is the other's module.

| Field | Meaning |
| --- | --- |
| `id` | the utterance |
| `at` | when it arrived |
| `channel` | `persona` (a Persona conversation, or an app send to an Agent) or `terminal` |
| `machine`, `session`, `item` | where it is; (machine, session, item) is unique |
| `tab_title`, `directory`, `conversation_title` | context the triage model reads |
| `text` | the owner's words (masked secrets) |
| `source`, `evidence` | the #22324 category and its evidence (JSON) |
| `triage_state` | `pending`, `sorted`, `not_owner` |
| `triage` | `task:<id>`, `new:<id>`, `not_task`, `unsure`; with the reason, model and prompt version |
| `corrected` | the owner's correction, if any, with its time |

Only lines judged the owner's are stored as `pending`; lines judged to be another sender are not stored (the
`owner_messages` tool still lists them on demand). Retention follows `session_work_events` (30 days) until the owner
decides otherwise (section 11).

### 6.2 `utterance_responses` (core, written only by the progress conversation)

| Field | Meaning |
| --- | --- |
| `utterance` | the utterance answered |
| `summary` | what the Agent did with it, in a sentence or two |
| `kind` | for ordering only: `waiting_on_you`, `working`, `answered`, `no_answer`, `settled` |
| `basis` | the turns and files read |
| `updated_at`, `writer` | which progress run wrote it |

### 6.3 Task progress (Task Workspace module)

Each task's rolling summary and state (done and waiting for review, stuck and on what) live in an additive table of the
Task Workspace module, keyed by the Task Kernel's task id, as #19908 requires for new module data. The table shape is
agreed with #19908's owner before it is written.

### 6.4 Read access

- `owner_messages` (#22324) stays the on-demand reader over transcripts.
- A modapi port gives the queue to the Task Workspace module (triage) and to the weekly review (`OwnerWords` and
  `OwnerAgentWords` move to it once its counts match theirs over a fixed window).

## 7. Triage

- **When**: every 5 minutes, or at 20 pending utterances; at once when the owner comes back (section 8).
- **Model**: the configured triage model, `model_config.inbox.triage`, through a new purpose under it so it can be
  pointed elsewhere.
- **Input per batch**: the pending utterances with their source, project, lane, tab title, directory and a few turns of
  context around each; the owner's open tasks (title, summary, latest utterances, linked sessions); "this session's
  recent utterances went to task X" as a hint, never a rule; the project's knowledge summary; recent corrections as
  examples.
- **Output per utterance**: one of attach to task X, new task (title, project, lane), not a task, not sure; and the
  reason. The result is written into the Task Workspace (the utterance is attached to the task); a new task is marked
  new until the owner has seen it; "not sure" goes to the progress card for a one-line answer.
- **Corrections**: when the owner moves an utterance, the move is stored and fed to later batches as an example.
- **Module off**: with Task Workspace off, utterances stay `pending` and nothing is lost; turning it on sorts the
  backlog, newest first, within a bounded batch count.

## 8. The progress conversation

A Persona conversation on the hub. Every run starts with a fresh context and one state note: where it read up to, and
what it already told the owner.

**Triggers (first version)**

- The owner appears after more than 2 hours away: an app comes online or they speak in any conversation. The presence
  signal already exists (`assistant/owner_present_wake.go` `ownerAppeared`, today used to re-issue expired owner-only
  cards); it gains an away threshold.
- On request: "how's it going?" in the main chat, or the Progress button in the Task Workspace.

Later: a push when the owner first types at a terminal after being away; a section in the morning brief and the
evening review.

**Each run**

1. **List**: the tasks with new utterances while the owner was away, or whose linked sessions have new turns. Code
   lists them from cursors; nothing is judged here.
2. **Read on the computers**: for each task, every turn after the owner's last utterance in its linked sessions
   (`agent_read`), and the lane report, PR and CI when needed. With many tasks it reads them in parallel sub-tasks, one
   task each, and joins the results.
3. **Judge and write back**: per utterance, the response (what the Agent did, what it waits for, or nothing at all);
   per task, the progress summary, whether it is done and waiting for review, whether it is stuck and on what.
4. **Move things along, within its permissions**: nudge a stalled Agent, answer what it can answer; turn the owner's
   decisions into cards with options; anything sent outside, deleted or paid for is asked first, as today.
5. **Report**: one live card at the top of the main chat, "While you were away", built with `view_show` and updated with
   `view_update` as it reads, in this order: waiting for your decision (with options); your messages with no answer;
   done and waiting for you to look; in progress (one line each); new tasks and unsure sorting to confirm.

**Cost**: only tasks with new activity are read; no resident process, no polling; sub-tasks use a mid-tier model;
each run has a read budget, and what it could not finish is marked "not read yet" and continued next time.

**Next to today's supervision**: both run in the first version. Tasks Persona dispatched stay supervised as today; the
progress conversation reads supervision's conclusions and does not review acceptance again. Whether signal-driven
supervision shrinks later is a separate decision.

## 9. How this joins #10174 and #19908

### 9.1 To-dos redesign, stage 3 (#10174)

| Stage 3 item | Here |
| --- | --- |
| The derived timeline (stage 2, `todo/timeline`) | **Reused.** The utterances attached to a task and their responses become one more store the timeline reads. |
| `todo_activity` with an outbox (C13) | **Deferred.** The progress conversation writes progress to the Task Workspace table; an append-only activity log is not needed for this version. |
| The asks table (C7, C15) | **Deferred.** Decision cards use today's card and decision path. |
| Messages and the steward behind `todo_messages` | **Replaced** for progress: one progress conversation reads every task's sessions instead of a steward turn per to-do. Sending a message to a run from the task page is **deferred**. |
| Message states and receipts | **Replaced** by `utterance_responses`: a model-written response per owner utterance, instead of a delivery state per message. |
| Per-to-do timeline subscription, `send_now`, the to-do count unit, client op kinds | **Deferred**, unchanged. |

### 9.2 Three-domain split (#19908)

| Part | Here |
| --- | --- |
| Task Kernel: flat task identity and lifecycle | **Reused.** Triage attaches utterances to Task Kernel tasks and creates new ones through its create path. |
| Task Kernel: lifecycle event stream | **Reused** when it lands: the progress conversation's list step (section 8, step 1) reads it as one of its cursors. |
| `task-workspace` module | **Reused** as the home of the tasks, the attached utterances and the progress table (additive module tables). Its Progress button triggers a run. |
| `personal-todos` module | **Not touched.** An utterance sorted as "not a task" is not turned into a personal to-do. |
| `tasks_kernel` experiment flag | **Reused.** Triage and the progress conversation only write to the Task Workspace while it is on. |
| Core vs module placement | `owner_utterances` and `utterance_responses` in the core (the manager's assistant package, read by modules through a modapi port); task progress in the module. |

Table shapes and port names are agreed in #19908 before the PRs that add them.

## 10. Delivery

| Step | Content | Depends on |
| --- | --- | --- |
| 1 | This proposal | — |
| 2 | `owner_utterances` as a queue: Persona-conversation and app-to-Agent sources written at arrival with #22324's rule; the modapi port | #22324 merged |
| 3 | The node's private report of terminal lines: evidence gathered on the node, the same rule applied at arrival, offline replay, deduplication | step 2 |
| 4 | Triage batch: four outcomes, written into the Task Workspace, corrections as examples | step 3, #19908's Task Workspace |
| 5 | The progress conversation: the away trigger and the manual triggers, reading sessions, writing responses and progress, the live card | step 4 |
| 6 | Terminal-return push, morning and evening briefings; the weekly review reads the queue | step 5 |

Each step is checked on real data over a fixed window, with counts per source and a hand-checked sample, before it
merges.

## 11. Open questions

- How long the owner's words are kept (30 days to start, like `session_work_events`).
- Whether Lark and Telegram messages are collected too (not in the first version).
- Which model tier the progress conversation and its reading sub-tasks use.
- Whether the 2-hour threshold changes with the time of day (longer at night).
