# Card actions fixtures

These cases pin each pending card's class and its secondary actions as the hub declares them (#24104,
`schema/wire/card-actions.schema.json`). One table for every client: the Go side is held to it (`server/internal/proto`
for an Agent's cards, the reply draft and the write-back; `server/internal/assistant/todo/projection` for task
decisions), and the web and iPhone clients can read the same file when they move to these fields.

`cases.json` has `schema_version: 1` and `cases`. Each case has a descriptive `name`, a `description`, an `input`, the
`expected` card (`PendingCard`: `card_class` and the ordered `actions`, each `{key, disabled?}`; `{}` for no card at
all), `today`, what each client did before it read `card`, and, where they differed, `decided`: the behaviour decided
(`rule`) and what each client changes to follow it (`web`, `ios`; absent when nothing).

`input.shape` says where the card is carried and what the rest of `input` is:

| shape | Carried as | `input` |
| --- | --- | --- |
| `decision` | `TodoDecisionAsk.card` on the to-do's `ask` | `facts`: the to-do as the projection reads it (`ask`, `supervision`, `decision_review`, `done_at`); `expired`: the ask is an expired question's form |
| `interaction` | `Interaction.card`, written by the card's own JSON | `interaction`: the card as the wire carries it |
| `reply_draft` | the `message` feed item's `body.card` | nothing: every waiting draft has the same card |
| `write_back` | the `inbox_suggestion` feed item's `body.card` | nothing: the class only; its buttons are the item's suggestion's `offers.actions` (`spec/fixtures/inbox-offers/suggestions.json`, `later` among them) |

## What the actions are

Only the actions beside the answer: putting the card aside (`later`, `dismiss`), answering it another way
(`ask_in_main`, `ask_in_direction`, `write_other`), declining a question (`skip`) and answering it on the computer
(`hand_back`). A card's own answers (options, Allow and Deny, Always allow, a sender, editing the text), navigation
(View in Chat, Open in Inbox), a client's own second confirmation and recovery (retry, reopen) are not actions here.
A decision's fixed answers (`decide_yourself`, `not_what_i_asked`, `explain_first`) stay in its `responses`.

`ask_in_direction` is offered only on a task decision whose owning to-do resolves to a **current conversation-backed
direction leader** (the explicit `direction_id`, else the supervising conversation, else the origin, accepted by the
manager's current-leader predicate). Its optional `target` is that leader conversation id; the client opens it and
quotes the decision into its composer without sending or answering the card. Cards with no direction owner do not list
the action. `ask_in_main` keeps its existing destination (the current main chat, resolved client-side, no `target`).

The words, the menu groups and where a client draws each action are the client's; both clients draw them as decided
below. A task decision, a reply draft and a write-back group their ⋯ with the same two titles, "Put it aside" and
"Answer another way" (the web client's `assistant-decisionrow.menu_aside` and `menu_another`); an Agent's question
does not group its ⋯.

`disabled` means drawn but not usable, for a reason the hub knows. Today that is Don't handle (`dismiss`) on an ask
no decision review waits on (no `decision_review`: the to-do is done, its review moved on, or the ask is a verification
or an expired question): the hub's dismiss route refuses it then (`409 decision_review_changed`). The web client draws
it usable there and shows that error when it is pressed; the iPhone client greys it. A blocked decision (its recorded answer refused, `delivery: "blocked"`, #25490) is the exception: its Don't handle is usable and goes through the asks route's `decline`, which hands the recorded answer to the supervisor (#25534), and it offers no other way to answer. A client's own reasons (a request
under way, a device that may not answer this session) apply on top of any action.

## Which behaviour the table follows

The hub declared the web client's earlier rules first (#24104), with Don't handle disabled where the hub's own route
refuses it. Where the clients differed, the behaviour was then decided (main session decision, 2026-12-06; #24221) and
the hub declares that; each such case says it in `decided`. `today` keeps what each client did before, `today.differs`
the actions that differed, and `today.ios` says "not checked" where that client was not read.

What the hub declares differently from the web client's earlier rules:

- The assistant's own question (`ask_user`) never offers `hand_back`.
- The manager's check on an Agent repeating one tool offers `skip` when it can be taken back.
- A command waiting for typed input offers `hand_back` unless `no_hand_back`.

What the clients do with what the hub declares:

- `later` and `dismiss` on a task decision are drawn only in the Needs you tray: not in a task's detail panel, a
  conversation's tasks panel or the card slot above an Agent conversation's composer, where the web client drew them,
  nor on the To-dos board. `later` is always usable; it puts the card aside on that device.
- A decision with options offers no Complete directly; a decision without options keeps Finish now.
- `write_other` on a task decision is written inline in the card; on the iPhone client Other… collapses by default and
  opens an input in the card instead of opening the task.
- `write_other` on a triage card (`persona_triage`) that this device cannot answer is not drawn, nor on a tool loop's
  check (the hub takes only its two options).
- Where each action goes:

| Card | Actions |
| --- | --- |
| Task decision | `later` and `dismiss` in the ⋯, Put it aside (Needs you tray only); `ask_in_main` in the ⋯, Answer another way, with the fixed answers of `responses` and the options past the fourth; `write_other` a row under the options |
| An Agent's question | On web, `skip` beside the answer controls; `hand_back` in the card's header; `write_other` the last option row |
| An Agent's other cards (plan, permission, terminal, form, command input, tool loop check) | `hand_back` under the body; `skip`, where there is one, in the ⋯ |
| Reply draft | `later` and `dismiss` in the ⋯, Put it aside |
| Write-back | `later` in the ⋯, Put it aside |
