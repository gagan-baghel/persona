# Reminders sample

A small, real extension for the scheduled-jobs and notification-categories feature (#13402). It uses every new
piece of the extension SDK together: two declared jobs, one switchable alert category, translated titles and a
bounded run log in its data directory.

| It shows | Where |
| --- | --- |
| An hourly `stretch` job (`every_minutes: 60`) that sends one alert in the `stretch` category, priority `P2` | `persona-extension.json` (`contributes.schedules`), `main.go` (`runStretch`) |
| A durable weekday `check` job (`cron: "0 9 * * 1-5"`, `durable: true`) that records each run and sends no alert | `persona-extension.json`, `main.go` (`runCheck`) |
| A notification category the owner can switch off in Settings › Notifications (the contribution switch reaches the program as `initialize.active`) | `persona-extension.json` (`contributes.notification_categories`), `main.go` (`Init.On`) |
| Manifest titles and the stretch alert title in English, Simplified Chinese and Japanese; the alert title is selected from each run's `schedule.run.language` (`en`, `zh-Hans`, `ja`, English `Time to stretch` as the fallback) | `l10n/en.json`, `l10n/zh-Hans.json`, `l10n/ja.json` (`alerts.stretch`), `l10n.go` |
| One JSON line per run in `runs.jsonl`, kept to the newest 500 lines and rewritten atomically | `runs.go` |
| Two test-only configuration fields, `slow_seconds` (0–25) and `always_send` (boolean) | `persona-extension.json` (`configuration`), `main.go` |

The `stretch` runner checks `Init.On("notification_categories", "stretch")` before sending. When the category is
off it sends nothing, so the mute works even on a hub that does not yet enforce categories itself. The test-only
`always_send` setting makes the runner call the hub anyway; a enforcing hub then answers
`{"sent": false, "reason": "muted"}`, which the run line records. The alert's title is a runtime word, not a
manifest title: `l10n.go` embeds the `alerts.stretch` resources from the three `l10n/*.json` files and
`stretchAlertTitleFor(p.Language)` picks the owner's language from the `ScheduleRunParams` the hub sends, falling
back to the English source title for an unknown or empty language. The hub's manifest translation loader reads the
same files' manifest sections and ignores the `alerts` section. The `slow_seconds` setting makes both runners wait
before their work; the end-to-end check uses a 20-second wait on the durable `check` job to interrupt a run and
observe its retry with the same run id and attempt 2. If the run's context is cancelled during that wait (the host
stops the program or cancels the call), the runner returns the context error before sending an alert or appending a
line, so the host records the occurrence as interrupted and retries the durable job instead of treating it as a
successful run. These are ordinary configuration fields, not test knobs in product code.

## runs.jsonl

Each `schedule.run` occurrence appends one JSON object to `runs.jsonl` in the extension's data directory (the
directory the hub gives in `initialize.extension.data_dir`, or `PERSONA_EXTENSION_DATA` for a local check). Lines
are oldest first; the file holds at most the last 500 and is replaced through a temp file plus rename.

| Field | Present when | Meaning |
| --- | --- | --- |
| `job` | always | The schedule contribution id (`stretch` or `check`). |
| `run` | always | The host's opaque occurrence id; a durable retry repeats it. |
| `due` | always | The occurrence's due time, RFC 3339. |
| `attempt` | always | The dispatch attempt, 1–3 for a durable job's retries. |
| `received_at` | always | When the runner entered, before the `slow_seconds` wait. |
| `finished_at` | always | When the run finished recording, after the alert handoff attempt. |
| `notify_ms` | An alert was attempted | Milliseconds spent in `POST /api/v1/notify` (the alert handoff number). The key is always written on an attempted alert, including `0` for a handoff that took under a millisecond. |
| `sent` | An alert was attempted | The hub's `sent` decision; `false` is written explicitly. |
| `reason` | The hub gave one | The hub's decision reason, for example `muted`. |

Example line (the `check` job has no alert fields):

```json
{"job":"stretch","run":"20261205T090000Z-3fa9c1","due":"2026-12-05T09:00:00Z","attempt":1,"received_at":"2026-12-05T09:00:01.204Z","finished_at":"2026-12-05T09:00:01.318Z","notify_ms":112,"sent":true}
```

The host keeps its own bounded run history in the database (status, start delay and run duration); this file is the
sample's own record for authors and for the repository's scheduled-job end-to-end check.

## Test and run

```sh
go test ./...                                 # unit tests plus the SDK's exttest.Check conformance
go vet ./...
gofmt -l .                                    # must print nothing
```

The repository's `scripts/ci/server.sh` "Sample extension tests" step runs `gofmt`, `go vet` and `go test` for
both this directory and `sdk/examples/quicknotes`.

To check the manifest and the built program with the hub's own rules, build a `personad` from this checkout (the
manifest uses the #13402 schedule and category points) and run, from this directory:

```sh
personad extension test                       # builds bin/reminders-<os>-<arch>, validates the manifest and runs conformance
personad extension pack                       # writes dist/reminders-0.1.0.tar.gz (builds every platform in the manifest)
```

Installing onto a hub follows the same sandbox procedure as the Quick notes sample in
`docs/extensions/core-only-features.md`: use the `sand` wrapper defined there, which gives every CLI command a clean
environment with an explicit `PERSONA_HOME`, prints the resolved home and hub, and uses a read-only list before each
write. Do not change only `HOME`: an inherited `PERSONA_HOME` can otherwise send the install to another hub,
including a hub already running on this machine. Every write is additionally bound with
`--expect-home <absolute path>` and `--expect-hub <host:port>`.

```sh
sand extension test
sand extension pack
sand extension list                           # verify the printed sandbox target first
sandw extension install "$PWD/dist/reminders-0.1.0.tar.gz" --yes
```

After install, the extension's two jobs appear on its details as Automatic runs and the `stretch` category appears
in Settings › Notifications › Extension alerts. Switching the category off pauses only that kind of alert;
switching a job off in the contributions list pauses the job while its rows and this `runs.jsonl` stay in place.

It builds against the SDK beside it (`../../go`); an extension of your own starts from `personad extension new`,
which writes a copy of the SDK next to your code.
