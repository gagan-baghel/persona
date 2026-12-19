# Health archive: raw Apple Health samples on the hub (#18135)

Who it serves: the owner who wants every Apple Health record backed up to their own hub, and the tools they run that read it
(a sync script, an extension). The everyday surface is one switch; the counts and the API below are for Agents and advanced
settings. Not to be confused with the web's read-only Health view when the Health module is off (`web/src/lib/health-archive.ts`).

The owner's iPhone reads each HealthKit sample type with an anchored query from the start of its history, then keeps reading
the same anchor for what changed, and uploads the result in batches. The manager's Health module stores every sample once
by its HealthKit UUID in Postgres and hands consumers an ordered change feed. Nothing is converted on the way: the hub keeps
what HealthKit gave the phone, and every consumer decides its own units, day boundaries and source preference.

Status: the contract (#18135), its storage (#18136: `server/internal/db/health_archive.go`, the manager migration
`*_health_archive.sql`) and the HTTP API (#18137: `server/internal/modules/health/health_archive.go`) are in; the iPhone side
follows them. The hub's hello does not announce the archive yet: a client that finds the routes 404 is on an older hub.

## The rules the contract keeps

- **Raw values and raw units.** `value` is the number HealthKit reported in the unit the phone read it in, and `unit` is that
  unit's HealthKit string (`count/min`, `ms`, `%`, `kcal`, `kg`, `degC`, `mL/(kg·min)`...). A `%` value is a 0–1 fraction:
  oxygen saturation 0.97 is 97%, body fat 0.21 is 21%. The hub never multiplies, rounds or re-expresses a value.
- **No derived days.** Sleep, workouts and every other sample keep their own UTC start and end. Which calendar day a night
  belongs to is the consumer's rule.
- **Every sample type.** Quantity, category, workout (with its activities, events, statistics and associated samples), correlation,
  electrocardiogram, audiogram, heartbeat series, state of mind and any later HealthKit class are accepted. A `type` or `kind` is
  checked only for being a well-formed name; the hub keeps no allow-list, so a type a newer phone reads is never dropped.
- **Metadata as given.** `metadata` is the sample's HealthKit metadata dictionary as the phone encoded it, keys unchanged
  (`HKWasUserEntered`, `HKMetadataKeyHeartRateMotionContext`, `HKTimeZone`...).
- **Sleep stages as HealthKit's values.** A `sleep_analysis` sample's `value` is HealthKit's raw `HKCategoryValueSleepAnalysis`
  number and `value_label` the phone's name for it, unchanged: `inBed` (0), `asleepUnspecified` (1), `awake` (2), `asleepCore`
  (3), `asleepDeep` (4), `asleepREM` (5). Every other category type works the same way with its own values.

## A sample

Every record a consumer reads (`changes`, `samples`) has this shape. Unknown fields must be ignored: later versions may add some.

| Field | Type | Meaning |
| --- | --- | --- |
| `seq` | number | The change's sequence number, strictly increasing in commit order. |
| `op` | `upsert` \| `delete` | `upsert`: the sample as it now is. `delete`: a tombstone; the uuid is gone and never comes back as the same sample. |
| `uuid` | string | HealthKit's object UUID (`HKObject.uuid`), the idempotency key. |
| `revision` | number | 1 for a sample as first stored; higher when the phone re-sent different content for the same uuid (a newer encoder) or a reconcile tombstone was revived. Keep the highest. |
| `type` | string | The sample type's name as the phone's catalog names it (`heart_rate`, `sleep_analysis`, `workout`, `electrocardiogram`...). |
| `kind` | string | The HealthKit class: `quantity`, `category`, `workout`, `correlation`, `electrocardiogram`, `audiogram`, `heartbeat_series`, `state_of_mind`, or a later one. |
| `start`, `end` | string | RFC 3339 in UTC with milliseconds (`2026-11-27T00:01:02.000Z`). Absent on a tombstone whose sample was never stored. |
| `tz` | string | An IANA time zone, absent when unknown. |
| `tz_source` | `sample` \| `stream` | `sample`: from the sample's own `HKTimeZone` metadata. `stream`: the phone's zone when it uploaded, which can differ from where the sample was taken. |
| `value` | number \| null | HealthKit's raw value: a quantity in `unit`, a category's raw integer. `null` when the class has none (a workout, a correlation). |
| `value_label` | string | A category value's HealthKit name, as the phone sent it (absent otherwise). |
| `unit` | string | HealthKit's unit string for `value`; empty for a category. |
| `source_bundle_id` | string | `HKSourceRevision.source.bundleIdentifier`. Tells Apple Watch, iPhone and third-party apps apart; data another app wrote into Health (a band's own app, for example) comes back with that app's bundle id. |
| `source_name` | string | `HKSourceRevision.source.name`. |
| `source_version` | string | `HKSourceRevision.version`. |
| `device` | object | `{name, model, hardware, product_type}`: `HKDevice.name`, `.model`, `.hardwareVersion` and `HKSourceRevision.productType` (`Watch0,0`). Empty strings when HealthKit gave none. |
| `metadata` | object | The metadata dictionary, raw (`{}` when the sample has none). |
| `extra` | object | The class's own properties as the phone read them, raw: a workout's activity type, duration, totals, activities, events and statistics; an ECG's classification, average heart rate and voltage measurements; a quantity's `count` and series statistics. Absent when there are none. |
| `associations` | array | `[{uuid, type}]`: the samples a workout is associated with or a correlation contains, by reference. Each is stored as a sample of its own. |
| `stream` | string | The phone install that last saw the sample (an unchanged re-upload moves it without a new `seq`). |
| `generation` | number | That install's read round that last saw the sample (see "Reconcile"). |
| `received_at` | string | When the hub last stored a change to it. |
| `deleted_at`, `reason` | string | On a tombstone: when, and why: `healthkit` (the phone saw HealthKit delete it) or `reconcile` (a full re-read no longer found it). |

Raw samples overlap: iPhone and Apple Watch both record steps, distance and energy, and Apple's daily totals pick one source
per period. Summing raw samples across sources double counts; pick a source per type or de-duplicate by time.

## Uploading a batch (the phone)

`POST /api/v1/assistant/health/archive/batches`, a full credential only, `Content-Type: application/json`, optionally
`Content-Encoding: gzip`. One batch holds one type. Retrying a batch reuses its `batch_id` and gets the first answer back.

```json
{
  "v": 1,
  "batch_id": "6f0c8f8e-0000-4000-8000-000000000001",
  "stream": {"install_id": "9a1d…-uuid", "time_zone": "UTC", "device_model": "iPhone00,0",
             "os_version": "0.0", "app_version": "1.0 (100)"},
  "trigger": "background_delivery",
  "type": "sleep_analysis", "kind": "category",
  "generation": 0, "phase": "backfill", "complete": false,
  "anchor": "a1.<opaque>",
  "sources": [{"bundle_id": "com.apple.health.<id>", "name": "Apple Watch", "version": "0.0"}],
  "devices": [{"name": "Apple Watch", "model": "Watch", "hardware": "Watch0,0", "product_type": "Watch0,0"}],
  "samples": [
    {"uuid": "3c1e…", "start": "2026-11-27T22:41:00.000Z", "end": "2026-11-27T23:12:30.000Z",
     "tz": "UTC", "value": 3, "value_label": "asleepCore", "unit": "",
     "source": 0, "device": 0, "metadata": {"HKTimeZone": "UTC"}}
  ],
  "deleted": ["0b7d…"]
}
```

- `sources` and `devices` are listed once per batch; a sample names them by index (`source`, `device`; absent when HealthKit
  gave none). The stored sample carries the fields themselves.
- `trigger`: `background_delivery`, `app_refresh`, `processing`, `push`, `foreground` or `unlock`: what woke the phone.
- `phase` is `backfill` while the type's first full read runs and `incremental` afterwards. `complete: true` on the last
  backfill batch of a round starts the reconcile. `anchor` is the phone's opaque anchor after this batch, kept for the status
  page only; the phone commits it locally after a 2xx.
- `tz` on a sample is the sample's own `HKTimeZone`; when absent the stream's `time_zone` is stored with `tz_source: stream`.
- The answer: `{batch_id, duplicate, inserted, unchanged, revised, revived, deleted, reconcile, swept, seq_max}`. `reconcile` is
  `none`, `swept` or `held`.
- Limits: at most 5000 samples plus deletions per batch, 4 MiB gzip-encoded or 24 MiB plain, and 24 MiB once decoded (a body
  that inflates past it is refused, 413; an unknown `Content-Encoding` is 415). A batch that breaks them or the
  shape is refused with 400 or 413 and the phone drops it (as workout reports do); 409 `health_archive_disabled` when the owner
  switched the archive off.

## Storage semantics

- One row per uuid. A new uuid is stored with a new `seq`. The same uuid with the same content gets no new `seq` (only its
  `generation` moves), so a re-read does not flood consumers. Different content raises `revision` and takes a new `seq`.
- A deleted uuid stays deleted: HealthKit never reuses one. A deletion of an unknown uuid stores a tombstone, so a sample that
  arrives after its deletion is not revived. Tombstones are never removed: reading from `after=0` always yields the final state.
- Every writer takes one transaction-scoped advisory lock before it takes sequence numbers, so `seq` order is commit order and a
  cursor reader never skips a row that commits late. A read runs in one repeatable-read snapshot and reports its `high_water`:
  every `seq` up to it has committed.
- A batch is one transaction: a batch the database refuses leaves no sample, receipt or sequence number behind. Its answer is
  kept 30 days for retries; a later retry is still harmless, since samples dedupe by uuid.
- A tombstone whose sample was never stored has no `start` and appears only in the change feed, not in the samples of a type.
- **Reconcile.** A reinstall or a lost anchor makes the phone re-read a type from scratch with `generation + 1`. When that
  round's last batch says `complete`, live rows of the type the round did not see are tombstoned with reason `reconcile`, which
  catches deletions HealthKit no longer reports. It is held, sweeping nothing, when the round saw no rows or fewer than half of
  the type's live rows: revoking Health read access makes HealthKit return nothing, and that must never erase the history. A held
  type reports `reconcile: held` in `status`. A `reconcile` tombstone whose uuid is uploaded again is revived as an `upsert` with a
  higher `revision`.

## Reading

`Authorization: Bearer <token>`: the owner's full credential, a scoped device token or an extension granted
`health.archive.read`. That scope is granted by name only (it is not part of an extension's token of every scope) and opens
nothing but the read routes below; read-only and answer-only (watch) devices are refused, and only a full credential uploads or
switches the archive. Times are RFC 3339 UTC.

### Changes

`GET /api/v1/assistant/health/archive/changes?after=<cursor>&limit=<n>&types=<a,b>`

- `after`: `0` the first time, then the previous answer's `next`. `limit` 1–2000, default 500. `types` optional, comma separated;
  rows of other types are skipped and not returned later.
- `{changes: [sample], next, has_more, high_water}`. `next` and `high_water` are decimal strings. At least once: a sample that
  changed twice since the cursor appears once, in its latest state, at its latest `seq`. Save `next` only after your own
  transaction commits.
- Apply by `uuid`: an `upsert` replaces what you have when its `revision` is at least yours; a `delete` marks it deleted (store
  a tombstone even when you never had the sample).

### Samples of a type

`GET /api/v1/assistant/health/archive/samples?type=<type>&start=<t>&end=<t>&cursor=<c>&limit=<n>&include_deleted=<bool>`

Samples of one type whose `start` is in `[start, end)` (both optional), ordered by `start` then `uuid`, keyset-paged:
`{samples: [sample], next_cursor, has_more, high_water}`. For a full rebuild of one type: page through it, then follow `changes`
from the first page's `high_water`.

### Batches, status and the switch

- `GET /api/v1/assistant/health/archive/batches/{batch_id}`: a stored batch's answer and when it arrived (404 if unknown).
- `GET /api/v1/assistant/health/archive/status`: `{enabled, revision, high_water, live, deleted, types: [{type, kind, live,
  deleted, first_start, last_end}], streams: [{stream, device_model, os_version, app_version, time_zone, created_at,
  last_batch_at, types: [{type, kind, phase, generation, anchor, samples, complete_at, reconcile, last_batch_at}]}]}`.
- `GET /api/v1/assistant/health/archive/settings` → `{enabled, revision}`; `PUT` the same with the revision read (full credential
  only; 409 and the current state when it moved). Off by default. Switching it off stops new uploads and keeps what is stored.

### Credentials for a consumer, and rotating them

The owner issues a scoped device token with only this scope: `POST /api/v1/auth/tokens`
`{"name": "<consumer>", "kind": "other", "scopes": ["health.archive.read"]}`, and checks the answer's `role: scoped` and `scopes`.
Scoped tokens are independent rows: issuing a new one leaves the old one working. Rotate by issuing the new token, switching the
consumer to it, then revoking the old one with `DELETE /api/v1/auth/tokens/{id}`. A revoked token gets 401; one without the scope
403 `permission_denied` with `scope`.

## Errors

403 `permission_denied` (with `scope`): the credential lacks `health.archive.read`. 401: revoked. 503 `assistant_offline`: the
manager is not connected; back off and retry. 404: a hub without the archive.
