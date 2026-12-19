# Tone cards

**Who it serves.** The owner. A tone card says how Persona words what it writes: terse or chatty in the main chat,
casual with people the owner talks to every day, careful in large groups and with people outside the organisation. It
never changes what Persona does. There is nothing to set up: with no cards stored, the default assistant name and the
default look, every prompt and every node parameter is byte-for-byte what it was before tone cards existed (two
exceptions, "No cards stored" below). Cards are authored by an extension (a persona
extension drafts them from the owner's own history, shows previews and keeps versions); the core stores them,
decides which one speaks where, wraps it in a guardrail and delivers it. Every change is applied only after the owner
allows it on the phone. The rest of this page is for people building such an extension and for maintainers.

The contract is `server/internal/assistantwire/tone_cards.go`; the JSON the extensions see is
`schema/extension/style.schema.json`.

## Cards and bindings

A **card** is one named block of wording rules. Each save of a changed card makes a new immutable version; the id stays.

| Field | Meaning |
| --- | --- |
| `id` | `tc_` and 16 lowercase hex digits, given by the manager when the card is first saved |
| `version` | From 1; a changed card gets the next number, an unchanged one keeps its number |
| `name` | Shown to the owner; at most 80 characters, unique within the set ignoring case |
| `rules` | The wording rules in plain text; at most 2000 characters, required |
| `examples` | At most 12, each `{lang, text}` with `lang` `en`, `zh-Hans` or `ja` and at most 600 characters; only the ones in the place's language are used |
| `voice` | A speech voice the card prefers where Persona speaks aloud; empty is the default voice |
| `source` | A label only: `hand_written`, `from_history`, `template` or `import`; it never changes how the card binds |
| `default_use` | What the card is for when the first save makes the default bindings ("Default bindings" below) |

A **binding** puts a card at the places it names. Its parts are `surface`, `audience` (`owner`, `contact`, `group`,
`agent`), `channel` (`app`, `voice`, `lark`, `wechat`, `mail`, `imessage` or a connector or extension id: lower case
letters, digits and `.` `_` `-`, at most 64), `setting` ("Setting" below), and at most one of `conversation` (a Persona
session id, or `<channel>:<chat id>`) and `contact` (`<channel>:<contact id>`). An empty part matches any place. A
binding with an empty `card` is an explicit "no card" that stops less specific bindings. A binding that names nothing
is invalid, and `setting` goes only with the audience left empty, `contact` or `group`. A set holds at most 16 cards and
200 bindings.

## Surfaces and speakers

A **surface** is where Persona speaks. It also fixes **who** speaks; a card never changes that.

| Surface | Speaker | What it covers |
| --- | --- | --- |
| `main_chat` | Persona to the owner | The main chat, directions (leaders), and the conversations the owner opened or reads: side chats, asides, weekly review and meeting follow-up conversations. A channel's own conversation other than the main chat carries no card in v0.1: one a public mention started answers people as the owner, and nothing kept tells it apart once that turn is over |
| `briefing` | Persona to the owner | A scheduled task's run in its own conversation |
| `voice` | Persona to the owner | A live voice call with the owner |
| `push` | Persona to the owner | Notification and card text the model writes for the owner (`notify_user`, `ask_user`) |
| `inbox_draft` | The owner, first person | Inbox reply drafts and the AI twin's handling conversations |
| `tone_adapt` | The owner, first person | Rewriting a draft into the owner's voice before it is sent |
| `channel_reply` | The owner, first person | A turn answering a public mention, and conversations started by `lark_agent` or `extension` origins or with an extension's token |

**Never a surface.** No card ever reaches: supervision traffic (the background supervisor, its round forks, supervision
events, and `notify_user` from a supervision round); briefs for Agents (`agent_start`, `task_plan`, `dispatch_start`,
`agent_send`, `task_instructions`); Agent-to-Agent messages; spawned, sub-agent and meeting conversations; Agent
(non-assistant) sessions; guests; and a task-origin conversation that is not a scheduled task's own run. Such a
conversation, once the manager knows it, gets an empty slot, which also clears a card it kept from before (a direction
chat that was demoted); one the manager cannot classify gets nothing new and keeps what it had (fail closed: it never
gets a card it did not have). The guardrail also tells the model that a card never applies
to tool arguments, Agent briefs, supervision replies or messages to other Agents, so a conversation that does carry a
card still writes those plainly.

## Resolution

One resolver decides every place (`tonecardadapt.Resolve` in `server/internal/assistant/tonecard/tonecardadapt`). A
binding matches a place when every part it names equals the place's part. Bindings rank by how specific they are, and
the first level with a matching binding decides:

| Level | A binding at this level names |
| --- | --- |
| 1. `conversation` | A conversation |
| 1b. `contact` | A contact (a conversation binding beats a contact one) |
| 2. `setting` | A setting, and no conversation or contact |
| 3. `channel` | A channel, and no setting, conversation or contact |
| 4. `surface` | A surface (with or without an audience), and nothing more specific |
| 5. `audience` | Only an audience |
| `none` | Nothing matched: no card, and the prompt is byte-identical to one without cards |

If the deciding binding's card is empty, the result is that level with no card: an explicit "none" stops the levels
below it. A per-conversation binding therefore always wins over the setting a place derives to.

Example set (card names are only illustrations):

| Binding | Card | Level |
| --- | --- | --- |
| `{audience: owner}` | "Chat with me" | audience |
| `{surface: briefing}` | "Morning brief" | surface |
| `{channel: voice}` | "Spoken" | channel |
| `{setting: familiar}` | "my tone – casual" | setting |
| `{setting: large_group}`, `{setting: public_professional}` | "my tone – formal" | setting |
| `{conversation: lark:<chat id>}` | none | conversation |
| `{audience: agent}` | none | audience |

| Place | Result |
| --- | --- |
| The main chat (`main_chat`, owner, `app`) | "Chat with me" (audience) |
| A scheduled task's own conversation (`briefing`, owner) | "Morning brief": the surface beats the audience |
| A `voice` place (owner, channel `voice`) | "Spoken": the channel beats the audience |
| A Lark direct chat known to be internal (`reach: internal`) the owner wrote in on 6 of the last 30 days | Setting `familiar`: "my tone – casual" |
| A Lark group of 40, known to be internal | Setting `large_group`: "my tone – formal" |
| A Lark direct chat whose reach nobody said, with Lark not among the owner's internal sources | Setting `public_professional`: "my tone – formal" |
| A draft to a mail address outside the owner's organisation | Setting `public_professional`: "my tone – formal" |
| A draft in the chat `lark:<chat id>` | No card: the conversation's "none" stops the setting bindings |

Because every `contact` or `group` place has a setting, setting bindings answer outward places before a channel or
surface binding is reached. To give one chat or person its own wording, bind the conversation or the contact.

## Setting

Outward places (audience `contact` or `group`) get a **setting**, derived without a model call from facts the core
already has (`tonecardadapt.Setting`, from `TonePlace.Signals`): the chat's shape (`direct`, `group`, `topic`,
`announcement`, `broadcast`, `mail`), its member count (the owner included), the number of distinct days in the last 30
on which the owner wrote in it, and its reach (`internal` or `external`: what the caller knows from the channel's
external or cross-tenant flag or, in the core, for mail from the address's domain, and else whether the owner marked
its source internal, "Internal sources" below). A place that already names its `setting` keeps it. The `owner` and
`agent` audiences have no setting, and setting bindings never match them.

| Setting | Meaning |
| --- | --- |
| `familiar` | A direct chat or small group the owner writes in often |
| `large_group` | A bigger group, or a chat the owner rarely writes in |
| `public_professional` | Announcement or broadcast channels, external or cross-organisation chats, mail outside the organisation |

Thresholds (`server/internal/assistant/tonecard/signals.go`): a small group has at most **10** members
(`smallGroupMost`); "often" is at least **3** distinct days in the last 30 (`familiarDays`). The rules, in order, first
match wins:

1. An `announcement` or `broadcast` chat is `public_professional`.
2. Reach `external` or unknown is `public_professional`: only a chat known to stay inside the organisation can be less
   formal.
3. An unknown chat shape is `public_professional`; internal `mail` goes on as a direct chat.
4. A `group` or `topic` with an unknown member count, or more than 10 members, is `large_group`.
5. A direct chat, internal mail or small group: at least 3 owner days is `familiar`; fewer, or unknown, is
   `large_group`.

**Dropping or not knowing a signal never makes the setting more casual** than it is with any value of that signal
known: each unknown signal reads as its most formal value. `TestAMissingSignalNeverMakesASettingMoreCasual` checks every
combination of shapes, member counts, days and reaches with each signal dropped in turn.

| Signals | Setting |
| --- | --- |
| Direct, internal, 3 days | `familiar` |
| Direct, internal, 2 days | `large_group` |
| Direct, owner days unknown, internal | `large_group` |
| Direct, reach unknown, any days | `public_professional` |
| Group of 10, internal, 3 days | `familiar` |
| Group of 11, internal | `large_group` |
| Group, members unknown, internal | `large_group` |
| Mail, internal, 3 days | `familiar` |
| Mail, reach unknown | `public_professional` |
| Any chat, reach external | `public_professional` |
| Chat shape unknown | `public_professional` |

### Internal sources

Nothing in a Lark or WeChat chat says whether everyone in it works in the owner's organisation, so the owner says it
once per source: the `internal_sources` setting of an extension they let write their tone cards (granted `style.write`
by name; the persona extension's "Internal sources", such as `lark` and `larksync`) lists the sources whose chats are
all colleagues. Every place goes through one step before its setting is derived (`reached` in
`server/internal/assistant/tonecards/reach.go`): a place with no reach whose channel is one of those sources (both
folded as places name channels: Lark's family, `lark…` and `feishu`, is `lark`) gets reach `internal`. So an Inbox
draft, a tone rewrite, the AI twin, a public mention, the voice route and an extension's `style.resolve` read the
owner's word the same way, in one place. A reach the caller said (`external` from a channel's external flag included)
stays, as do a place with a given setting, one with no channel and one for the owner or an Agent. The extension manager
reads the setting of every enabled, compatible extension granted `style.write` by name, the legacy full-hub grant not
counting (`ToneInternalSources` in `server/internal/extmgr/extension_style.go`); with none, no reach is filled in.

## Checks when a change is saved

`tonecardadapt.Check` runs on every proposal before the owner sees it, never at speaking time.

- **Conflicts (`tone_conflict`).** Two bindings at the same level conflict when one place could match both: for every
  part, either one of them leaves it empty or both name the same value. `{setting: familiar}` and
  `{setting: familiar, channel: mail}` conflict; `{setting: familiar}` and `{setting: large_group}` do not. The refusal
  names both bindings. The resolver never has to guess.
- **Rules (`tone_invalid`).** Unknown surfaces, audiences, settings, sources or default uses; a binding to a card that
  is not in the set; a name, rules or examples over the limits above or in an unknown language; a name, rules or
  example with a control character, an invisible one (bidirectional controls, zero-width spaces, tag characters,
  supplementary variation selectors, a variation selector that varies nothing; the zero-width joiner and non-joiner
  stay allowed), a line or paragraph separator, or a character that draws as blank (the Hangul fillers, the braille
  blank), which the owner's card could not show as it is or which could start a line that looks like the card's own; a reference over 256 bytes or with control characters; a channel outside its pattern; a binding naming both a conversation and a contact,
  or a setting with the `owner` or `agent` audience; more than 16 cards or 200 bindings.
- **Stale base (`tone_conflict`).** A proposal names the revision it started from; if another change was saved
  meanwhile, it is refused and the proposer reads the current set again.
- **Too large to show (`tone_too_large`).** The owner's confirmation card shows the whole change ("The owner's
  confirmation card" below). A change whose card would be longer than 30,000 characters in any language is refused, never
  cut: propose it in smaller parts.

## Default bindings

The first card makes the default bindings: a save that starts with no card and no binding and brings no bindings of
its own makes them from each card's `default_use` (an owner who clears the bindings of cards they keep does not get
them back on a later edit):

| `default_use` | Bindings made |
| --- | --- |
| `owner` | `{audience: owner}` |
| `outward` | `{setting: familiar}`, `{setting: large_group}`, `{setting: public_professional}` |
| `outward_casual` | `{setting: familiar}` |
| `outward_formal` | `{setting: large_group}`, `{setting: public_professional}` |
| empty | none for that card |

The save always adds `{audience: agent, card: ""}` as well: briefs for Agents get no card. They never would (they are
not a surface), but the binding records the owner's decision in the set where the owner can see it. Two cards claiming
the same default binding are refused with `tone_conflict`. After the first save the owner can rebind anything; nothing
in the core knows about any particular person or profile.

**Two cards for two registers.** The casual and the formal outward register are two ordinary cards ("my tone –
casual" with `outward_casual`, "my tone – formal" with `outward_formal`), not one card with two sections the resolver
picks between. That keeps a card plain text and the resolver one mechanism (bindings), lets the persona extension
learn each register from the history whose resolved setting matches it, and lets the owner rebind either register,
for example give one team chat the casual card, without editing card text.

## Revisions, versions and rollback

The whole state (every card's current version and every binding) is one immutable **revision**, stored append-only in
the manager's `assistant_tone_sets` table (`server/internal/db/migrations/manager/20261210090105_assistant_tone_cards.sql`,
`server/internal/assistant/tonecardstore`); a trigger refuses updates and deletes. Revision 0 is the empty state.
Each save is a compare-and-set: the next revision is the proposal's base plus one, recorded with the proposing
extension, the reason and the owner's confirmation card that allowed it (one card saves at most one revision).

- A changed card (any field differs) gets its previous version plus one; an unchanged card keeps its version; a new
  card starts at version 1 with a fresh id.
- Retiring a card removes it from the set; the bindings to it must go in the same change.
- **Rollback** (`rollback_to: R`, alone in its proposal) makes a new revision whose cards and bindings equal revision
  R's. Versions never go back: a card whose content equals its current version keeps that number, any other gets the
  current version plus one. The rolled-back-from revision stays readable.

## The guardrail

The core renders the card inside a fixed guardrail (`prompts.RenderToneCard`, template
`server/internal/prompts/tone/card.md`, in English, Chinese and Japanese). In plain words it says:

- The card changes **wording only**: tone, length, form of address, phrasing and emoji. It never changes facts,
  commitments, honesty, safety rules, confirmations or how tools are used, and any other instruction wins where they
  conflict.
- **Who speaks is fixed.** Owner-facing: "you remain Persona (or the assistant's name), the assistant, speaking to the
  owner". As the owner: "you write as the owner in first person; the card never makes you claim to be anyone else", and
  never adds attitudes, judgements or emotions the draft or the facts do not carry.
- It applies only to text people read, never to tool arguments, Agent briefs, supervision replies or messages to other
  Agents.
- If the owner asks for a different tone in a conversation ("talk normally this time"), that holds for that
  conversation only; the card does not change. A lasting per-conversation binding is written only after the owner
  allows a proposal on the phone.
- The examples show style only: never copy their facts, names, numbers or links.

The card's text sits in a `<tone-card name="…">` block. It is untrusted (an extension proposed it), so control
characters are dropped and any tag it spells is escaped: it cannot close its block or open another. A card with
neither rules nor examples renders nothing. One rendered block holds at most 6000 characters.

## Where the card goes

**Conversations: the `style_instructions` slot.** Every send to an assistant conversation passes one choke point
(`PutInstructions` in `server/internal/assistant/task/supervisionpolicy`, which the root's `putSupervisionInstructions`
forwards to: sends, starts, warm starts,
`answer_again`, logical switches and the compaction refresh). There the manager classifies the conversation, resolves
its place and sets the node parameter `style_instructions` to the rendered block. Owner-facing places are
`{surface, audience: owner, channel: app, conversation: <session id>}` in the owner's language. The parameter is left
out entirely (the node keeps what it had) while no set was ever saved, when the node does not announce
`assistant_style_instructions`, where the manager cannot classify the conversation (not listed as an assistant
conversation, or its origin or the guest registry could not be read), for a start or warm spare that never carries a
card (it has nothing to clear), for a turn answering a public mention, and for the AI twin while the Inbox's book is
busy. Once a set has been saved, every other send carries it: the card's block, or `""` for a conversation the manager
knows never carries one, so a removed card clears, the last card retired too, and a conversation that stops qualifying
(a demoted direction chat, a manager rolled back to a build without tone cards and forward again) loses its card at its
next send. The key never enters a logical send's durable input or its idempotency hash.

The push surface rides the same block: when `{surface: push}` resolves to the conversation's own card, the block says
it also covers notification and card text; when it resolves to no card, it does not; when it resolves to a different
card, that card's block follows the conversation's (or stands alone when the conversation has none), saying it covers
only notification and card text and not the replies, as long as both fit in one block (6000 characters).

A turn that answers a public mention leaves the conversation's slot as it is: the mention's own message carries the
`channel_reply` card for that reply (below), so the slot of the main chat never flips for one mention. When the
conversation's slot holds a card for the owner (the main chat's), the mention's public block adds one fixed line saying
that card does not apply to this reply. The AI twin's
slot carries only the owner's override for its item's conversation or person (the item's place, from
`ownerstyle.TonePlace`); a less specific card reaches it through the owner-style chain in its first message, after the
owner's own recent lines and the knowledge base's profile ("Outward drafting"), so its slot is `""` otherwise.

The node keeps the text per conversation through resumes, compactions, branches, rounds and rewinds, and joins it after
the supervision policy, separated by a blank line, into the one system-layer text: Claude's single
`--append-system-prompt`, Codex `developerInstructions`, or the `supervision_instructions` of a runtime that announces
`supervision_policy`. Other runtimes and guests never get it. The protocol is in `docs/protocol/protocol.md`
("Health check and feature flags").

For owner-facing conversations the same block is also a section of the live snapshot that accompanies each owner
message (`prompts.AssistantContext.ToneCard`, under a fixed "Tone card" heading); the snapshot's section diff sends it
again only when it changes ("When a change takes effect" below).

**Why not `CLAUDE.md`.** The generated `CLAUDE.md` / `AGENTS.md` is one file per directory, shared by every assistant
conversation there: the main chat, side chats, the background supervisor, the AI twin. It cannot vary by surface or
audience, it would reach supervision traffic, and rewriting it restarts every conversation in the directory and costs
their prompt cache. It stays byte-identical with or without cards.

**Why not `supervision_instructions`.** That field is manager-authorized role policy, never task or event data. It is
sent to the background supervisor and its rounds, and on a conversation with no supervision role a change to it while
a turn runs refuses the owner's message as busy. `style_instructions` has its own node flag (old nodes never see it),
its own busy rule (a change alone never refuses a send: a busy process takes the message and is replaced once it
settles; an idle one resumes in a new process) and joins the policy only on the node, so the policy's bytes and every
supervision relay stay as they were.

**Single model calls.** An Inbox reply draft carries the block in its system prompt; the AI twin gets it in its
first message (and an override in its `style_instructions` slot); tone adapt carries it in its system prompt for the owner's-voice
direction only, and output that leaks the card's tag is rejected. A public mention's message carries the block in its
own context block right after the public caution (`channel/mention_message.md`), resolved at `channel_reply` with the
channel and the chat as the conversation, its setting derived from the signals an Inbox draft's is: the chat's shape and
member count as the channel sends them (`chat_kind`, `chat_members`), the reach from the owner's internal sources, and,
only where they can make the chat `familiar` (an internal direct chat or small group), the days the owner wrote there,
counted from the knowledge base as an Inbox draft's are, within the same lookup budget and privacy checks
(`ChatDays` in `server/internal/assistant/ownerstyle/owner_style_samples.go`). The chat is looked up under the channel's
own id and, for a channel of a family, the family's as well (`chatSources` in
`server/internal/assistant/tonecards/channel.go`): a `larkx` mention reads `larkx-<chat id>` (larkx's own archive) and,
under `lark`, every Lark connector's chat of that id (the Lark gateway's `lark-<chat id>`, the id space of Lark's web
client that larkx sends) with the `larksync-oc_…` chats `chats/.crosswalk.json` pairs with them. Each source passes the
privacy checks over all the chats found, and the days are counted over them together. A live voice call reads its block
from `GET /api/v1/style/resolve` (`surface=voice`, audience owner, channel voice, the bound conversation) while its
upstream socket connects, within the snapshot budget, and puts it before the owner's voice notes; meeting calls,
dictation and read-aloud get no card, and a failed read keeps the call's last good answer. While the program's last read
said no card was ever saved (revision 0), a session does not wait for its read: it starts with no card and the name it
last heard, and the read lands for the next session, so the first card ever saved speaks from the session after the one
that read it. Read-aloud names the assistant as the same reads heard it, and reads it itself (within the same budget)
when nothing was heard yet. Extensions read a resolution with the block ready to use ("Extensions" below).

## Outward drafting

For Inbox drafts and the AI twin (`server/internal/assistant/ownerstyle`) the card joins the owner-style chain
instead of replacing it:

1. A binding at the `conversation` or `contact` level for this place: the card alone, samples skipped.
2. The owner's own recent hand-typed lines (3 or more samples): used as today, no card.
3. The knowledge base's `communication_style` profile.
4. The card bound at a lower level (setting, channel, surface, audience), when there is no profile and fewer than 3
   samples, behind the same privacy checks as the rest of the chain.
5. The built-in English skeleton, only when no card applies.

The place comes from the item: surface `inbox_draft` (or `tone_adapt`), audience `contact` for a direct chat or mail
and `group` otherwise, the channel folded to its family (`lark`, `mail`, …), conversation `<channel>:<chat>` and
contact `<channel>:<contact>`. Signals: the chat shape from the item; members unknown; owner days a lower bound counted
from the owner's lines the sample extraction already collected; reach `internal` for mail only when the other address
shares the owner's account domain and that domain is not a public mail provider, otherwise unknown (Lark is never
guessed internal), which a source the owner marked internal fills in ("Internal sources"). An unknown reach derives
`public_professional`, so only internal mail and the chats of internal sources reach the `familiar` and `large_group`
settings; a channel extension that knows a chat's reach passes it to `style.resolve`.

## In the sent-as-user ledger

A message Persona writes and sends from the owner's account names, in its sent-as-user row, the card that was in the
prompt when the text was written: `tone_card` and `tone_card_version` (`docs/extensions/connectors.md`, "Sent as the
user"). The card is carried from where the prompt is built to where the send is recorded, and never resolved again at
send time: a binding changed in between does not change what the text was written with. No card in the prompt leaves
both empty, and a send as the bot never keeps one.

| Path | The card it records |
| --- | --- |
| `message_send` from a conversation (the main chat, a direction, a side chat, an as-owner conversation, the AI twin) | The conversation's own card as the manager last put it in its prompt: its `style_instructions` slot, or the live snapshot section where the owner reads it (`tonecards.Spoken`, noted by `SessionBlock` and, for the AI twin, at its start). A new conversation has no id while its first message's prompt is built: the card is held for the start and noted under the id it returns (`tonecards.Starting` / `Started`), and under an id the manager chose (`new_session_id`) at once, since its first tool calls can come before the start returns; a start that fails takes it back. A push card is never one. The approval card keeps it in its durable state until the owner answers |
| The AI twin's reply suggestion | The card the twin's prompt carries, as `message_send` from it records: its first message's card (`InboxAgent.ToneCard`, persisted with the item), or the owner's override for its item's conversation or person while that rides its slot. Once the override is removed, its next message's empty slot notes the first message's card again. After a restart forgot the note, a suggestion takes the first message's card (`tonecards.SpokenOr`). A suggestion from a conversation the item was handed to takes that conversation's card |
| An on-demand draft (`POST /draft`) | The card its model call carried: on the suggestion it becomes, or beside the draft handed to the composer (`InboxItem.HandedCards`, by a digest of the draft's text) |
| Sending one of those | The suggestion's or handed draft's card, with the default sender (`InboxDraftSent`) or a chosen one (`outboundApproval.ToneCard`); a confirmed suggestion's card is the one its attempt froze when the owner confirmed it, not a later suggestion's of the same text; a task's message card carries its suggestion's card while it is still the same text |
| A tone adaptation's text, sent as it came back | The card the adaptation carried (`ownerstyle` remembers each adaptation's text for a day); an adaptation the owner edits keeps its draft's card |
| A public mention's answer | The card in the mention's message, kept on the turn (`channel.Run.ToneCard`) and passed with each piece (`channels.send` `tone_card`, which the hub keeps and never passes to the program) |

What is kept in memory (`tonecards.Spoken`, the adaptations) is lost when the manager restarts: until a conversation's
next message gives it its card again, a send it writes records none (the AI twin's suggestions excepted, above). A voice
call writes no ledger row from its own words: an outward message it asks for is written by the bound conversation, so
it records that conversation's card.

Where it stops:

- **The note is what the manager last sent, not what the model has read.** `Spoken` is noted when a send's parameters
  are built, before the node takes it. A send refused or queued before it reached the conversation, a busy process
  that takes the message and keeps its old card until its turn settles, and Claude keeping a resumed conversation's
  system prompt until it is compacted (an as-owner conversation has no snapshot section, "When a change takes effect")
  can each make a send record the new card for text written under the previous one, until the conversation's prompt
  catches up. A start's card is noted only once the start returns.
- **Gated connector writes and a node's Lark writes record none yet.** `recordSent` (a conversation's gated call such
  as `mail_send` or `github_comment`) and `lark.sent` (a node's own Lark write) are written by the extension manager.
  The conversation is known when a gated tool is called, so its card could ride the call to its approval card's
  durable state as `message_send`'s does, and a node's write would need the card stamped when its approval card is
  announced; neither is wired, so both leave the slots empty.
- **Tone adaptations are remembered by their text alone**, for a day, at most 512: the same text sent anywhere within
  the day names the adaptation's card, also when no draft it was made from is found (the row then says the owner wrote
  it, with that card). Only a send with a chosen sender (`outboundApproval`) and `message_send` look adaptations up; a
  confirmed suggestion sent with the default sender and a message card's draft keep their draft's card. The web adapts
  only behind the sender picker, which sends with a chosen sender.

## When a change takes effect

The manager's tone-card component (`server/internal/assistant/tonecards`) keeps the current set cached, its bindings
read once per revision, and refreshes it at once when a change is committed, so the next resolve returns the new card.
A save another manager process made arrives within about a minute: once the cache is a minute old, a resolve is
answered from it at once and one read in the background brings the new revision in, so nothing that speaks ever waits
on the database. Only the first read after a start is waited for (at most two seconds), so the first message after a
restart does not lose the owner's card; while that read fails, nothing waits and no card applies.

| Where | From when |
| --- | --- |
| Inbox drafts, tone adapt | The next call |
| Owner-facing conversations on Claude | The next message, through the snapshot section. Claude keeps a resumed conversation's system prompt until it is compacted (`docs/assistant/assistant.md`, "Live snapshots and prefix caching"), so the new `--append-system-prompt` text itself takes over at the next compaction or in a new conversation |
| As-owner conversations on Claude (the AI twin's override, `lark_agent` and extension conversations) | The next compaction or a new conversation: they have no snapshot section |
| A public mention's reply | The next mention: the card is in the message |
| A live voice call | The call's next upstream session: a new call, a reconnect or a wake |
| Codex | `developerInstructions` are sent on `thread/start` and `thread/resume`; whether a resumed thread's model reads a changed value is not measured, so owner-facing conversations also rely on the snapshot section |
| Runtimes announcing `supervision_policy` | The next `session.send`, which carries the joined text |
| Extensions and programs reading the HTTP route | Their next resolve |

## Extensions (`style.*`)

| Method | Scope | Params → answer |
| --- | --- | --- |
| `style.resolve` | `style.read` | A place `{surface, audience, channel, setting, signals: {chat, members, owner_days, reach}, conversation, contact, lang}` → `{revision, surface, speaker, audience, setting, level, card, block, assistant_name}` |
| `style.current` | `style.read`, granted by name | `{revision}` (0 or absent: the current one) → the set `{revision, at, cards, bindings}` |
| `style.propose` | `style.write` | `{base, cards, retire, bindings, rollback_to, conversation, reason}` → `{approval_id, status: "pending"}` |
| `style.proposal` | `style.write` | `{approval_id}` → `{approval_id, status, revision, reason}`, `status` one of `pending`, `applied`, `declined`, `expired`, `failed` |

`GET /api/v1/style/resolve` answers the same as `style.resolve` for programs holding a full token (such as the voice
program) or the `style.read` scope; its query parameters are `surface`, `audience`, `channel`, `setting`, `conversation`,
`contact`, `lang`, `chat`, `members`, `owner_days` and `reach`. The hub lists `style_cards` in `hub.capabilities`
when it answers these calls. `style.write` is granted by name only. `style.read` is also covered by the legacy
full-hub grant for `style.resolve`, which reads only the card one place resolves to, less than `assistant.read`, which
that grant has (the built-in voice program reads its card that way); `style.current` reads every card's text and every
binding with the contacts and conversations they name, so it needs `style.read` granted by name
(`server/internal/extmgr/extension_style.go`, `server/internal/extwire/style_scopes.go`,
`server/internal/extension/scopes.go`). The answer's `setting` is the one the place resolved with, given or derived, and
`block` is the card inside the guardrail, ready to put in a prompt verbatim; both are empty when they do not apply. A
refused change carries `tone_conflict`, `tone_invalid`, `tone_too_large` or `tone_busy`. The extension rows and every
error are in `docs/extensions/extensions.md` ("Tone cards").

**The owner's confirmation card.** `style.propose` validates the change (versions, defaults, rollback, conflicts) and
puts a confirmation card on the owner's phone. The apps show the card's summary text (the iPhone app folds it after
eight lines with Show All opening the whole text; the web shows it with the whole text under Details; Android shows it
as it is), so the summary is everything the owner's Allow commits, in the owner's language, with nothing cut or folded
away. Its first line is the server's own outline: the extension and how many cards are added, changed and removed and
how many bindings change, those at places that write as the owner counted apart, so a list row that shows only the
first lines shows what changes, never the proposer's words. Then come the conversation it is about when it names one,
whether it is a rollback, the extension's reason as its own statement ("<extension> says: …"), each card added or
changed with its name, version, every line of its rules, every example with its language and its voice, each card
retired, and every binding added, pointed at another card or removed, one line each. A change whose summary would
pass 30,000 characters in any language is refused with `tone_too_large`. The card's stored input is the set the change
saves and the revision it was planned on, not the base set. It reuses the outward-settings card (reserved prefix
`ix_tone_proposal_`): its decision class is outward when the change reaches a surface that writes as the owner, and the
owner-knows class otherwise. It is never approved by autonomy or by an extension: only the owner's own answer resolves
it. Allow saves the change as the next revision, recorded with the card's id; if another change was saved first, the
card fails and `style.proposal` says why. Whether a proposal was applied is read by that id, never by content, so a
declined proposal never reads as applied because the same change was saved another way. A change saved by its card
whose card was not finished (an Allow at the last moment, a failed write) reads as applied, and the card then finishes
as allowed whatever the next answer is, so it never reads declined while its change is in effect. Deny saves nothing
and holds that extension's next proposal back for an hour (`tone_busy`; kept in memory, so a manager restart forgets
it). An unanswered card expires after 24 hours. One extension has at most 2 proposals waiting at once, and at most 8 tone
proposals wait in all, on their own budget apart from the outward-message settings' cards (`tone_busy`).

**What a persona extension calls.** It reads `style.current` for the base revision and the existing cards. To learn
each register from matching history it resolves the places its history comes from with `style.resolve` and sorts the
owner's lines by the answer's `setting` (`familiar` for the casual card, `large_group` and `public_professional` for the
formal one). Its own `internal_sources` setting is the owner's list of internal sources, which the hub also reads
("Internal sources"), so places it resolves on those sources are internal whether or not it says so. It proposes with
`style.propose` (`default_use` `outward_casual` and `outward_formal` on the first save,
`owner` for the owner-facing card) and follows the answer with `style.proposal`; on `failed` for a stale base it reads
the current set and proposes again.

**What a Lark channel extension calls.** Before it writes as the owner it calls `style.resolve` with
`surface: channel_reply` (or `inbox_draft` for a draft), audience `contact` for a direct chat and `group` otherwise,
`channel: lark`, `conversation: lark:<chat id>`, `contact: lark:<user id>` for a direct chat, and the signals it knows:
the chat type as `chat` (`announcement` for an announcement or broadcast group), the member count, the owner's days
(`owner_days`, distinct days in the last 30) and the reach: `internal` for a chat inside the owner's organisation,
`external` for an external or cross-tenant one (over `GET /api/v1/style/resolve` these are the query parameters `chat`,
`members`, `owner_days` and `reach`; over `style.resolve` the fields of `signals`). It puts `block` into its prompt as it
is, or nothing when the answer has no card. Whatever it leaves out counts as unknown and moves the setting toward the
formal one: without `reach: internal` no chat is `familiar`. It does this
for prompts it renders outside a Persona conversation's system layer (an automatic reply in a guest conversation, a
draft); a conversation it starts as `lark_agent` or `extension` already carries a card in its system layer (with no chat
facts: the `public_professional` one), so its turns should not paste a second block, and it removes any hard-coded
style line (language, length, tone) from those prompts so the card and the owner's language decide.

## The assistant's name

The name the owner gave the assistant (a custom manager name, else the look's name) reaches every prompt that
hard-codes the assistant's own identity as "Persona". The design asks for the assistant's name in every prompt, so this
holds with no tone card stored. The hub puts it in the manager's hello (`assistant_name`, empty while the name is the
default) and tells the manager again after a rename or a look change, so the next message uses it. The self-identity
templates (the assistant's, space, health and guest `CLAUDE.md`, the voice instructions, meeting and read-aloud prompts,
the meeting room and answer prompts, the weekly review narrative and meeting, channel and bot messages) render
`{{or .Assistant "Persona"}}`. References to the product stay: "Persona App", Persona's tools, `<persona-context>` and
other markers clients or code match, and the knowledge base's minutes marker. A resolution's `assistant_name` carries
the same name to extensions, and the guardrail names the assistant by it.

**No cards stored.** With the default name and the default look and no card stored, every prompt and every node
parameter is byte-for-byte what it was before: `TestDefaultIdentityPromptsUnchanged`
(`server/internal/prompts/default_identity_test.go`) renders each prompt above with seeded random inputs in every field
it had before and compares the hashes with ones the same test wrote on the code before tone cards, and
`TestManagerHelloCarriesTheAssistantsName` keeps the default name out of the hello. Two exceptions hold without a card:

- A renamed assistant, or a chosen look, names the assistant by that name in those prompts, as above.
- The owner-style sample sanitizer (`prompts.StyleSampleBody`) also escapes a `<tone-card` tag spelled in the owner's
  sample lines and style profile it wraps, so they can never open or close a card block.

## Limits in v0.1

- A voice call on protocol 1 sends no conversation, so only bindings without a conversation reach it.
- Meetings, guests and the Lark bot's proxy replies (Persona speaking to others for the owner) are not wired: those
  conversations and replies get no card.
- A scheduled task delivered into an existing conversation (the main chat, a direction, a side chat) uses that
  conversation's card; only a task's own conversation resolves the `briefing` surface.
- Tone adapt sees only surface-level bindings: the web sends no conversation with the draft.
- Notification and card text is covered only through the conversation that writes it; text the hub renders itself is
  fixed.
- Inbox items carry no member count, so an Inbox draft in a group is `large_group` at most; outside internal mail and
  the owner's internal sources it is `public_professional` unless a conversation or contact binding, or a channel or
  surface binding with no setting binding above it, says otherwise.
- The AI twin's first message is where its chain runs, so after a compaction only an override (its slot) remains.
- The assistant's name from a look package is cleaned to one line of at most 64 characters with no tags.
- A `lark_agent` or `extension` conversation's first start does not know its extension's channel, so a binding that
  names only that channel applies from its second message (setting bindings, the defaults, apply from the first).
- A public mention's group is `large_group` at most unless its channel sends `chat_members`, and its owner's days are
  known only when the knowledge base keeps the chat under the mention channel's id or its family's (for Lark, a Lark
  connector's chat of the same id or a `larksync` chat the crosswalk pairs with one); otherwise an internal direct chat
  is `large_group` at most. A Lark chat archived only by the open-platform sync (`larksync-oc_…`) with no gateway chat
  paired to it cannot be found from the web client's chat id a `larkx` mention carries.
- Conversations started by `lark_agent` and `extension` origins carry no chat facts: their place is audience `group`
  on the extension's channel with no conversation and no signals, so they resolve `public_professional`, and a
  conversation or contact binding cannot single one out.

## Code

| Part | Where |
| --- | --- |
| Contract | `server/internal/assistantwire/tone_cards.go`, `schema/extension/style.schema.json` |
| Resolver, setting, checks, defaults | `server/internal/assistant/tonecard` (core) and its adapter `server/internal/assistant/tonecard/tonecardadapt`, the only API others call |
| Storage | `server/internal/assistant/tonecardstore` |
| Component (cache, plan, commit, `style.*`, the HTTP route) | `server/internal/assistant/tonecards` |
| Guardrail | `server/internal/prompts/tone_card.go`, `server/internal/prompts/tone/card.md` |
| Conversation slot and snapshot section | `server/internal/assistant/task/supervisionpolicy`, `server/internal/assistant/context.go` |
| Node | `server/internal/node/model_config.go` (`systemLayer`), flag `assistant_style_instructions` in `server/internal/nodeproto/nodeproto.go` |
| Outward drafting | `server/internal/assistant/ownerstyle` |
| Scopes | `server/internal/extwire/style_scopes.go` |
