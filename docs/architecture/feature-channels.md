# Feature channels: dev, beta and stable

**Who this serves**: contributors who add a feature switch or move a feature to its next stage, and reviewers of those
changes. People using Persona see the result as one choice in Labs: how early they want new features.

Each assistant (manager) picks a **feature channel**, the way an operating system's preview program does. The channel
decides which features are on, from each feature's **stage** in the registry, `spec/features.yaml`. A switch for one
feature still exists and wins over the channel.

## Status

| Part | State |
| --- | --- |
| Registry `spec/features.yaml` and its format check `scripts/ci/feature_registry.py` | In place |
| The manager working out the features whose choice is a manager setting, and the device features up to the channel | In place |
| Storing a channel and the [API](#api) | In place |
| Keeping the previous behavior when a `replaces` feature reaches `stable` | In place |
| Labs on the web | In place |
| Labs on the iPhone, Persona's settings tool | Not yet |
| Features `manager.json` or the environment default or lock (`memory_dreaming`, `sota_tool_surface`, `attention_decay`, `memrecall_snr`, #35758) | In place. `attention_decay` and `memrecall_snr` are locked to the file's or the environment's value, unset being off, so they behave as before |
| Features kept under their own settings key (`stored: {setting: …}`), and those stored only in a browser | Not yet. They behave as before |

A manager stays on `stable` until someone chooses another channel in Labs on the web or through the API. Each later
change says which part of this page it puts in place.

## Channels

| Channel | Turns on features at | Who can choose it |
| --- | --- | --- |
| `stable` (the default) | `stable` | Everyone |
| `beta` | `beta`, `stable` | Everyone |
| `dev` | `dev`, `beta`, `stable` | Only on a device where **Developing Persona** is on ([developing-persona.md](../operations/developing-persona.md)) |

- One channel per manager, shared by all its devices. A new manager starts on `stable`, and nothing but a person's choice
  moves it.
- `dev` is listed only on a device where Developing Persona is on. A manager already on `dev` shows `dev` on every device,
  and any device can move it back to `beta` or `stable`.
- **Choosing a channel is an explicit choice.** Choosing `beta` or `dev` counts as choosing every feature at the stages
  that channel adds. Moving back turns them off again. Choices made for one feature are kept either way.
- Before moving to a newer channel, Labs lists the features that will turn on and marks the ones that make model calls.

## Stages

A feature moves to its next stage only through a reviewed change to its entry in `spec/features.yaml`; nothing moves by
date on its own. The change states the dates and the release it relies on.

| Stage | Meaning | Moves on when |
| --- | --- | --- |
| `dev` | Being built; may be incomplete | Every client it targets is done and its tracking issue states exit criteria. Then `beta`, with `beta_since` |
| `beta` | Built and being tried | At least 30 days in `beta`, with a stable release in between. Then `stable`, with `stable_since` (date and release) |
| `stable` | Shipped | Its switch has offered a way back for at least one stable release. Then the switch and the old path go, and the entry becomes `removed` |
| `deprecated` | Going away; on like `stable` | The feature and its switch are removed |
| `removed` | The switch is gone | Never: its id is not reused. `graduated` says whether the feature stayed on |

## Kind: additive or replaces

`kind` in `spec/features.yaml` says what turning a feature on does to people who already use Persona.

- **`replaces`** changes something familiar: a core task workflow, a habitual gesture or shortcut, primary navigation,
  a page's way of working, or what a primary view shows by default (the list in
  [PRINCIPLES.md](../design/PRINCIPLES.md#reversible-rollout-for-existing-ui-interaction-changes)). When it reaches
  `stable`:
  - a manager that already existed and never chose for this feature keeps the previous behavior. Labs tells it a new
    version is available, and one switch turns it on;
  - a new manager gets the new behavior;
  - a manager on `beta` or `dev` chose it with its channel while it was in `beta`, so it stays on.
- **`additive`** only adds something new. Its new entry points start hidden
  ([core-ui-governance.md](core-ui-governance.md#upgrade-decisions)), so it turns on for every manager whose channel
  includes its stage.
- An entry without `kind` counts as `replaces`, the reading that switches nobody. Set `kind` before a feature leaves
  `beta`.

The manager remembers the stage it last saw for each feature, so the previous behavior is kept at the upgrade that
carries the move to `stable`, and never on a fresh install. An explicit choice either way ends it.

## Working out whether a feature is on

The manager works it out for every feature, and the first rule that applies wins:

1. **Removed**: on when it graduated, off otherwise.
2. **Lock**: a `manager.json` key or environment variable the entry names as `lock`.
3. **Requirements**: off while a feature or module it `requires` is off, or the other side lacks the capability.
4. **Explicit choice**: on or off, chosen for this feature.
5. **`manager.json` default**: `file_default`, kept only so older keys behave as before.
6. **Previous behavior kept**: a `replaces` feature, as above, or a feature the channel began to decide after it existed
   (`channel_since`): a manager whose stages were recorded before it, on a channel that turns it on, with no choice for
   it, keeps it off and Labs offers the new version. Moving to a channel ends this for the features at the stages it
   adds.
7. **Channel**: on when its stage is one the channel turns on.

No choice and an explicit choice are stored apart, as Labs fields are today (`null`, `true`, `false`). Clients show what
the manager works out, with the stage and the rule that decided it; they never work it out themselves. A feature with
`scope: device` stops at the channel on the manager, and the device then applies its own explicit choice, the
device-local case [server-first-logic.md](server-first-logic.md) allows.

## Labs discovery window

A feature in `spec/features.yaml` may declare an optional 14-day discovery display window through
`labs_window: {owner, labs_until, settings_target}`. The manager projects two optional, additive fields onto that
feature's decision for the current UTC calendar day:

- `display_placement`: `"labs"` before `labs_until` (while the feature is highlighted in Labs), and `"advanced"` on and
  after `labs_until` (once it settles into its owning advanced Settings page).
- `settings_target`: the dotted named destination in advanced Settings (for example, `appearance.sidebar-keep-place` or
  `agents.highlights`).

This window controls **where the entry is shown and nothing else**:

- It is completely decoupled from release stages (`dev`, `beta`, `stable`, `deprecated`). Reaching `labs_until` does not
  promote or retire a feature's stage, and does not change `effective` or `source`.
- It never rewrites a user's explicit on, off, or unset choice. Controls settled into advanced Settings keep the same
  three-state storage, compare-and-write checks, stage mark, and Modified-only tracking.
- Clients resolve Settings search, Labs, advanced Settings, and What's New links through the same named
  `settings_target`, so each windowed feature appears once at its active location. Features without `labs_window`, older
  hubs that omit the fields, unknown placements, or destinations a client does not host stay in Labs.

## API

`GET /api/v1/assistant` carries these fields while the manager names the `feature_channels` capability
([protocol.md](../protocol/protocol.md#health-check-and-feature-flags)):

| Field | Meaning |
| --- | --- |
| `feature_channel` | The channel in effect: `stable`, `beta` or `dev`. A stored channel this version does not know reads as `stable` |
| `features` | Each feature the manager decides, in the registry's order: `id`, `stage`, `effective`, `source`, the rule that decided it (`lock`, `dependency`, `override`, `file_default`, `kept_previous` or `channel`), `cost`: `model` when turning it on makes model calls (`cost: model` in the registry), else `none`, and optionally `display_placement` (`labs` or `advanced`) and `settings_target` when the entry declares `labs_window`. A device feature stops at the channel. A feature `manager.json` or the environment locks is listed with its lock. Removed features, those their own settings key decides, and those needing a module the manager does not run are not listed |
| `feature_channel_changes` | For each other channel, `on` and `off`: the features moving there would turn on and off |

A full-role `PUT /api/v1/assistant` that names its manager may send:

- `feature_channel`, with `expected_feature_channel`, the channel the client last read.
- `feature_overrides` `{id: true | false | null}`, with `expected_feature_overrides` (`null` is no choice). Each choice
  is written to the setting that already stores it, and `null` returns the feature to its channel.
  `main_context_menu` keeps its own write, which plans the menu change.
- Refusals: 400 `unknown_feature_channel`, `unknown_feature`, `feature_not_per_manager`, `feature_set_through_ui_labs`,
  `feature_module_off` for a feature whose module the manager does not run, or `feature_set_twice` when the same
  request also sets that setting by name; 409 `feature_removed`; and 409 `configuration_conflict` for a stale expected
  value. A channel change broadcasts `assistant_settings`.

The manager itself writes `feature_seen_stage` (the stage of each feature at its last start) and
`feature_kept_previous` (the features keeping their previous behavior) on start, under the settings write lock; a `PUT`
never sets them, and any choice for a kept feature, made through either write, ends it.

The Labs fields keep carrying the stored choice (`null`, `true` or `false`). The view's per-feature booleans, such as
`timeline_highlights`, carry the effective value, and an `expected_*` value for one of them is compared with it.

## Feature channel and update source

These are two separate choices, stored apart, and neither changes the other.

| | Feature channel | Update source |
| --- | --- | --- |
| Decides | Which features are on | Which releases the Persona server installs: Release, Beta or Web development |
| Kept | Once per assistant | Once per Persona server: [hub-update.md](../operations/hub-update.md) ("Beta updates (opt-in)") |

A beta release on the `stable` channel runs only stable features. A stable release on the `beta` channel turns on the
beta features it carries. When someone switches the update source to Beta, Persona says once that this does not turn on
features in testing, and where the feature channel is chosen.

## Where people choose

- **Labs** on the web and the iPhone: the channel at the top, and each feature in its usual category with its stage
  marked. A feature someone set themselves is marked on its card, whose details give the default and a way back to it.
  Each client lists only the features it shows (`clients`).
- **Persona's settings tool**: a `features.channel` key beside the existing `labs.<id>` keys. Moving to an older channel
  follows the Tier 1 rule ([config.md](../operations/config.md#managerjson),
  `assistant.auto_approve_reversible_settings`). Moving to a newer one always asks with a card that lists the features
  turning on. The tool offers `stable` and `beta`; `dev` is chosen in Labs.

## What channels do not cover

- Permission and approval policies, which say what is allowed rather than how new something is.
- Turning modules and extensions on or off, which are lasting switches that keep the user's data.
- Where an entry point is placed ([core-ui-governance.md](core-ui-governance.md)), and the hub's `features` capabilities;
  an entry can name a capability in `requires`.
- Switches outside the manager: the hub's, a computer's and other processes' environment switches cannot read a
  manager's channel.
- The update source, above.

## Adding or moving a feature

- Register a new feature switch in `spec/features.yaml` with its stage, and run `python3 scripts/ci/feature_registry.py`.
- A significant change to something familiar ships behind a switch first
  ([PRINCIPLES.md](../design/PRINCIPLES.md#reversible-rollout-for-existing-ui-interaction-changes)), registered as
  `replaces`.
- Moving a stage is its own small change to the registry that names the tracking issue, the dates and the release.
- Labs on the web follows this lifecycle ([web.md](../web/web.md#labs)).
