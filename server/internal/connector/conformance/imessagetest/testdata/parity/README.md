# iMessage parity goldens (opt-in writer)

`TestWriteParityGoldens` records the standard reader's answers on a synthetic Mac home and the
standard connector's output for canned node replies. The writer pins this tree to the Persona commit
under test for comparison with packaged builds. Keep generated files outside the checkout.

## Run the writer

From `server/`, with Go 1.27 and `sqlite3` 3.33 or newer (the `-json` option; the system sqlite3 on current Linux
and macOS qualifies) on `PATH`:

```sh
PERSONA_IMESSAGE_PARITY_OUT=<dir> \
PERSONA_IMESSAGE_PARITY_COMMIT=$(git rev-parse HEAD) \
  go test -count=1 -run TestWriteParityGoldens ./internal/connector/conformance/imessagetest/
```

`PERSONA_IMESSAGE_PARITY_OUT` is the directory the tree is written into (created if missing).
`PERSONA_IMESSAGE_PARITY_COMMIT` is the persona commit the goldens are pinned to; the package's `port.json` records
the same commit as its source. Without `PERSONA_IMESSAGE_PARITY_OUT` the test skips, so the normal package test
run is unaffected. With the output variable set but `PERSONA_IMESSAGE_PARITY_COMMIT` empty, or without a usable
sqlite3, the test fails (the writer must not silently skip the reader cases).

The writer reads only `server/extensions/imessage/reader/testdata/home`, the synthetic fixture built by
`server/extensions/imessage/reader/testdata/gen/make.py`.

## Tree

```
<dir>/
  meta.json
  reader/
    <case>.json
  hub/
    status.json
    inbox.json
    archive.json
    tools.json
    tool_calls.json
    catalog.json
```

Every file is two-space-indented JSON with a trailing newline.

### `meta.json`

`{source_commit, now, machine_id, machine_name}`. `source_commit` is
`PERSONA_IMESSAGE_PARITY_COMMIT`; `now` is the run instant in RFC 3339 with nanoseconds that the hub cases use for
their time-relative canned chat pages (the package replays its injectable clock at this instant); `machine_id` is
`m-studio` and `machine_name` is `Studio Mac`.

### `reader/*.json`

One file per reader case, each `{method, params, mac, result}` on success or
`{method, params, mac, error: {code, message}}` on failure. The cases call the same `imessage.ServeReader` the node
dispatches, with `reader.New(<absolute fixture home>, <sqlite3>, "launchd", "/Applications/Persona.app/Contents/MacOS/personad")`
and `mac` as recorded:

- `list_mac`, `list_not_mac`: `connector.list` on a Mac and off a Mac;
- `chats_all` (`limit 50`), `chats_small` (`limit 2`) with `chats_small_next` using its returned `before`,
  `chats_contacts` (`keep: "contacts"`);
- `older_<chat id>` (the app's own view, no `keep`) and `older_contacts_<chat id>` (`keep: "contacts"`) for every
  chat id of `chats_all` (`limit 200`);
- `changes_first` (`cursor ""`, `limit 300`, `days 36500`, `keep contacts`), `changes_small` (`limit 3`) with
  `changes_small_next` using its `next`;
- `search_01..search_10`: every query string used by `changes_test.go`'s `TestSearch` and
  `TestSearchDoesNotMatchMaskedCodeDigits` (`limit 20`, `days 36500`, `keep contacts`), in first-use order; the
  blank query is an error case;
- `err_no_chat` (`older` for `imessage-ffffffffffff`), `err_unknown_method` (`connector.nope`),
  `err_other_id` (`chats` with `id "other"`).

The reader tree is deterministic: two writing runs into different directories produce byte-identical `reader/`
trees.

### `hub/status.json`

An array of `{name, answer, status, detail}` for a `Remote` built with `Config{Machine: "m-studio"}` and display
name `Studio Mac`, zone UTC, after `Check`. `status` is `Remote.Status` with `LastSync` zeroed (the check stamps
the wall clock on an ok list); `detail` is `Remote.Detail`. The cases are:

- `list_ok_launchd`: the healthy `connector.list` answer from `list_mac` (`via "launchd"`);
- `list_no_permission_ssh`: a real no-permission list answer produced with a sqlite3 that refuses the synthetic
  database, carrying the built-in's Chinese ssh guide;
- `list_empty_not_mac`: the empty `connectors` list (`list_not_mac`);
- `caller_offline`, `caller_node_too_old`, `caller_no_permission`, `caller_plain_error`: the Caller returns
  `ErrOffline`, `ErrNodeTooOld`, `ErrNoPermission` or a plain error. For these, `answer` is
  `{"error": {"kind": <offline|node_too_old|no_permission|plain>, "message": <error text>}}`; the parity replay
  feeds the matching failure to its node caller.

### `hub/inbox.json`

`{now, answers, things, things_ai_off}`. `answers` is the method-to-result map fed to the `Remote`
(`connector.chats` from `persona_test.go`'s `chatsPage(now)`, `connector.older` from `olderPage`). `things` is
`Collect` after `look` with Hand to Persona on; `things_ai_off` is `Collect` after `SetAI(false)` (an empty list).

### `hub/archive.json`

`{answers, batches, next, more, ai_off}`. `answers.connector.changes` is the exact `changes_first` reader result.
`batches`, `next` and `more` are `Remote.Changes(ctx, "", 0)` with Hand to Persona on (the mapped knowledge-base
batches). `ai_off` is `{batches: [], next: "", more: false}` from the same call after `SetAI(false)`.

### `hub/tools.json`

`Remote.Tools()` with Hand to Persona on: the three rendered read tools as `[{name, description, input_schema}]`
(`imessage_chats`, `imessage_read`, `imessage_search`), including the prompt-rendered descriptions and schemas.

### `hub/tool_calls.json`

One entry per case `persona_json_test.go` runs (`imessage_chats` with `{}`, `imessage_read` with
`{"chat":"imessage-000000000001","limit":5}`, `imessage_search` with `{"query":"周五"}`):
`{tool, args, answers, text, json}` where `text` is `Remote.Call`'s model-facing answer and `json` is
`Remote.CallJSON`'s subscription answer. The canned answers use the fixed 2026-10-30 instant the existing tool
tests use.

### `hub/catalog.json`

After `look`, the writer records the four tools (`chats`, `read`, `search`, `inbox_things`) from `Remote.Catalog`
in `sources` and the `Remote.CatalogCall` answer for `inbox_things` with `{}` in `inbox_things`.
`TestInboxThingsAreCollectsRows` in `internal/subscriptions` compares both with the connector framework's
validated answers.

## Determinism

`reader/` contains only values derived from the fixed synthetic fixture and the protocol inputs, so it is
byte-identical across runs. The `hub/` files embed timestamps relative to `meta.now` (the run instant); two runs
therefore differ only in values derived from `meta.now` (and `meta.json` itself). The package's parity tests pin
their clock to `meta.now`, so the committed tree replays deterministically.
