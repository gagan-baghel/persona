# Secret providers

An extension can supply the values of secret **references** such as `op://vault/item/field`, so a secret Persona needs comes from the user's password manager when it is used instead of being pasted into Settings. The first provider is the 1Password extension in the public extensions repository. Design and decisions: #3962.

This page describes the extension point, the manager's calls to the provider, the record of each use, references in extension and model-provider settings, the phone-approved hand-off of a value to one Agent run, and filling a sign-in form in the browser with values the assistant never sees.

## The contribution

```json
"contributes": {"secret_providers": [{"id": "vault", "name": "1Password", "schemes": ["op"]}]}
```

- `name` (1–80 characters) is what the settings show: **From 1Password: op://…**.
- `schemes`: 1–4 schemes, written without `://`, matching `^[a-z][a-z0-9+.-]{0,15}$`. `http`, `https`, `file`, `data`, `persona`, `about` and `javascript` are refused: addresses and the app's own links are never references.
- A reference names its provider by its scheme alone, so two installed extensions cannot claim one scheme: the second fails its preview and install (`Registry.conflicts`).
- The program must speak the protocol. The manager asks it only while it is enabled, without a problem, and with the contribution switched on (`Registry.SecretProviderFor`).
- The install page says what it agrees to: "Supply secret values: when one of your settings holds an op:// reference, or you approve handing one to an Agent on the phone, Persona asks it for the value. It learns which reference is used and what for, never your other secrets." The claimed schemes are part of the permission digest (empty for every other extension, whose digests do not change), so an upgrade that adds a scheme is agreed to again and lists it under what grew.

## Methods

Namespace `secrets.`, types in `schema/extension/protocol.schema.json`. Only the manager calls them; no other extension, device or token can.

| Method | Parameters → answer | Notes |
| --- | --- | --- |
| `secrets.describe` | `{contribution, reference}` → `{title, detail?, websites?, kind?}` | Words for people (the item and field, its vault), never a value. `websites` (the item's, scheme, host and path only) and `kind` (`concealed`, `otp` or `text`) are what a browser fill checks ("Filling a page in the browser"); a provider without them cannot fill. The manager keeps each on one line, its words joined by single spaces, and cuts a longer one with "…": the title at 200 characters, the detail at 40 (what fits after the item in a card's line on a phone; `secretDetailMost`), whatever the provider sent. Kept by the manager per reference with no end, in memory and sealed in its database (setting `secrets.described`, `[{provider, at, stale?, words_sealed}]`, the reference and its words sealed together and re-sealed by the key rotation; at most 500, the oldest go), so settings pages, cards and a restart of the manager never ask again (a provider such as 1Password's op on a computer would have the user authorize it each time its authorization lapsed). An error is not kept: the next describe asks again. Dropped when the provider is removed, switched off or no longer claims the scheme; an upgrade, a restart or a new configuration keeps them; a secret the provider stores marks them stale (asked again at the next describe, answered from what was kept while it cannot). |
| `secrets.resolve` | `{contribution, reference, purpose, quiet?}` → `{value}` | `quiet` (optional, #17636): the manager still holds an earlier value it uses if this fails, so the provider must not ask the user (no authorization prompt) and answers `not_signed_in` at once when it cannot answer without them. `purpose` is `{kind, id, machine?, session?}`: `extension` (an extension's secret; `id` its id), `launcher` (a launcher's or model provider's key; `id` its name, `machine` where it goes) or `agent_run` (handed to one Agent run after the user approved it; `id` the variable, `machine` and `session` the Agent's) or `fill` (filled into a page after the user approved it; `id` the site's host, `machine` the Mac's). The value is 1 byte to 16 KB. |
| `secrets.used` (event) | `{contribution, reference, purpose, at, approved_by}` | Sent after each successful resolution, so the provider can keep the usage record its own page shows. `approved_by`: `settings` (a reference saved in Settings), `rule` (an Always rule) or the approving device's id. Never a value. |

Errors a provider answers with a code: `not_found`, `not_signed_in`, `rate_limited` (with `data.retry_after` in seconds) and `refused` (its words are shown). Anything else is a failure with its words. An older provider that does not know the method (`unknown_method`, `no_contribution`) is a failure that says so.

## The manager's side

Code: `server/internal/extmgr/secret_providers.go` (`Manager.ResolveSecret`, `Manager.DescribeSecret`, `Manager.SecretProviderOf`), `server/internal/extension/secret_providers.go` (`ReferenceScheme`, `Registry.SecretProviderFor`).

- **Bounds**: 10 seconds per call; at most 60 resolutions per provider a minute, the rest refused as `rate_limited` before they reach it; a value over 16 KB is refused.
- **Errors** are `*SecretError` with a code for callers (`not_reference`, `no_provider`, `provider_off`, `not_found`, `not_signed_in`, `rate_limited`, `refused`, `failed`, `too_long`) and words that read in the asker's language (`hub-extension_secrets.*`). The provider's own words are put on one line and clipped to 200 characters.
- **Never a value** in a log line, an error, an audit detail or an event. The log says which provider resolved for which purpose, never the reference's value or the reference's target words.
- **The record of each use**: every resolution that reaches a provider, done or not, is a `plugin_audit` row on the provider: `secret_resolved` or `secret_resolve_failed`, the actor who approved it (`settings`, `rule` or a device), and the detail `{reference, purpose, code?}`. It reads with `GET /api/v1/extensions/-/audit?plugin=<provider>`. A reference whose scheme no provider claims is not recorded (there is no provider to record it on).

## References in an extension's secrets

Code: `server/internal/extension/secret_refs.go`, `server/internal/extmgr/secret_refs.go`. Feature `extension_secret_references` in hello.

- **Saving**: `PUT /api/v1/extensions/{id}/-/secrets/{name}` with `{"reference": "op://…"}` instead of `{"value": …}` (both at once: 400). Never guessed from a value's prefix: a value that starts with `op://` is a value. Refused (400 `invalid_secret`): text that is not a reference, a scheme no enabled extension supplies, and the extension's own scheme (a provider cannot supply its own secrets).
- **Stored** in the same sealed `plugin_secrets` row a value would be, behind an internal marker no typed value can carry (a NUL), so no table changes and a secret's history stays one row. The audit's `secret_set` says `reference` (the reference only, as always never a value).
- **Approval**: saving it is the owner's standing approval to hand this extension that secret's value whenever it starts, with no card per use. It ends when the reference is deleted or replaced, or the provider is switched off or removed.
- **Resolved** the first time the manager hands the extension its secrets, and **kept** from then on like a launcher key (below, the same setting `secrets.launcher_kept` with `extension` in place of `launcher`): a later start (a restart of the manager or of the extension, an upgrade, a new setting) is handed the kept value and asks the provider nothing, so it never has the user authorize it again. It goes when the extension is removed, when its secret no longer is that reference (dropped at its next start), and as a launcher key's does (the provider removed or switched off, `not_found`, `refused`). Resolved just before `initialize` (or into `PERSONA_EXTENSION_SECRETS` for a program without the protocol), for its programs on computers (the names `node.secrets` sends), and for a settings check, which checks the value the reference stands for. The extension gets the value as if it had been typed in; nothing changes for it. A reference that does not resolve fails the whole hand-over: the program does not start with a secret missing or a reference in its place, and its error says why in the provider's words.
- **Its provider off**: the extension is `needs_setup` ("Secret “Key”: no extension that is on supplies op:// references"). Switching a provider on, off, upgrading or removing it applies again every extension that holds one of its references (not a dependency: the provider can still be switched off without a cascade).
- **Details**: the secret answers `set: true`, no `hint`, and `reference: {provider, provider_name, reference, title}`, where `title` is what `secrets.describe` says the reference names (waited for at most 2 seconds; the reference itself otherwise). The apps show **From 1Password: op://…** with the title under it. A provider's details answer `secret_users: [{kind: "extension", extension, extension_name, secret, secret_title, reference}]`: every installed extension's secret that holds one of its references, so the user sees what each standing approval covers.
- **Entry-list secrets** (#9504): a saved entry's reserved `_id` is the flat secret name in these same routes and sealed rows. Value and reference writes follow the same rules, and provider “used by” rows add a nonempty `entry_title`: the live entry's display title, or its localized numbered fallback when every text field is empty. Web includes that title in both the label and a wrapping hint so large text does not hide which standing approval it is. Opted-in details add `list` and `entry_title` to the secret view. Removing the entry, or changing its configured network target, deletes the value or reference and its standing approval atomically with configuration; an orphaned dynamic row is never resolved or delivered. These secrets stay in their entry editor rather than appearing again as fixed secrets, and cannot be named by `node.secrets`.

## Launcher keys

Code: `server/internal/assistant/models/launcher_secrets.go`, `server/internal/extmgr/secret_kept.go`. Feature `launcher_secret_references` in hello.

- **Saving**: a Persona-managed model provider's key (`api_key_reference`) and a computer's own key for it (`machine_key_references: {"<machine id>": "<reference>" or ""}`) on `POST` / `PUT /api/v1/launchers` ([launchers.md](../integrations/launchers.md) "API"). A key and a reference for the same key at once: 400. Refused (400) like an extension secret's: text that is not a reference, and a scheme no enabled extension supplies; a reference new to that key must also resolve now, so a typo fails the save with the provider's words (one the key already is answers from what is kept, below). A key given later replaces it.
- **Stored** sealed in the same field a key would be (`key_sealed`), behind the same marker, so no setting changes shape. Saving it is the owner's standing approval to use the value for that provider; it ends when the key is replaced or the provider is deleted, or the secret provider extension is switched off or removed.
- **Resolved** in the manager wherever the key goes out, with purpose `{kind: "launcher", id: <provider name>, machine?}`: a computer's `launchers.pull` (for that computer, its own key when it has one) and the manager's own calls (main chat and other API purposes, quota, the connection test). A pull whose key does not resolve is refused with `launcher_key_unresolved` and the provider's words in the user's language, so the start says why. A node from before the catalog (`launchers.managed`) is not sent such a provider: it would be handed the value at every connection, used or not.
- **Kept** once resolved, with no end, per reference, model provider (its launcher name) and computer: in the manager's memory and sealed in its database (setting `secrets.launcher_kept`, `[{launcher, machine?, provider, at, stale?, value_sealed}]`; the reference and the value are sealed together with the manager's `secret.key`, AES-GCM like every sealed key, and the key rotation re-seals it: `db.SealedSettings`). Every later use (a pull, the main chat, the quota, model listing, the connection test, a scope check) is answered from it, so a restart of the manager or a deployment, a secret provider that is locked or not signed in, restarting, offline or rate limited asks nobody and shows no prompt on the desktop. The value is never in a log, an error, an event or an audit row; a use answered from what was kept is not another audit row. Launcher keys and extensions' secrets (above, `extension` in place of `launcher`); an Agent's hand-off resolves after each card and is never kept or written (below).
- **Revoked** (dropped from memory and the database at once) only by what says the value is no longer the owner's to use: the model provider is deleted, or a key of it is changed to another reference, to a plain key or removed (kept per computer: changing only one computer's key drops only that one's); the secret provider extension is removed or switched off, or its manifest no longer claims the reference's scheme; a resolution of the reference answers `not_found` or `refused` (or no enabled extension claims its scheme: `no_provider`). Not by a failure that may pass: `not_signed_in`, `provider_off`, `rate_limited`, a timeout or another `failed` leave it as it is. Not by an edit of anything else of the model provider (its scope and `scope_machines`, model, proxy, display name, the same reference sent back): that save neither drops it nor asks the provider. Not by an upgrade, a rollback, a new configuration or a restart of the secret provider extension that still claims the scheme, nor by a restart of the manager or the computers. When the extension stores a secret (`secrets.store`), its kept values are marked stale: the next use asks it quietly (`quiet: true`: it must not ask the user), takes the new value, and keeps answering with the old one while it cannot be asked.
- **Refresh** after a secret is rotated in the provider: `POST /api/v1/launchers/{name}/refresh-key` (full credentials only) asks the provider again for each of the provider's keys that is a reference (its own first, then each computer's own), whatever is kept. All answered: `{launcher, refreshed: [{machine?}]}`, the new values kept (for every computer's use of each reference) and the computers told to pull again; never a value in the answer. The first that is not answers `code: "launcher_key_unresolved"` with the provider's words, `secret_code` (the provider's code), `machine` (for a computer's own key) and `kept`: `409` with `kept: false` for `not_found` / `refused` (what was kept of the reference is dropped), `503` with `kept: true` for a failure that may pass (what was kept still answers). A provider with no key that is a reference: 400; no such provider: 404. Saving a new reference is the other way to replace a value: it is checked against the provider then.
- **Details**: a provider's view answers `key_reference` and `machine_key_references: {"<machine id>": …}` (`{provider, provider_name, reference, title}`, as for an extension secret) and never the key; `has_key` and `key_machines` stay as they were. A provider extension's `secret_users` lists them as `{kind: "launcher", launcher, launcher_name, machine?, reference}` next to the extensions' secrets (`kind: "extension"`).

- **Channels**: a managed channel's key (`PUT /api/v1/execution/channels/{name}`) takes a reference only in `api_key_reference`, read once while the owner saves (`ChannelSecret`, purpose `{kind: "launcher", id: <channel name>}`, nothing kept in `secrets.launcher_kept`); the channel keeps the value sealed and the computers' pulls, and the manager's own calls, never ask the provider; `POST /api/v1/execution/channels/{name}/rotate-key` is the only later read. A reference in `api_key` is refused ([execution-spec.md](../assistant/execution-spec.md) "Channel credentials").

## The hand-off to one Agent run

Values handed to one Agent start after the user approves a card (#3962): the assistant's `agent_start` takes `secret_env`, each
environment variable with the reference its value comes from (`{"GITHUB_TOKEN": "op://vault/item/field"}`, 1 to 8), never a value
(`server/internal/assistant/secret_handoff.go`).

- **Checked before the card**: the names (as below) and references; the hub's hello must say `secret_handoff_gate` ("Who may
  approve a hand-off"); the computer must be one this manager connects, whose node announced `secret_env`; the launcher must be
  Claude Code's: a Claude-type provider Persona manages, plain `claude`, or a Claude launcher the computer lists as a wrapper
  script on its PATH or a function or alias of its login shell (owner decision 2026-12-02, #20563: any launcher script, and
  shell functions and aliases), the last three only on a node that announced `secret_env_launchers_v1`; never another agent's
  launcher or a runtime's (`handoffLauncher`); each reference's provider must be installed and on. Any of these failing is
  the tool's error: no card is shown and nothing starts.
- **The card**: under the reserved tool name `secret_handoff`, after the start's computer and launcher are settled (a launcher's
  health detour included). It names each item as its provider describes it (`secrets.describe`; a provider that names nothing
  is shown by its name alone, never the reference), the variable, the Agent (the tab's name), the computer, the directory and
  the start of the prompt, and what starts (`launcher` and `launcher_kind`: `provider`, `claude`, `script` with the script's
  path from `~`, `function` or `alias` with its name, or `shell` from a node that did not say which); for a script, a
  function or an alias its summary ends with a sentence saying so ("It starts the shell function ca."), which every app
  shows. That is information, not a restriction. It says to approve on iPhone or the web and offers **Always for this
  launcher on this computer**.
  It waits 10 minutes. Only an explicit allow approves: a no with anything beside it (`{"allow":false,"always":true}`) is a no
  and keeps no rule.
- **After the approval**: the manager resolves each value from the provider the card named (another that claims the scheme now
  fails with `provider_changed`; purpose `{kind: "agent_run", id: <launcher>, machine}`, approved by `device:<id>` or `rule`,
  recorded on the provider as every resolution is) and checks them (16 bytes to 16 KiB of text, below) before the start's
  to-do is made, so one that fails stops the start with nothing left behind (#30248). It stages them (below) right before
  the start (after a new worktree is made), and the start carries the ticket alone. A start the computer refuses for
  ultracode is sent again without it on the same ticket, and only a ticket the refused start used up is staged again. The
  answer lists each variable as `granted`, `declined`, `expired`, `failed` (with its code, such as `not_signed_in` or
  `too_short`, and the cause in words: a value under 16 bytes belongs in the prompt, or a browser fill, not `secret_env`)
  or `not_handed` (fine, but another failed, so nothing was handed over).
  Values are never in the answer, the card, the model's context, a log or an error. The manager zeroes the byte copies it
  holds once the start is sent (at once after staging when no ultracode retry can need them); as on the node, other copies
  (the provider's answer as a string, encoder buffers) may stay in its memory until reused.

- **Staged on the computer, sealed on the way**: after the approval the manager that connects the computer resolves the
  references (purpose `agent_run`), asks the node for a one-time key (`secret.stage {check}`), seals the values to it (HPKE)
  and stages them (`secret.stage {key_id, sealed}`), over its own connection to the node. The hub relays that connection for a
  Persona Link or a mesh computer and sees only the key, the sealed bytes and the ticket: this keeps the values from a relay
  that reads what passes, not from one that changes it (the key is not signed; such a hub could already type into the
  computer's terminals). Only that manager may stage or start
  with a ticket: the hub's and other managers' calls of either are refused (`handoff_refused`). A computer this manager does
  not connect, or a node without `secret_env`, is refused before the card. Only a resident node (Persona Link, `personad node
  --attach`) announces `secret_env`: one that serves a single connection (`--stdio`) would forget what it hides when that
  connection ends while its Agents still run. The refusal says which case applies and what fixes it (`secretNodeMissing`):
  the computer is offline; the hub's connection has not reached its resident node yet (the node announced
  `resident_pending_v1`: nothing to install, the connection moves to it by itself once it runs, on a Mac after the desktop
  sign-in, #24268); it has no resident node (install Persona Link there, or on a Mac the hub reaches over ssh run
  `scripts/deploy/node-launchd.sh install`, then reconnect it); or its resident node is older (update it). Browser and app
  fills answer the same way, and `machines_list` gives each computer `secret_fill`: `true`, or `false` with that reason.
- **A one-time ticket**: the node keeps the values in memory for at most 2 minutes under a random ticket; the start carries
  only the ticket (`session.start`'s `secret_ticket`, [protocol.md](../protocol/protocol.md) "hub ↔ node"). The first start
  that names it takes it (another is refused with `secret_env_gone`), only that start's fetch gets the values, and the first
  fetch uses it up; a start that fails drops it.
- **Into the process, not the pane**: the node starts Claude Code through `personad launch --ticket <ticket> <provider> …`
  (`-- claude …` for plain claude, `-- <script path> …` for a launcher script, `--shell -- <name> …` for a function or alias
  of the login shell), which fetches the values from node.sock with the machine's launch key and the ticket, checks their
  names again, then execs claude, the script, or for a function or alias the login shell the launchers are listed from
  (`zsh -lic` / `bash -ic`, as `launchers.list` reads them) running `<name> "$@"`, with them in its environment
  (`secretLaunchArgv`). They are never typed into a terminal, put on a command line or written to disk by Persona; the
  start's command holds only the ticket, which is useless without the launch key and once used. A value never replaces the
  provider's own settings (the start fails instead). An engine's resume after a restart starts without them (its resume
  command has no ticket). Only a new Claude Code start in a terminal takes one: Codex, other agents, a runtime, a launcher
  the computer does not list and a resume are refused (`secret_env_agent`). For plain `claude` the wrapper runs the
  `claude` on the PATH, not a shell alias or function of that name. Every program the Agent starts inherits its
  environment, its MCP servers and hooks included.
- **What a launcher of the user's own can see** (accepted with the owner decision above): a wrapper script is the user's own
  code and gets every value in its environment: it can log one, pass it on or run something other than claude. For a
  function or alias, the login shell's startup files and everything they load (plugins, prompt themes, hooks such as
  direnv or precmd/preexec) run with the values in their environment and can read them, and shell tracing (`set -x`) would
  print them. A script or startup file someone else can write is as trusted as the `claude` binary on the PATH already is.
- **Names and values**: 1 to 8 variables, environment variable names that are not the computer's, Persona's or the Agent's own
  and that do not change how programs load, run or connect (`PATH`, `HOME`, `LD_*`, `DYLD_*`, `PERSONA_*`, `ANTHROPIC_*`,
  `CLAUDE_*`, `GIT_*`, `XDG_*`, proxies, CA bundles, `EDITOR` and the like); values of 16 bytes to 16 KiB, so they can be told
  apart from ordinary text where they are hidden. Not on Windows yet. A shorter value (an account name, a short PIN) is
  refused with `too_short` once it is fetched, after the approval, and nothing starts: `secret_env` is only for secrets, so
  a value that is not secret, such as the account name, goes in the prompt (#30248).
- **Hidden in what the computer sends**: from staging on, the node process (every connection it makes to its manager, so a
  reconnect keeps them) replaces each value with `***` in what it sends: inside every JSON string value (transcript items,
  live text, screens, text files read from the computer, cards and their tool input, and the Agent's own requests to Persona,
  so a value passed to a Persona tool arrives as `***`), and in terminal output (decoded, hidden, encoded again): the full
  herdr view's raw output, a value of several lines with either line ending included, and terminal frames, which redraw the
  screen, where the value sits on one row. A value's own base64 standing alone (`base64` of the
  value in the output) becomes base64 of the same length. It keeps the 64 values most recently handed over. This is best
  effort, and does not catch: a value split across two pieces of live text or terminal output, or wrapped across a screen's
  rows; a value inside a larger base64 payload (binary file chunks, forwarded ports, the clipboard), where its base64 lines up
  only sometimes; a value of several lines in a redrawn terminal frame; other encodings (a JSON number, `\/` or `\u00e9`
  escapes in JSON passed through from another encoder, URL encoding); object keys, which are never changed; and
  anything after a node restart. An Agent that prints a value still writes it into its own transcript file on that computer
  (as the node's queue of events kept while its manager is away does, before they are sent). Go cannot reliably wipe memory:
  the node zeroes the copies it holds when they are no longer needed, but other copies may stay in its memory until it is
  reused.
- **Into a browser page from the Agent**: the values reach the Agent's own process tree only. `ego-browser nodejs` runs its
  script in a Node.js runtime that ego lite manages, not as a child of the caller, so `process.env` there does not have
  them, in normal mode or with `--session` (#30256). To sign in to a site, prefer the assistant's own `browser_run` with
  `page.fill(target, {secret})` ("Filling a page in the browser" below): the value never enters a script. When an Agent
  must type it itself, it hands the value over on the script's stdin, never on a command line (visible in `ps`) or in a
  file left behind, and the script never prints it:

  ```sh
  { node -e 'process.stdout.write("const PW = " + JSON.stringify(process.env.SITE_PASSWORD) + ";\n")'; cat fill.js; } \
    | ego-browser nodejs
  ```

  `fill.js` uses `PW` (for example `await page.keyboard.type(PW)`). The node hides the value in what it sends, but not in
  ego's own records or the Agent's transcript file, so a script that logs it leaks it.

## Filling a page in the browser

The assistant signs in to a site in the browser on a user's Mac (`browser_run`, ego lite) with values from the provider, and
never holds them (#20352). Code: `server/internal/extmgr/browser_secrets.go` (the manager),
`server/internal/assistant/secretfill/secret_fill.go` (the card), `server/internal/modules/computer-use/nodebrowser/browser_fill.go` (the node).

```js
await page.fill("@12", {secret: "op://Personal/Example Login/username"});
await page.fill("@13", {secret: "op://Personal/Example Login/password"});
await page.click("@14");
await page.waitForSelector("input[autocomplete=one-time-code]");
await page.fill("input[autocomplete=one-time-code]", {secret: "op://Personal/Example Login/one-time password", otp: true});
await page.click("text=Verify");
```

- **References** are the script's string literals (no escapes, no `${}`) of a scheme an enabled provider claims, at most 8
  a call; one built at run time is refused when the script fills it. `otp: true` fills the current one-time code, computed
  on the node when the fill happens (RFC 6238, from the field's `otpauth://totp/` URI or base32 secret; SHA-1, SHA-256 or
  SHA-512, 6 to 8 digits); a value that already is a code (`?attribute=otp`) is filled as it is. A field the provider
  calls `otp` is never filled raw.
- **Checked before the card**, each failing the tool with nothing read: the hub's `secret_handoff_gate`; the Mac is one this
  manager connects and its node announces `browser_secret_fill_v1` (a resident node); each provider describes its item anew
  (never from the kept words) with its `websites` and the field's `kind`; the page `p1` shows when the call starts (a
  `browser.call` probe) is https and on every item's websites: the website's host or a subdomain of it, "www." left off
  the website, the same port when the website names one, never under a website that is a public suffix (`com`,
  `co.uk`) or below an IP address (`extension.FillSiteMatches`). An item with no websites is refused with words saying to add the
  site in the provider. So the sign-in page is opened in an earlier call.
- **The card** is the hand-off card (`secret_handoff`, approved only on iPhone or the web, "Who may approve a hand-off"):
  `variables` are the fields (`name` the field, `title` the item as the provider describes it), `agent` the browser,
  `machine_name` the Mac, `cwd` the site and `prompt` the script's first line with references taken out. Its summary is
  "The browser on <Mac> fills N secrets into <site>". **Always** keeps one rule per item (`scheme://vault/item`), site and
  computer (`kind: "fill"` in the hand-off rules, `Launcher` the site); as for Agents it spares the card only in a turn the
  user sent themselves, and an Agent's hand-off is never spared by it. A card approved spares ego's own **Confirm on phone**
  card; one a rule spared does not.
- **Delivered**: each value resolved (purpose `fill`, recorded on its provider), sealed to a one-time key of the Mac's node
  and staged there (`secret.stage` with `fill`, its own HPKE info), over this manager's own connection; the call carries
  only the ticket and the references with their kinds (`browser.call`'s `secrets`). Fill tickets and Agent tickets never
  stand in for each other.
- **Outside the script's process**: ego runs the script in Node.js, which can run anything on the Mac, so the value never
  goes into that process. `page.fill(target, {secret})` focuses the target, marks it and asks the node over a socket of
  the call's own; the node fills it from an ego process of its own: the field's document (a frame of the same origin
  included; one of another origin only as the next point says) and the top document must both be the approved origin exactly, and the field an
  `<input>` whose type fits the kind (`concealed` a password field only; a code text, tel, number or password; `text`
  text, email or tel). Refusals name what was wrong, never a value.
- **Inside a frame of another origin** (#30246: a sign-in form a company serves from another of its hosts): filled only
  when the frame's own origin is on the websites of every item of the call, matched as the page is
  (`extension.FillSiteMatches`, the public-suffix rule included; never "the same registrable domain"), and the manager
  sent those websites (`browser.call`'s `frame_websites`; an older manager or node refuses such a field as before). The
  script's process only marks the frame's element. The node, from ego processes of its own
  (`server/internal/modules/computer-use/nodebrowser/browser_fill_frame.go`), names the frame and reads its document's `location.origin` in an
  isolated world of the browser's debugging protocol (never the frame's `src`), checks it, then in one step checks it
  again and sets the value of the field focused in the frame from that isolated world (input and change events, as a
  password manager's extension does; never typed, so a frame that takes the focus meanwhile gets nothing). A frame of
  another site runs in a renderer of its own that the page's session does not reach and is refused, as is a frame with
  an opaque origin (`about:blank`, `srcdoc`, `data:`). ego forgets a page's snapshot refs on every debugging-protocol
  call, so after a fill inside a frame a script takes a new snapshot or uses CSS targets.
- **Restricted while it runs**: the script's `page`, `task` and `taskSpace` keep navigation, waits, clicks, plain typing,
  selects and snapshots; `evaluate`, `waitForFunction`, `cdp`, `fetch`, `events`, `screenshot`, drag and drop, file
  choosers, clipboard paste and key chords with a modifier are refused (`browser_secret_mode`), on every page the task gives.
- **Emptied at the end**: when the script ends (or fails, or times out) an ego process of the node's empties every field a
  secret went into, in every page of the task space and their same-origin frames (after a fill inside a frame of another
  origin, also every frame the page's session reaches, through isolated worlds), then takes the screenshot the call
  returns. Fill and submit in one call. A clearing that does not finish is done again before the conversation's next call,
  which runs restricted until it does.
- **Hidden in what comes back**: the result, the console output, the page's address and title and any snapshot have the
  values (and the codes computed) replaced with `***`, also as base64 and URL-encoded, for that call and the
  conversation's browser results for 30 minutes after. They are never in a log, a tool's answer, an audit detail (which
  holds the reference) or the card. The node zeroes the copies it holds once the call ends; Go may keep others in memory.

**What it does not stop.** A script that sets out to read a value back can: it can `import("node:child_process")` and
start its own ego process with the page at hand, read the field, the page's copies of it (hidden fields, the site's own
state, a heap snapshot) or what the site reflects, and send it anywhere; transforms other than base64 and URL encoding
(reversed, split, character codes) pass the scrubbing, and a screenshot shows text a site echoes elsewhere. The
restrictions shut the direct and accidental paths, not a sandbox. A site that matches the item's websites and is itself
compromised gets the value, as with any password manager, and so does a frame on them: the card names the page's site,
not the frame's origin, which is known only once the script runs. A one-time code goes stale on a slow page or a clock a
whole period off (retry). Codes split over one box per digit are not filled. A sign-in form in a frame of another site
(a renderer of its own) is still refused, even when that site is on the item's websites.

## Filling an app

`computer_run` fills a sign-in form in an app on a user's Mac (Cua Driver's `run_steps`) the same way, and the assistant
never holds the values either (#20352). Code: `server/internal/extmgr/computer_secrets.go` (the manager),
`server/internal/assistant/secretfill/secret_fill.go` (the card), `server/internal/modules/computer-use/nodecua/computer_fill.go` (the node).

```json
{"machine": "studio", "app": "Example Sign In", "steps": [
  {"type_text": {"role": "textfield", "name": "Username", "secret": "op://Personal/Example Login/username"}},
  {"set_value": {"role": "textfield", "name": "Password", "secret": "op://Personal/Example Login/password"}},
  {"type_text": {"role": "textfield", "name": "Code", "secret": "op://Personal/Example Login/one-time password", "otp": true}},
  {"click": {"role": "button", "name": "Sign In"}}]}
```

- **References** are the `secret` of `type_text` and `set_value` steps, at most 8 a call, with `otp` as in the browser. A
  script cannot take them (refused when it holds one as a string literal).
- **Checked before the card**, each failing the tool with nothing read: the call gives steps and `app` (not `pid` or
  `window_id`), on a Mac that runs Cua Driver (not LCU); the app is one Cua Driver lists (its bundle id is what the card
  and the rules name), not a browser (a page is filled with `browser_run`, which checks the page's site) and not a
  terminal, a password manager or System Settings (the apps always asked about, `askedEveryTime`); the gate and the node
  as for the browser, the node announcing `computer_secret_fill_v1`; each provider describes its item anew. An app has no
  website to match: the card names the app and the user decides.
- **The card** is the hand-off card with `app` and `app_id` (its name and bundle id; `agent` is the app's name for apps
  from before): "<Mac> fills N secrets into the app <name>". **Always** keeps one rule per item, app (`app://<bundle id>`)
  and computer, under the same conditions as a site's. An approved card stands for the app approval the call would
  otherwise ask.
- **Delivered** as a browser fill's (`secret.stage` with `fill`, purpose `fill` with the id `app://<bundle id>`), right
  after the Mac is looked at again (an app that must never be operated in front) and the conversation's Cua Driver session
  is read once, so a session that lapsed while the card waited starts again before the one-use ticket goes out. The call
  carries the ticket, the app and the references with their kinds (`computer.call`'s `secrets`).
- **On the node** the steps are held to the approved app before any value is touched: the batch's `app` is its bundle
  id; no step, check or the batch names another app, window, process, element token or a point on the screen (a later
  step inherits an earlier step's window); steps are clicks, `type_text`, `set_value` and `press_key` without modifiers
  (no hotkeys, drags or pointer moves); `wait_for` and `expect` never check `value` or `value_contains`. Steps that fill
  name a text field's role (`textfield`). Each value goes into its step only in the input Cua Driver reads on stdin, never
  an argument or a log.
- **A password only into a password field**: Cua Driver's role filter does not tell a password field from another text
  field (it matches `AXSecureTextField` to any `AXTextField`), so the node proves the field first. The steps before a
  password run, then a probe character is typed into the password step's target and the window read back: a field that
  shows it, or does not say it holds secure text (`value_description`), has the probe deleted and the call stops, the
  password never sent. Otherwise the probe is deleted, the password goes into that very element (its token from the
  read, not looked up again) and the field is read once more; a field that shows the password is emptied and the call
  stops. Nothing after a stop runs, so a sign-in is not submitted. A code or other text goes into a text field as it is.
- **Hidden in what comes back**: the result, Cua Driver's errors and the conversation's computer results for 30 minutes
  after have the values (and the codes) replaced with `***`, in JSON's escaped form too.

**What it does not stop.** Cua Driver acts through macOS accessibility, so the app and anything else that reads the
accessibility tree can read a text field (a user name); a password field does not show its value. The probe character
shows for a moment in a field that turns out not to be a password field before it is deleted. A password field that does
not tell accessibility it holds secure text (custom-drawn, some web views) is refused, never filled. A screenshot shows a
text field as it is. An app that is not what its name and bundle id say gets the value: the user approves the app on the
card. Cua Driver's own records of a call (its history and recordings, when turned on) may keep the text it typed.

## Always rules

**Always for this launcher on this computer** on a hand-off card keeps one rule per variable: reference × launcher × computer, for
the provider the card named (`server/internal/extmgr/secret_handoff_rules.go`, the manager's setting `secret_handoff_rules`, at
most 200). A browser fill's rules sit in the same list, one per item, site and computer ("Filling a page in the browser"). A rule holds only while that provider's install lasts: its uninstall removes its rules, one older than its install
covers nothing, and a provider whose id changes takes them along. A provider's details answer
`handoff_rules: [{id, reference, launcher, machine, by, at, kind?}]` (`kind: "fill"` for a browser fill's), newest first, for a read-only provider too;
`DELETE /api/v1/extensions/{id}/-/handoff-rules/{rule}` (full credentials only) removes one (404 for none).

A rule spares the card only when the user asked for the start themselves (the decision on #3962; `handoffUserTurn`): the
conversation calling `agent_start` is one the user opened (its origin, noted when it was started, is `user`, and no extension's
token opened it), and every message of the turn is one a person's own app sent, as the hub vouched. The hub decides that
with one test, a full credential with a device (`personSent` in `server/internal/hub/secret_handoff.go`; never the hub's own
token, an extension's, a computer link's or the watch's), for two requests: a message for an assistant chat
(`assistant.send_params` marked `human`) and a new conversation's start with its first message (`POST
/api/v1/assistant/conversations`, the relayed request's own `human` field, never a header). The manager keeps those messages'
`client_msg_id`s, with the start of their words, for a day, in memory. A start's first message gets no id of the manager's own
(#5200): the node would tag its line with it, and the iPhone app, which matches its pending bubble by the id a line carries,
showed it twice. So that first turn gets the card, until it is tied without an id the apps can see; the `start:` prefix stays
reserved (the hub refuses it on any app's send). A message that carries a context block an app put
in it is not the user's own words, whoever sent it (`fillWorkspaces`): a mail or Lark message handed on from the Inbox to a new or
an existing chat, a page's selection used as context or for an AI edit, another conversation's message, a document, a to-do's
decisions. Only a workspace mention the manager resolves is theirs: at the start of the message, every `kind` it names is
`workspace` and its computer and folder are known, so the manager writes the block anew and the app's words in it never reach
the model. What Siri, Shortcuts
or another App Intent ("Ask Persona", which runs on a locked phone too), the iPhone's or Android's share sheet or a card's button (the Today
card's Prep, with a calendar event's title in it) sends is marked `via` and never counts either; a notification's reply, which
needs the phone unlocked, does. A line counts only when it holds those words (the node ties an id to a line by its first words), and the
transcript's window must open with the turn's prompt. An id counts once: for the first line it is read on, never for another
line that carries it; a send the hub did not vouch for that carries it, or a second vouched send of it with other words, voids
it. A `client_msg_id` alone proves nothing (channels, the inbox, extensions and Persona's own sends carry one too, and the hub
never types an id it has delivered once). Conversations an inbox item, a channel (Feishu and others, `/new` included), a
scheduled task, another conversation or an extension opened, and turns another author's message started, always get the
card; so does whatever cannot be told (an origin the backfill guessed or none, a transcript that cannot be read or that the
node cut, a message the hub did not vouch for, an older hub or node, a manager restarted since, and a start's first line after
the node restarted, since the hub keeps the ties of sends only). A main chat an agent runtime hosts (its node gives each
message an id of its own) and voice turns (the voice extension's token) always get it too. A start a rule spared the card is
recorded with `approved_by: "rule"`.

"A person's own app" means any full credential with a device: the iPhone, web and other apps, and also a full token the user
made for a script or an integration, and a Shortcuts automation that runs Ask Persona with text from elsewhere; whoever holds
the hub's own token (the hub machine's `hub.json`) can make one. Words someone else wrote that ride in the turn's messages never
count: a context block an app put in a message (above), and what the old main conversation left before the first message of a
new main one (it may hold a mail handed on there), whether that message started the conversation or was the first sent to one
started empty; such a turn gets the card. What the rule still trusts is what is not in a message: the tools' results (a mail or
a page the model read at the user's request), the live snapshot the node adds to every message, and earlier turns can still
steer what the Agent is told. A main chat an inbox item started (when there was none) is the user's own: its first turn,
the inbox's message, gets the card, the user's later turns do not.

## Who may approve a hand-off

The hand-off card is a permission card with the reserved tool name `secret_handoff` (`proto.SecretHandoffTool`): only the
manager's own Agent start makes one, and a card from a node, a runtime, a Codex list or an extension that names it is refused,
as the password card's `secret_run` is. Its `tool_input` lists the variables it hands over, each with its `provider` and the
item's `title` as the provider describes it (`secrets.describe`), never a reference or a value: the card goes to every client
and to extensions that read cards, and the manager keeps the references. The hub (`server/internal/hub/secret_handoff.go`)
holds every answer to it before it reaches the manager:

- **Approved on the card only**: an approval goes through only from a full-access device, by a request that itself declares
  the feature `secret_handoff` in its `X-Persona-Features` header ([protocol.md](../protocol/protocol.md) "Secret hand-off
  cards"). A client sends it on the card's own approve request only: never in a header every request carries, nor from a
  notification, a widget, the Live Activity, the watch or Siri. A connection's `client_hello` does not count, since every
  request of that app, a lock-screen button's included, would match it. Any other approval gets 403
  `secret_handoff_elsewhere` ("Approve on iPhone or the web"), and the card stays pending: an answer-only device (the watch),
  an extension's token whatever its scopes, the hub's own token, and a request without the feature (Android, the Mac and
  visionOS apps, an older app). A plain no (deny with or without a message, dismiss, cancel, and nothing else set) goes
  through from any of them. The feature is the client's word: it keeps a client that does not show the card from approving
  one blindly, and is no boundary between the owner's own full credentials, any of which may do what the owner may.
- **Refusals are recorded** on every provider the card names (at most 8) that is installed, in that provider's audit log:
  `secret_handoff_approve_refused`, actor `device:<id>`, `extension:<id>` or `hub token`, detail `{interaction_id, machine_id,
  session_id, role, reason, device_name?}` (reason `answer_only`, `extension`, `hub_token`, `role` or `client`). Once per card,
  credential and reason in 10 minutes, so retries fill no log. Never a variable, an item, a reference or a value.
- **The manager is told who approved, by the hub only**: on an answer to a hand-off card from a device that may approve it,
  and on one to a card the hub does not hold (after a restart, before the manager reported its cards again), the relayed
  request carries `handoff_approver {device_id, device_name}` in its own field, not a header, so no client can set it. The
  manager takes an approval only with it, where every answer ends up (`resolveAnswer`): its resolve route answers anything else
  403 `secret_handoff_elsewhere`, a channel's or the assistant's answer can only say no, and an answer that reaches the card
  any other way is not taken as an approval. The hub's hello says `secret_handoff_gate`: with an older hub, which neither
  checks nor says it, the manager shows no hand-off card at all.
- **No quick approval**: a hand-off card's push and WebSocket notification have the button-less category
  `INTERACTION_INPUT` (a tap opens the card), its Live Activity row has no Allow / Deny, and a notification's choice
  (`…/choose`) never answers one.

## In the apps

- **Web** (`web/src/views/chat/Interactions.tsx` `SecretHandoffCard`, `web/src/views/settings/integrations/ExtensionConfiguration.tsx`): the hand-off card
  names each variable with its provider and item, the Agent and its computer, the directory and the start of the prompt, with
  Deny, Always allow (when the card offers it, with what it covers) and Allow; only its own buttons approve it, their request
  carrying `X-Persona-Features: secret_handoff`, while Overview's rows and the browser's notifications open the chat
  (`needsFieldValues`). An extension's secret offers **Use a reference** where the hub has `extension_secret_references`; a
  secret that holds one says **From <provider>** with the item under its title. A provider's page lists **Used by** (the
  settings that hold its references) and **Always for Agents** (its rules, each removed after a confirm).
- **iPhone** (`apple/Persona/Views/Interactions/SecretHandoffForm.swift`, `apple/Persona/Views/Settings/ExtensionsViews.swift`):
  the same card, extension secrets and provider page, an Always rule removed after a confirm.
- **Model provider keys**, in every app (`web/src/views/settings/ProviderFields.tsx` `KeyField`,
  `apple/Persona/Views/Settings/ProviderKeyField.swift`, Android `feature/settings/ProviderKeyField.kt`): where the hub has
  `launcher_secret_references`, a provider's key, a preset's key and each computer's own key offer **Use a reference**; a
  stored reference opens with it on and says **From <provider>** with its item, as the provider's page does. A reference
  is never sent to the connection test or the model list, which would hand its value to the address in the request: while
  one is typed, both wait for the save (a stored one is probed by the provider's name, as a stored key is), and a preset's
  key given as a reference skips its key test and is checked when it is saved.
- **Android** (`feature/chat/SecretHandoffSummary.kt`, `feature/settings/ExtensionsScreen.kt`): the same full hand-off card
  in a conversation and the Agents request sheet, with no approval action on its notification or ongoing status. Any
  unreadable variable invalidates the whole approval instead of being hidden while the remaining variables stay
  approvable. The two settings gates also require an enabled, compatible extension whose `secret_providers`
  contribution is enabled, checked for the assistant whose page is open; a stopped provider still counts, while
  unreadable provider metadata fails closed. A saved reference stays readable when that gate later closes. Editors are
  locked during the fresh save-time capability check so a newer draft cannot be mistaken for the request that was sent. Provider details list **Used by** and **Always for Agents**, with rule removal behind a confirmation.
  `ShareQueue` marks new and existing-chat sends `via: "share"`, and the Today-card message uses `via: "card"`; both the
  first conversation creation and its session-message POST carry the mark through the durable outbox and retries. Ordinary
  typed messages and notification replies carry none. Android currently has no direct voice-assistant, App Action or
  shortcut caller that submits text without opening the composer; such a caller must use `via: "intent"`, while merely
  opening the composer leaves the eventual typed message unmarked.


## Phone-approved storage

`personad tool secret_store --from-file <private-manifest.json>` creates an item or updates fields through the configured
resident 1Password node. The manifest and each field file must be private regular files (0600, no symlinks). A manifest
can instead be supplied on stdin with `--from-file -`, or as a JSON argument containing **paths only**. Values are UTF-8
text, 1–16384 bytes per field, up to 16 fields. The caller deletes all source files after the command returns; Persona
never deletes a user's files automatically.

```json
{"operation":"create","vault":"Dev","title":"New credential","category":"API_CREDENTIAL",
 "fields":[{"name":"credential","type":"CONCEALED","file":"/private/path/credential"}]}
```

For an update, use `operation: "edit"`, the vault and item IDs, and the fields; omit category and title. Field types are
`STRING`, `CONCEALED` (default in the file manifest) or `OTP` (one-time password: accepts a raw base32 secret, wrapped
into an `otpauth://totp/...` URI, or an `otpauth://` URI, and stores it as a native 1Password one-time password field).
On `edit`, a field may also set `"delete": true` (without `type` or `file`) to remove an existing field, or omit `file`
with an explicit `type` (such as `"OTP"`) to convert an existing field's type in place inside the resident node without
exporting its value. Creation categories are `LOGIN`, `PASSWORD`, `SECURE_NOTE`, `API_CREDENTIAL`, `SERVER` and
`DATABASE`. On `LOGIN` items, `username` and `password` write to 1Password's built-in `USERNAME`/`PASSWORD` fields
instead of creating duplicate custom fields. Sectioned/ambiguous fields and items with passkeys or attachments are
refused; passkey-free `LOGIN` items may be edited. No automatic retry follows an uncertain write result: inspect
metadata before asking for a new approval.

The manager-only `secrets.store` protocol has three phases (types `SecretStore*` in the protocol schema):

1. `describe`: canonical vault/item IDs and public labels, no values; edits require a stable item ID.
2. A manager `secret_handoff` card with `store_operation` names create/edit, vault, item, every field, Agent and source
   machine. It uses the existing explicit phone/web approval gate, without Always rules. No value or source path is in it.
3. `prepare`: after the approving device is vouched for, the resident provider node generates a one-use P-256 key,
   bound to the exact target, fields and source machine/session, valid for at most two minutes. The manager also
   bounds that exact approval to two minutes. Expired records are rejected immediately and removed on subsequent
   preparation/commit attempts; memory cleanup is lazy. Neither survives restart; both pending maps are bounded.
4. The CLI reads field files **after approval**, seals a JSON array of `{name,value}` (value is base64 bytes) with HPKE
   DHKEM(P-256, HKDF-SHA256), HKDF-SHA256, AES-256-GCM and info `persona secret store v1\0<key_id>`, then sends `commit`.
   Only the resident node has the private key. Hub, manager and hub extension carry ciphertext only.
5. Commit consumes both records, checks actor/target/field equality, decrypts in the resident node, and writes a JSON
   template to `op item create`/`op item edit` on stdin. No value enters argv or a Persona-created disk file. Existing
   item JSON stays inside that node. Answers contain only `{references:{field:"op://vault-id/item-id/field-id"}}` (plus
   `deleted:[...]` when an edit removes fields).

Source calls require a process identity the resident node can verify (currently macOS/Linux); otherwise they fail
closed. An attempted commit invalidates the provider's cached launcher values, including references spelled by names,
so a changed credential is asked for again (quietly) at its next use.

Raw provider/op error text is withheld on the write path; only safe structured error codes (`authorization_required`,
`locked`, `not_signed_in`, `op_missing`, `offline`, `not_found`, `rate_limited`, `refused`) are mapped to fixed
actionable messages. Both `describe` and `commit` verify desktop authorization first via non-prompting `op whoami`
inside the resident node so a locked 1Password app or lapsed authorization fails fast without opening an unattended
desktop approval prompt or waiting out a timeout. A cold or lapsed process lease is distinct from a concrete lock: it
answers top-level `authorization_required` with `data {state, reason, legacy_code: "locked", action: "op.authorize"}`.
The Hub preserves those fields, keeps the previous `locked` / `not_signed_in` / `op_missing` handling unchanged, and
tells the owner to open **Settings › Extensions › 1Password › Connection › Check again**, approve there, and retry; it
never says the store check already opened a desktop prompt. Audit rows (`secret_stored`, `secret_store_failed`) contain
only target metadata, requesting machine/session and approving device, never ciphertext, plaintext, paths or templates.
Owned byte buffers are cleared when possible; Go and JSON encoders can retain other memory copies until GC.

Desktop authorization remains subject to 1Password's policy: **10 minutes idle, a hard 12-hour limit, and revocation
when the App locks** (the App also locks itself after its own idle time). That is why a value, a reference's words and
an extension's secret are kept sealed by the manager once given (above): an everyday use never runs op, so the user
authorizes it only for something new (a first reference, a rotated secret, a refresh). The resident node refreshes an active foreground-authorized session with `op whoami` after five
minutes without use, discards its output, stops after a failed refresh, and stops before its locally observed 12-hour
window. A lock or a session authorized earlier than the node observed can still require authorization. Keepalive never
changes lock settings or approves a prompt. See [1Password's authorization model](https://developer.1password.com/docs/cli/app-integration-security/).

With `onepassword` 0.4.11 or later, **Check again** is the explicit, owner-initiated recovery path: the Hub-side program
calls the node's `op.authorize` without `quiet`, and the node returns `state` `absent`, `cold`, `awaiting_approval`,
`authorized` or `locked` (with optional stable `code`, `reason`, `prompt` and fixed non-secret `message`). The node's
probe is bounded by `min(25s, within_ms - 500ms)`; the Hub gives this Connection action and its `nodes.call` a 35 s
budget, while ordinary UI actions and node calls keep their existing deadlines. The Hub also strips `quiet` from
`op.authorize` parameters and requires package version 0.4.11 or newer. An older Hub-side package is stopped before
its Check again action can silently take the old quiet refresh path, and an unknown method, missing state or stale
node revision answers `extension_update_required` instead. For this method only, `plugin.node.call` carries the Hub
package version and identity revision so a node that understands the fence refuses to route the call to a stale
program; older nodes ignore those optional fields. Catalog upgrades still reload the Hub program and synchronize the
selected node program through the ordinary extension-upgrade settle flow. The phone approval for a secret write is a
separate consent step and is never skipped or replaced by desktop authorization.

## The CLI in the sessions Persona starts

1Password authorizes `op` per process chain: the resident node and the provider extension hold the approval, and a
process they did not start is another chain. An Agent Persona starts (Claude Code, Codex, Antigravity, pi, Cursor,
etc.) is such a chain, so an `op` call from its shell, from a helper script (`shutil.which("op")`), or via an absolute
path (`/opt/homebrew/bin/op`) would ask for a new approval; on a Mac without Touch ID nobody can answer it, and it
waits until it expires (#17679).

Persona enforces defense in depth across every Agent and Assistant session it starts on macOS and Linux, while keeping
the `personad` node process itself, `pluginHost` extension processes (`onepassword node`), and user-opened terminals
completely untouched:

1. **Process environment layer (`server/internal/node/op_guard.go`)**: Persona injects
   `OP_BIOMETRIC_UNLOCK_ENABLED=false` and `OP_CONFIG_DIR=<nodeDir>/op-guard/config` (a Persona-managed empty
   directory) into every Persona-started Agent and Assistant session environment (start tabs, `agentCommand`,
   `codex-start`, `tab-start`, `personad launch`, Codex app-server daemon starts, runtime bridges (Antigravity,
   opencode, Paseo), and headless/runtime assistants).
   Even if a script calls `/opt/homebrew/bin/op` by absolute path or a shell rc file reorders `PATH`, inherited process
   environment variables keep 1Password CLI v2 from contacting the desktop app or opening an approval dialog.
2. **PATH shim layer (`<nodeDir>/op-guard/bin/op`)**: Prepended to `PATH` in Persona-started sessions (and restored
   after interactive rc files in `codex-start`). Only non-prompting `--version`, `-v`, `version`, and `whoami` are
   delegated to the real `op` binary; every other call is refused immediately with bilingual guidance naming the
   non-prompting channels below.
3. **Claude Code PreToolUse hook (`server/internal/node/op_gate.go`)**: Retained on macOS as an immediate pre-execution
   check for Claude Code Bash calls, aligned with the same tool names.

### Non-prompting read-only metadata for Agents

Verified Persona Agent sessions (Claude Code, Codex via `CODEX_THREAD_ID`, and pane-hosted Agents) can query
read-only 1Password metadata through `personad tool` (or MCP) without triggering desktop approval prompts:

- `personad tool onepassword_vaults`
- `personad tool onepassword_search '{"query":"..."}'`
- `personad tool onepassword_item '{"vault":"...","item":"..."}'`

Calls route through the current node → Hub → `onepassword` extension (`agent_tools`), return only vaults, item
summaries, field names/types/sections, and `op://` references (never secret values, notes, or OTP codes), and always
run quietly (`op whoami` check first; cached metadata or fast `locked` error when desktop authorization is inactive).
To hand a secret value to an Agent run, use `agent_start` with `secret_env`; to create or update an item, use
`personad tool secret_store --from-file -`.
