# Dual-track Core and UX verification

Tracking issue: [#40625](https://github.com/nwverse/persona/issues/40625) (dual-track Core and UX verification implementation,
extended to four orthogonal verification layers L1-L4 and six repository-wide module domains). Historical origin:
[#39657](https://github.com/nwverse/persona/issues/39657) (review-standard governance: tiered `REVIEW.md`, the Scan-Verify
pipeline and unified P0/P1 blocking). Design proposal:
[ux-core-verification-dual-track.md](../design/proposals/ux-core-verification-dual-track.md). Invariant source:
[ux-invariants.md](../review/ux-invariants.md). Audience: contributors, maintainers, human reviewers and the PR review
automation.

This document holds the foundation PR 0 deliverable of #40625, the Wave 0-1 evidence sync and the Wave 2 C5 L2 readiness
policy. It records the maintained evidence mapping for the two equal first-class verification tracks:

- **Track B, UX experience and responsiveness:** invariants `U1`-`U6` and performance budgets `R4`-`R5` from
  `docs/review/ux-invariants.md`.
- **Track A, Core stability and performance:** the shared Rust core (`native/app-core`), permission confirmation
  (`server/internal/assistant/task/permconfirm`), the role pipeline
  (`server/internal/assistant/rolepipeline`), the extension manager (`server/internal/extmgr`),
  `server/internal/sessionlist`, the shared fixture contracts under `spec/fixtures/`, the repository's three existing TLA+
  and trace-refinement precedents, and the bounded `permconfirm` TLA+ pilot added by A4.

Except for `scripts/test/test_verify_dual_track.py`, added by this change, every test, fixture, benchmark, specification and
script path listed below exists on the current base commit. Each matrix row names an executable check or a fixture that names
one, the local command to run it, and the tracking issue item that owns the remaining gap. A gap pointer means the current
evidence is partial or older than the tracking issue's checklist; it is never reported as complete coverage.

## 1. Four orthogonal verification layers (L1-L4)

The layers are orthogonal to each other and each is chosen for the class of defect it can actually catch. No layer
substitutes for another.

| Layer | Class of defect | Tooling and anti-vacuity gates | Coverage target | Status on main |
| --- | --- | --- | --- | --- |
| `L1` Temporal formalization | Concurrency, protocol and UI-interaction state-machine defects | TLA+ / TLC reusing the existing specifications and trace-refinement precedents. Four anti-vacuity gates: normal, crash and deadlock coverage; reachability probes for every modeled state and action; specification ablation; implementation mutant matrix. Rapid or fuzz-driven JSONL trace generation from real code, validated against the specification with `--tamper-selftest` proving tampered traces are rejected | 100% of P0 concurrency protocols and critical UX state machines modeled; 100% mutant kill rate; 100% of modeled protocols paired with real-code trace refinement | Bounded `permconfirm` U1 pilot landed (#40754); shared C1/C2 harness and C3 counterexample pipeline planned or in progress |
| `L2` Unbounded algebra and policy kernel | Unbounded forall-N theorems and complex policy evaluators that bounded TLC cannot establish | Lean 4 local opt-in only, zero `sorry` and zero custom axioms, plus a compiled differential oracle comparing the verified kernel against the production implementation on generated inputs. See section 3 | Trigger-only; no Lean 4 lane is opened until the Wave 4 evaluation records a trigger | Wave 2 C5 policy documented; no Lean 4 files, toolchain or lane on `main` |
| `L3` Real-code randomized exploration and deterministic simulation | Ordering, parsing, state-machine and projection defects found by generated inputs | Go `rapid` property tests with `-race` and `*_bench_test.go` hot-path benchmarks; bounded seeded state machines in the Rust core; UI Model-Based Testing that drives the real browser or state machine with shrinking; minimized counterexamples under `spec/fixtures/` replayed by every consumer the domain names | 100% of Core, concurrency, messaging and projection packages covered by at least one property, simulation or benchmark check | Go rapid A1 (#40751), Go benchmarks A3 (#40752), Rust seeded property tests A2 (#40762) and Rust test-only classification A2a (#40749) landed; C3 pipeline and Wave 3 D1-D6 planned or in progress |
| `L4` Real-browser and native UX, geometry and performance | Perceived responsiveness, layout geometry, accessibility focus and mode-confusion defects | Playwright `PerformanceObserver` budgets (CLS <= 0.1, INP <= 200 ms, LoAF <= 50 ms) with full-motion runs (`reducedMotion: 'no-preference'`), declarative DOM overlap/clipping and keyboard focus-reachability invariants; Apple `PerfTestCase` and `XCTHitchMetric`; Android Robolectric and `RustCoreDeviceBenchmark`; HarmonyOS `PerformanceAndLeaks`; Desktop and Browser Extension checks; UI governance ratchets | 100% of `docs/review/ux-invariants.md` (`U1`-`U6`, `R4`-`R5`) mapped to executable assertions; zero committed PNG or recording baselines | B1 Web Vitals Playwright spec landed (#40753); C4 shared helpers and B2-B4 plus Wave 3 D4-D5 planned or in progress |

## 2. Six repository-wide module domains

| Domain | Scope | Evidence on main | Gaps and next waves |
| --- | --- | --- | --- |
| 1. App Core (`native/app-core`) | Continuity, sync, `SyncDriver`, storage, wire envelope, stream chunks, gates, runtime and FFI | `native/app-core/README.md`, `native/app-core/REVIEW.md`, `native/app-core/crates/persona-core/tests/continuity_sync_properties.rs`, `native/app-core/crates/persona-core/tests/wire_snapshot_properties.rs`, `native/app-core/crates/persona-core/tests/continuity_fixtures.rs`, `native/app-core/crates/persona-core/tests/sync_driver.rs`, `native/app-core/crates/persona-core/tests/stream_chunks_projection.rs`, `scripts/ci/core.sh`; Rust test-only classification in `scripts/test/core_paths.py` (#40749) and bounded seeded properties (#40762) | D1 planned (TLA+ and trace refinement for continuity, sync, `SyncDriver`, storage, envelope, stream chunks, gates, runtime and FFI); C3 minimized-counterexample pipeline planned; A5 core fixes only if a defect is exposed |
| 2. Concurrency and orchestration control plane | `server/internal/assistant/task/permconfirm`, `server/internal/assistant/rolepipeline`, task supervision, closeout and auto-park, manager-handover, `schedule` calendar cursor, plus the existing `turnfsm` and `server/internal/upgrade/spec` specifications | Go `rapid` tests in `server/internal/assistant/task/permconfirm/decision_rapid_test.go` and `server/internal/assistant/rolepipeline/transition_rapid_test.go` (#40751); hot-path benchmarks in `server/internal/assistant/task/permconfirm/hotpath_bench_test.go` and `server/internal/assistant/rolepipeline/hotpath_bench_test.go` (#40752); bounded `permconfirm` TLA+ and trace refinement under `spec/formal/permconfirm/` with `scripts/ci/verify_formal_permconfirm.sh` (#40754); existing `server/internal/upgrade/spec/` and `server/internal/node/agentexec/agy/turnfsm/tla/` specifications | D2 planned beyond the A4 pilot; C1/C2 shared harness and trace pipeline planned |
| 3. Messaging, streaming and extension bus | `transcript` turns, branches and rewind; queued prompt durability and interrupted-reply recovery; counts settlement; quiet-relay and push-relay; `server/internal/extmgr` and eventbus offset, replay, gap and generation fence; `jobrunner` and `nodecallback` | `server/internal/extmgr/lifecycle_rapid_test.go` (#40751), `server/internal/extmgr/hotpath_bench_test.go` (#40752), `server/internal/sessionlist/row_machine_rapid_test.go` (#40751), existing transcript, counts, jobrunner and extension fixtures, `native/app-core/crates/persona-core/tests/stream_chunks_projection.rs` | D3 planned (temporal models, real-code trace validation, `rapid` or seeded simulation and `-race` benchmarks where hot paths exist) |
| 4. UX interaction state machines | Approval card mutual exclusion and non-resurrection (U2), owner-visible text, refusals and folding (U3), `chat-scroll-fsm` anchor and send/undo (U4), streaming Markdown and bounded card fallback (U5), and the existing `apple/verify/composer-hold/ComposerHold.tla` | Existing TLA+ `apple/verify/composer-hold/ComposerHold.tla`; Web unit and Playwright suites in section 4; `web/e2e/ui/web-vitals-budget.spec.ts` reading-anchor and scroll-stability checks (#40753) | D4 planned (finite-state models plus Model-Based Testing driving Playwright and declarative geometry or focus assertions); C1/C2 planned |
| 5. UI governance, layout geometry and perceived performance | Web CLS, INP, LoAF, full-motion, first-screen and deep-link budgets; declarative geometry and focus-trap checks; `spec/ui-governance/` U6; Apple, Android, HarmonyOS, Desktop and Browser Extension checks | `web/e2e/ui/web-vitals-budget.spec.ts` (#40753), `web/src/lib/web-telemetry.ts`, `scripts/ci/changed_ratchets.py`, `scripts/ci/ui_placement_ratchet.py`, `scripts/ci/ui_governance/integrity.py`, and the native or platform harnesses in section 4 | C4 shared L4 helpers and D5 planned; B2-B4 planned or in progress |
| 6. Cross-client convergence and rolling upgrades | multi-hub, N-1 compatibility, wire additive contracts and the existing `UnifiedCutover.tla` specification | `server/internal/upgrade/spec/` suite through `scripts/ci/upgrade_formal.sh` and `.github/workflows/upgrade-formal.yml`; shared `spec/fixtures/` wire, continuity and sync fixtures; `docs/protocol/rolling-upgrade-compatibility.md` and `docs/architecture/evolution-guide.md` | D6 planned (trace validation and shared fixtures for multi-hub and N-1 compatibility); C1/C2 planned |

## 3. L2 (Lean 4) readiness and trigger policy (Wave 2 C5)

**Standing decision.** No Lean 4 lane is opened in Wave 2. Evaluation happens in Wave 4 (issue item E2). On `main` today
there are no Lean 4 files, no Lean 4 toolchain and no Lean 4 lane. The bounded TLA+ specification under
`spec/formal/permconfirm/` is an L1 lane, not L2.

**Exact trigger.** Open an L2 lane only when a candidate rule satisfies one of these conditions:

- it is an unbounded forall-N theorem: a safety or liveness property quantified over arbitrary N or unbounded state that
  bounded TLC cannot establish for all N; or
- it is a complex policy evaluator whose decision space is too large for bounded TLC to enumerate exhaustively.

The triggering candidate, why the L1 bounded model cannot establish it, and the decision to open the lane must be recorded
in the tracking issue or PR before any Lean 4 lane is opened. If no candidate triggers L2 during the Wave 4 evaluation,
record that negative decision in this document and keep the lane closed.

**Zero `sorry` and zero custom axioms.** Every accepted Lean 4 specification must contain zero `sorry` and zero custom
`axiom` declarations. A proof that relies on either is not accepted as L2 evidence, and a future lane must fail on either
construct. A specification counts as covered only when the proof compiles cleanly under the pinned kernel and introduces no
custom axiom.

**Compiled differential oracle.** The verified kernel must ship a compiled differential oracle that runs the verified
kernel and the production implementation on the same generated inputs and compares their outputs. Any mismatch fails the
lane and yields a minimized regression case. The oracle compares against the production implementation, never a
reimplementation of it, and generated inputs are reproducible from a recorded seed.

**Strict five-platform build isolation.** Lean 4 sources, proofs, generated oracle binaries and the Lean toolchain never
enter the five-platform normal builds (server, web, Apple, Android, HarmonyOS), never become a requirement for ordinary PR
checks or developer-machine setup, and never add or modify `.github/workflows/*`. The existing hosted
`.github/workflows/upgrade-formal.yml` lane and the local `scripts/ci/verify_dual_track.sh` lanes stay independent and
unchanged. An L2 lane stays local opt-in, runs only when its own paths change or a maintainer invokes it, and never
replaces the existing upgrade formal lane or the local `permconfirm` lane.

## 4. Rules shared by both tracks

- **Zero new hosted CI.** This change adds or modifies no `.github/workflows/*` file. Existing hosted workflows
  (`pr-fast-guards.yml`, `ui-governance.yml` and `upgrade-formal.yml`) stay as they are. Heavy lanes run locally on
  the exact PR HEAD, through the existing `scripts/ci/merge_verify.py` pre-merge tree, or through post-merge
  `main-verify-fix-loop` with configured `extra_lanes`.
- **Three verification targets are never conflated.** A pass on the temporary pre-merge merge tree or on merged
  `main` is never evidence for the original PR HEAD. Record each passed SHA with the target and the commands that
  actually verified it. A dirty worktree is never labeled `exact-pr-head`.
- **Native runners only.** Reuse Go `rapid` property tests, Go `*_bench_test.go` benchmarks, existing Rust fixture
  and bounded-generator tests, Playwright plus `web-telemetry`, Apple `PerfTestCase`, Android Robolectric and Rust
  core harnesses, and the HarmonyOS host lane. Do not add a third-party test framework.
- **Zero committed image baselines.** UI review evidence (light and dark, before and after) goes in the PR body or a
  comment, never in the repository (`docs/operations/collaboration.md`, "Screenshots in PRs"; checked by
  `scripts/test/test_no_committed_screenshots.py`).
- **Ratchet baselines only go down.** Never raise an existing baseline or narrow `UI_GUARDS`; the changed-ratchet
  check enforces this on the merged result of the change.
- **Server-first truth.** Shared product truth stays on the server; clients assert their presentation of it rather
  than deriving a second copy of it.

## 5. UX invariant evidence matrix (Track B)

Severity and wording follow `docs/review/ux-invariants.md`.

| Invariant | Verified executable evidence | Local command | Gap pointers |
| --- | --- | --- | --- |
| `U1` [P0] What you see is what you approve: preview revision equals applied revision; stale, missing, unknown or mismatched revisions fail closed; one decision is recorded once | `server/internal/assistant/task/permconfirm/permconfirm_test.go`, `server/internal/assistant/task/permconfirm/owner_confirm_test.go`, `server/internal/assistant/task/permconfirm/owner_confirm_ceiling_test.go`, `server/internal/assistant/task/permconfirm/p0d1_permconfirm_test.go`, `server/internal/assistant/task/permconfirm/continuation_test.go`, `server/internal/assistant/task/permconfirm/shared_offer_test.go`, `server/internal/assistant/task/permconfirm/rules_test.go`, `server/internal/assistant/task/permconfirm/full_access_test.go`, `server/internal/assistant/task/permconfirm/decision_rapid_test.go`, `server/internal/assistant/task/permconfirm/permconfirm_trace_test.go`, `server/internal/assistant/rolepipeline/plan_permission_test.go`, `server/internal/assistant/rolepipeline/plan_permission_rapid_test.go`, `server/internal/assistantwire/plan_permissions_gen_test.go`, `spec/fixtures/plan-permissions/reviews.json`, `schema/wire/plan-permissions.schema.json`, `spec/formal/permconfirm/PermConfirmU1.tla`, `web/src/views/assistant/PlanPermissionPreview.test.tsx`, `web/src/views/assistant/PlanPermission.test.tsx`, `web/src/views/assistant/PlanRemember.test.tsx`, `apple/PersonaUITests/PlanOwnerConfirmUITests.swift`, `harmony/entry/src/ohosTest/ets/test/PlanOwnerConfirmE2E.test.ets`, `android/core/hub/src/test/kotlin/persona/core/hub/HttpTasksApiPlanPermissionTest.kt` | `go -C server test -count=1 ./internal/assistant/task/permconfirm ./internal/assistant/rolepipeline ./internal/assistantwire`; `cd web && node_modules/.bin/vitest run src/views/assistant/PlanPermissionPreview.test.tsx`; `bash scripts/ci/verify_dual_track.sh --go-rapid --formal-permconfirm`; `bash scripts/ci/verify_formal_permconfirm.sh` | `B2` (no dedicated Playwright U1 spec yet); `A4` bounded pilot landed (#40754), broader D2 coverage planned; `B3`, `B4` |
| `U2` [P0] Native approval cards and terminal screen cards are mutually exclusive; a settled card never resurrects | `web/src/lib/store-ended-cards.test.ts`, `web/src/lib/approval-mirror.test.tsx`, `web/src/lib/approval-wait.test.ts`, `server/internal/assistant/approval_staleness_waiting_test.go`, `server/internal/assistant/task/permconfirm/decision_rapid_test.go`, `apple/PersonaUITests/AssistantApprovalCardTests.swift`, `harmony/entry/src/ohosTest/ets/test/ApprovalsDecisionsE2E.test.ets`, `spec/fixtures/approval/README.md`, `spec/fixtures/approval/unified.json`, `spec/fixtures/approval/ios_current.json` | `cd web && node_modules/.bin/vitest run src/lib/store-ended-cards.test.ts src/lib/approval-mirror.test.tsx src/lib/approval-wait.test.ts`; `go -C server test -count=1 ./internal/assistant -run TestPreparedApproval`; `bash scripts/ci/verify_dual_track.sh --go-rapid` | `B2` (no dedicated Playwright U2 mutual-exclusion spec yet); `B3`, `B4` |
| `U3` [P0] Owner-visible text, refusals and supervision markers: owner reply round stays visible, refusal is never an owner bubble, `Interrupted` is not reported as `Handled`, internal markers never leak | `web/src/lib/turns.supervision.test.ts`, `web/src/lib/supervision.test.ts`, `web/src/views/chat/BackgroundFoldGroup.test.tsx`, `web/src/lib/main-chat-fold.test.ts`, `web/src/lib/turns.withdrawn.test.ts`, `web/src/lib/turns.background.test.ts`, `web/src/lib/state-labels.test.ts`, `server/internal/assistant/supervise_cardless_test.go`, `server/internal/transcript/branch_round_test.go`, `apple/PersonaUITests/SupervisionRoundUITests.swift`, `apple/PersonaUITests/AppleTurnFoldingTests.swift` | `cd web && node_modules/.bin/vitest run src/lib/turns.supervision.test.ts src/lib/supervision.test.ts src/views/chat/BackgroundFoldGroup.test.tsx src/lib/main-chat-fold.test.ts src/lib/turns.withdrawn.test.ts src/lib/turns.background.test.ts src/lib/state-labels.test.ts`; `go -C server test -count=1 ./internal/assistant ./internal/transcript` | `B2` (no dedicated Playwright U3 spec yet); `B3`, `B4` |
| `U4` [P1] History scroll, send and undo: reading history never jumps the viewport, scrolling up never steals control, optimistic sends reconcile 1:1, reversible archive shows consistent Undo | `web/e2e/ui/web-vitals-budget.spec.ts`, `web/e2e/ui/chat-scroll-stability.spec.ts`, `web/e2e/ui/chat-virtual-scroll.spec.ts`, `web/e2e/ui/queue-send-now.spec.ts`, `web/e2e/ui/stopped-task-report.spec.ts`, `web/e2e/ui/inbox-handoff.spec.ts`, `web/src/lib/chat-scroll-fsm.test.ts`, `web/src/lib/message-send.test.ts`, `web/src/lib/agent-archives.test.ts`, `apple/PersonaUITests/AssistantArchiveTests.swift` | `cd web && node_modules/.bin/vitest run src/lib/chat-scroll-fsm.test.ts src/lib/message-send.test.ts src/lib/agent-archives.test.ts`; `cd web && npm run test:e2e -- e2e/ui/web-vitals-budget.spec.ts e2e/ui/chat-scroll-stability.spec.ts e2e/ui/chat-virtual-scroll.spec.ts e2e/ui/queue-send-now.spec.ts e2e/ui/stopped-task-report.spec.ts` | `B1` spec landed (#40753) with scroll-stability and reading-anchor checks; `B2` (no dedicated Playwright spec for optimistic-send reconciliation and archive Undo parity yet); `B3`, `B4` |
| `U5` [P1] Streaming Markdown and cards: single tildes stay literal, an unclosed code fence degrades safely, card evaluation is bounded and falls back on failure | `spec/fixtures/markdown/README.md`, `spec/fixtures/markdown/strikethrough.json`, `web/src/ui/remark-gfm-parse.test.tsx`, `server/internal/textfmt/gfm_test.go`, `android/core/designsystem/src/test/kotlin/persona/core/designsystem/PersonaMarkdownFlavourTest.kt`, `apple/Packages/PersonaKit/Tests/PersonaKitTests/SingleTildeEscapeTests.swift`, `harmony/tests/markdown.test.mjs`, `spec/fixtures/stream-chunks/README.md`, `spec/fixtures/stream-chunks/split.json`, `native/app-core/crates/persona-core/tests/stream_chunks_projection.rs`, `apple/Packages/PersonaKit/Tests/PersonaKitTests/StreamChunksTests.swift`, `web/src/ui/Markdown.stream-end.test.tsx`, `web/src/ui/AssistantCard.test.tsx`, `web/src/ui/HtmlCard.test.tsx`, `android/feature/chat/src/test/kotlin/persona/feature/chat/ChatMarkdownStreamTest.kt`, `android/feature/chat/src/test/kotlin/persona/feature/chat/MarkdownPrewarmTest.kt` | `cd web && node_modules/.bin/vitest run src/ui/remark-gfm-parse.test.tsx src/ui/Markdown.stream-end.test.tsx src/ui/AssistantCard.test.tsx src/ui/HtmlCard.test.tsx`; `go -C server test -count=1 ./internal/textfmt`; `cargo test --locked --manifest-path native/app-core/Cargo.toml -p persona-core --test stream_chunks_projection` | `B2` (card bounded-evaluation fallback lacks a dedicated Playwright/web spec); `B3`, `B4` |
| `U6` [P1] Core UI governance: classify optional Core entries, verify unified placement and default-hidden behavior, never weaken a slot, budget, exemption or guard | `docs/architecture/core-ui-governance.md`, `spec/ui-governance/slots.json`, `spec/ui-governance/page-exemptions.json`, `spec/ui-governance/parent-gates.json`, `spec/ui-governance/region-budgets.json`, `scripts/ci/ui_governance/integrity.py`, `scripts/ci/ui_placement_ratchet.py`, `scripts/ci/changed_ratchets.py`, `scripts/test/test_ui_governance_slots.py`, `scripts/test/test_ui_page_exemptions.py`, `scripts/ci/test_ui_governance_registry.py`, `scripts/ci/test_ui_placement_ratchet.py`, `scripts/ci/test_ui_binding_anchors.py`, `scripts/ci/test_ui_android_hosts.py`, `scripts/ci/test_ui_atomic_rules.py` | `python3 scripts/ci/changed_ratchets.py --base origin/main --head HEAD --ui-only`; `python3 scripts/ci/ui_placement_ratchet.py --base origin/main`; `python3 scripts/test/test_ui_governance_slots.py`; `python3 scripts/test/test_ui_page_exemptions.py` | `B2` (governance is manifest and ratchet based, not a single Playwright spec); `B4` (desktop and browser-extension alignment) |
| `R4` [P1] Main-thread work is bounded and does not grow with chat size, history length or list size | `web/e2e/ui/web-vitals-budget.spec.ts`, `web/src/lib/web-telemetry.ts`, `web/src/lib/web-telemetry.test.ts`, `native/app-core/README.md`, `docs/apple/performance.md`, `apple/PersonaUITests/PerfTestCase.swift`, `web/e2e/agents-performance.mjs`, `web/e2e/ui/interaction-motion.spec.ts`, `android/core/rustcore/src/test/kotlin/persona/core/rustcore/RustCoreBoundaryCostTest.kt`, `android/core/rustcore-android/src/androidTest/kotlin/persona/core/rustcore/RustCoreDeviceBenchmark.kt`, `harmony/entry/src/ohosTest/ets/test/PerformanceAndLeaks.test.ets`, `scripts/ci/harmony-host.sh`, `scripts/ci/apple.sh` | `cd web && npm run test:e2e -- e2e/ui/web-vitals-budget.spec.ts e2e/ui/interaction-motion.spec.ts`; `bash scripts/ci/verify_dual_track.sh --web-vitals`; `node web/e2e/agents-performance.mjs <output-directory>`; `bash scripts/ci/harmony-host.sh`; `bash scripts/ci/apple.sh ios`; `cd android && ./gradlew :core:rustcore:testDebugUnitTest --tests persona.core.rustcore.RustCoreBoundaryCostTest` | `B1` spec landed (#40753); record clean-`main` baseline numbers in performance-sensitive PRs; `B2`; `B3`; `B4` |
| `R5` [P1] Web CLS, INP and client budgets hold, with before-and-after measurements for performance-sensitive UI changes | `web/e2e/ui/web-vitals-budget.spec.ts`, `web/src/lib/web-telemetry.ts`, `web/src/lib/web-telemetry.test.ts`, `web/src/startup-preload.ts`, `web/src/startup-preload.test.ts`, `web/vite.config.ts`, `web/e2e/ui/reply-translation.spec.ts`, `web/e2e/ui/interaction-motion.spec.ts`, `scripts/ci/changed_ratchets.py`, `scripts/ci/ui_placement_ratchet.py`, `docs/apple/performance.md`, `docs/operations/testing.md` | `cd web && npm run test:e2e -- e2e/ui/web-vitals-budget.spec.ts`; `cd web && node_modules/.bin/vitest run src/lib/web-telemetry.test.ts src/startup-preload.test.ts`; `python3 scripts/ci/changed_ratchets.py --base origin/main --head HEAD --ui-only`; `python3 scripts/ci/ui_placement_ratchet.py --base origin/main` | `B1` spec landed (#40753), covering CLS, INP, long frames and full motion without committed baselines; `B2`; `B4` |

Implementation note for `U4`: no `spec/fixtures/` entry pins scroll state; the deterministic scroll state machine is
`web/src/lib/chat-scroll-fsm.ts`, covered by `web/src/lib/chat-scroll-fsm.test.ts`, and the real-layout checks are
the Playwright specs listed above.

## 6. Core Track A evidence matrix

| Scope | Verified executable evidence | Local command | Gap pointers |
| --- | --- | --- | --- |
| Shared Rust core `native/app-core` (continuity, sync, transport, wire envelope, stream repair) | `native/app-core/README.md`, `native/app-core/REVIEW.md`, `native/app-core/crates/persona-core/tests/continuity_sync_properties.rs`, `native/app-core/crates/persona-core/tests/wire_snapshot_properties.rs`, `native/app-core/crates/persona-core/tests/continuity_fixtures.rs`, `native/app-core/crates/persona-core/tests/sync_driver.rs`, `native/app-core/crates/persona-core/tests/transport_envelope_production.rs`, `native/app-core/crates/persona-core/tests/transport_fixtures.rs`, `native/app-core/crates/persona-core/tests/stream_chunks_projection.rs`, `spec/fixtures/continuity/README.md`, `spec/fixtures/sync/README.md`, `spec/fixtures/sync-driver/README.md`, `spec/fixtures/wire/README.md`, `spec/fixtures/wire-envelope/README.md`, `android/core/rustcore/src/test/kotlin/persona/core/rustcore/RustCoreBoundaryCostTest.kt`, `android/core/rustcore-android/src/androidTest/kotlin/persona/core/rustcore/RustCoreDeviceBenchmark.kt`, `scripts/test/core_paths.py`, `scripts/ci/core.sh` | `cargo test --locked --manifest-path native/app-core/Cargo.toml -p persona-core --test continuity_sync_properties --test wire_snapshot_properties --test sync_driver --test continuity_fixtures --test stream_chunks_projection --test transport_envelope_production --test transport_fixtures`; `bash scripts/ci/verify_dual_track.sh --rust`; `bash scripts/ci/core.sh` (full Rust lane) | `A2a` (#40749) and `A2` (#40762) landed, so Rust test files under `native/app-core` are test-only and bounded seeded continuity, sync and restore properties exist; `A4` formal pilot covers `permconfirm` first; `D1` expansion and `C3` minimized-counterexample pipeline planned |
| Permission confirmation `server/internal/assistant/task/permconfirm` | `server/internal/assistant/task/permconfirm/permconfirm_test.go`, `server/internal/assistant/task/permconfirm/decision_rapid_test.go`, `server/internal/assistant/task/permconfirm/hotpath_bench_test.go`, `server/internal/assistant/task/permconfirm/permconfirm_trace_test.go`, `server/internal/assistant/task/permconfirm/owner_confirm_test.go`, `server/internal/assistant/task/permconfirm/owner_confirm_ceiling_test.go`, `server/internal/assistant/task/permconfirm/p0d1_permconfirm_test.go`, `server/internal/assistant/task/permconfirm/continuation_test.go`, `server/internal/assistant/task/permconfirm/shared_offer_test.go`, `server/internal/assistant/task/permconfirm/rules_test.go`, `server/internal/assistant/task/permconfirm/full_access_test.go`, `server/internal/assistant/task/permconfirm/context.go`, `server/internal/assistant/task/permconfirm/owner_confirm.go`, `server/internal/assistantwire/plan_permissions_gen_test.go`, `spec/fixtures/plan-permissions/reviews.json`, `schema/wire/plan-permissions.schema.json`, `spec/formal/permconfirm/PermConfirmU1.tla`, `spec/formal/permconfirm/README.md`, `scripts/ci/verify_formal_permconfirm.sh` | `go -C server test -count=1 ./internal/assistant/task/permconfirm ./internal/assistantwire`; `bash scripts/ci/verify_dual_track.sh --go-rapid --go-bench --formal-permconfirm`; `bash scripts/ci/verify_formal_permconfirm.sh --tamper-selftest` | `A1` (#40751), `A3` (#40752) and the bounded `A4` pilot (#40754) landed; remaining `C1`/`C2` shared harness and `D2` broader coverage are planned; `A5` core fixes only if a defect is exposed |
| Role pipeline `server/internal/assistant/rolepipeline` | `server/internal/assistant/rolepipeline/rolepipeline_test.go`, `server/internal/assistant/rolepipeline/transition_rapid_test.go`, `server/internal/assistant/rolepipeline/hotpath_bench_test.go`, `server/internal/assistant/rolepipeline/delivery_test.go`, `server/internal/assistant/rolepipeline/dispatch_conflict_test.go`, `server/internal/assistant/rolepipeline/effective_test.go`, `server/internal/assistant/rolepipeline/manager_handoff_test.go`, `server/internal/assistant/rolepipeline/manager_test.go`, `server/internal/assistant/rolepipeline/parallel_round_test.go`, `server/internal/assistant/rolepipeline/parallel_test.go`, `server/internal/assistant/rolepipeline/personal_test.go`, `server/internal/assistant/rolepipeline/plan_permission_test.go`, `server/internal/assistant/rolepipeline/plan_permission_rapid_test.go`, `server/internal/assistant/rolepipeline/prompt_test.go`, `server/internal/assistant/rolepipeline/review_plan_test.go`, `server/internal/assistant/rolepipeline/rules_test.go` | `go -C server test -count=1 ./internal/assistant/rolepipeline`; `BENCHTIME=1x bash scripts/ci/verify_dual_track.sh --go-rapid --go-bench` | `A1` (#40751) and `A3` (#40752) landed; `A4` pilot covers `permconfirm`; `C1`/`C2` shared harness and `D2` broader coverage planned |
| Extension manager `server/internal/extmgr` | `server/internal/extmgr/lifecycle_rapid_test.go`, `server/internal/extmgr/hotpath_bench_test.go`, `server/internal/extmgr/extension_autohandoff_rapid_test.go`, `server/internal/extmgr/session_c5e_room_test.go`, `server/internal/extmgr/channels_market_bench_test.go`, `server/internal/extmgr/extension_metrics_log_test.go`, `server/internal/extmgr/extension_storage_test.go`, `server/internal/extmgr/ui_page_render_test.go`, `server/internal/extmgr/ui_page_fit_test.go`, `server/internal/extmgr/AGENTS.md`, `server/internal/extmgr/CLAUDE.md` | `bash scripts/ci/verify_dual_track.sh --go-rapid`; `BENCHTIME=1x bash scripts/ci/verify_dual_track.sh --go-bench`; `go -C server test -count=1 ./internal/extmgr` | `A1` (#40751) and `A3` (#40752) landed; exact-head before-and-after numbers are still required in each performance-sensitive PR; `A4` pilot covers `permconfirm`; `D3` planned |
| Session list `server/internal/sessionlist` | `server/internal/sessionlist/row_machine_rapid_test.go`, `server/internal/sessionlist/benchmark_test.go`, `server/internal/sessionlist/scale_bench_test.go`, `server/internal/sessionlist/index_test.go`, `server/internal/sessionlist/list_shape_test.go`, `server/internal/sessionlist/row_machine_test.go`, `server/internal/sessionlist/row_rules_test.go`, `server/internal/sessionlist/counts_test.go`, `server/internal/sessionlist/search_test.go`, `server/internal/sessionlist/changed_test.go`, `server/internal/sessionlist/concurrent_recovery_test.go`, `server/internal/sessionlist/size_test.go` | `go -C server test -count=1 ./internal/sessionlist`; `BENCHTIME=1x bash scripts/ci/verify_dual_track.sh --go-rapid --go-bench` | `A1` (#40751) landed; benchmarks exist and exact-head before-and-after numbers are required in each PR that touches them; `D3` planned |
| Shared fixture contracts under `spec/fixtures/` | `spec/README.md`, `spec/fixtures/continuity/README.md`, `spec/fixtures/sync/README.md`, `spec/fixtures/sync-driver/README.md`, `spec/fixtures/wire/README.md`, `spec/fixtures/wire-envelope/README.md`, `spec/fixtures/markdown/README.md`, `spec/fixtures/stream-chunks/README.md`, `spec/fixtures/plan-permissions/reviews.json`, `spec/fixtures/approval/README.md` | `cd web && node_modules/.bin/vitest run src/ui/remark-gfm-parse.test.tsx`; `go -C server test -count=1 ./internal/textfmt ./internal/assistantwire`; `cargo test --locked --manifest-path native/app-core/Cargo.toml -p persona-core --test continuity_fixtures --test sync_driver --test stream_chunks_projection` | `A1` and `A2` landed; new bounded property tests must still add minimized counterexamples under `spec/fixtures/` with the domain README updated; `C3` pipeline and `A4` pilot landed for `permconfirm` |
| Permission confirmation formal pilot `spec/formal/permconfirm/` | `spec/formal/permconfirm/README.md`, `spec/formal/permconfirm/PermConfirmU1.tla`, `spec/formal/permconfirm/cfg/normal.cfg`, `spec/formal/permconfirm/cfg/fault.cfg`, `spec/formal/permconfirm/cfg/deadlock.cfg`, `spec/formal/permconfirm/cfg/graph.cfg`, `spec/formal/permconfirm/cfg/ablate_rev.cfg`, `spec/formal/permconfirm/tools/anchor_check.py`, `spec/formal/permconfirm/tools/anchors.tsv`, `spec/formal/permconfirm/tools/graph_check.py`, `spec/formal/permconfirm/tools/mutant_matrix.py`, `spec/formal/permconfirm/tools/trace_validate.py`, `scripts/ci/verify_formal_permconfirm.sh`, `server/internal/assistant/task/permconfirm/permconfirm_trace_test.go` | `bash scripts/ci/verify_dual_track.sh --formal-permconfirm`; `bash scripts/ci/verify_formal_permconfirm.sh --tamper-selftest` | `A4` landed (#40754) as a bounded local opt-in pilot; `C1`/`C2` shared harness and `D2` broader coverage beyond the anchored U1 guards planned; Lean 4 stays deferred (section 3) |
| Existing TLA+ precedent: controlled upgrade cutover `server/internal/upgrade/spec/` | `server/internal/upgrade/spec/README.md`, `server/internal/upgrade/spec/UnifiedCutover.tla`, `server/internal/upgrade/spec/cfg/normal.cfg`, `server/internal/upgrade/spec/cfg/crash.cfg`, `server/internal/upgrade/spec/cfg/deadlock.cfg`, `server/internal/upgrade/spec/tools/run_suite.sh`, `server/internal/upgrade/spec/traces/hub_ref_hub0_dump0_assert0_edge0.jsonl`, `scripts/ci/upgrade_formal.sh`, `.github/workflows/upgrade-formal.yml` | `bash scripts/ci/upgrade_formal.sh` (also called by `bash scripts/ci/verify_dual_track.sh --formal-existing`, and `--changed` now mirrors every path trigger of `.github/workflows/upgrade-formal.yml`) | `A4` reuse pattern is now exercised by the `permconfirm` pilot; the existing hosted workflow stays independent and unchanged |
| Existing TLA+ precedent: AGY turn reconciliation `server/internal/node/agentexec/agy/turnfsm/tla/` | `server/internal/node/agentexec/agy/turnfsm/tla/README.md`, `server/internal/node/agentexec/agy/turnfsm/tla/AgyTurnRecon.tla`, `server/internal/node/agentexec/agy/turnfsm/tla/cfg/normal.cfg`, `server/internal/node/agentexec/agy/turnfsm/tla/cfg/crash.cfg`, `server/internal/node/agentexec/agy/turnfsm/tla/cfg/deadlock.cfg`, `scripts/ci/agy_trace_check.py`, `scripts/ci/agy_trace_gate.sh` | `bash scripts/ci/verify_dual_track.sh --formal-existing` (edges, `TestTraceExport` trace validation and TLC `normal`, `crash`, `deadlock`) | `A4` reuse pattern is now exercised by the `permconfirm` pilot; TLC needs a local `tla2tools.jar` |
| Existing TLA+ precedent: composer hold `apple/verify/composer-hold/` | `apple/verify/composer-hold/README.md`, `apple/verify/composer-hold/ComposerHold.tla`, `apple/verify/composer-hold/expect.txt`, `apple/verify/composer-hold/run.sh`, `apple/verify/composer-hold/trace.py`, `apple/verify/composer-hold/r1_current_one_touch.cfg`, `apple/verify/composer-hold/r2_stop_keeps_start_send.cfg`, `apple/verify/composer-hold/r3_current_two_touches_toast.cfg`, `apple/verify/composer-hold/r4_current_send_settled.cfg`, `apple/verify/composer-hold/r5_current_three_touches_mic.cfg`, `apple/verify/composer-hold/r6_no_takeover_two_touches_toast.cfg` | `bash apple/verify/composer-hold/run.sh` (needs TLA+ tools 1.7.4 via `TLA2TOOLS` or `--fetch`; also called by `bash scripts/ci/verify_dual_track.sh --formal-existing`) | `A4` expected-pass and expected-fail configs are the pattern for future pilots; Lean 4 stays deferred (section 3) |

Notes on the Core matrix:

- The `A4` bounded TLA+ pilot and Go JSONL trace refinement for `permconfirm` landed under `spec/formal/permconfirm/`
  with `scripts/ci/verify_formal_permconfirm.sh` (#40754). It runs four anti-vacuity gates, an eight-mutant kill matrix
  and a tamper self-test, stays local opt-in, adds no hosted CI and never edits `.github/workflows/*`. Lean 4 remains
  deferred under section 3; no Lean 4 files or toolchain are added.
- The `A2` classification question is settled: #40749 extended `is_test_only` in `scripts/test/core_paths.py` (with
  `schema/core-paths.txt` and `CONTRIBUTING.md`) so pure Rust test files under `native/app-core` are test-only, and
  #40762 added the bounded seeded continuity, sync and restore property tests in
  `native/app-core/crates/persona-core/tests/continuity_sync_properties.rs`.
- `scripts/ci/merge_verify.py` selects Go modules (`is_go_candidate`) and `web/` non-Markdown paths (`is_web_path`)
  only, and prints `merge verify: the PR changes no Go or web files; skipped` when neither is touched. A pure Rust
  change under `native/app-core` is therefore never verified by the pre-merge gate; run `--rust` on the exact PR
  HEAD and record its output there.

## 7. Three verification targets and PR evidence template

| Target | What runs it | What verifies | What it is not evidence for |
| --- | --- | --- | --- |
| Author local checks on the exact PR HEAD | The author on the PR branch before requesting merge: `git rev-parse HEAD` and `bash scripts/ci/verify_dual_track.sh` lanes on a clean worktree (default `--target exact-pr-head`); `--target working-tree` records a dirty-tree digest separately | The exact commit SHA printed by the runner, per lane (docs, Go rapid, Go benchmarks, Rust core, web vitals, existing formal lanes, permconfirm formal) | The temporary pre-merge merge tree or the merged `main` commit; a dirty working-tree run is never evidence for `exact-pr-head` |
| Pre-merge merge tree (`scripts/ci/merge_verify.py`) | `scripts/hooks/merge-pr.sh` runs `scripts/ci/merge_verify.py --base <base> --head <head>` under the merge lock against a detached temporary worktree of the latest base merged with the PR head | Conflict-free merge, Go build/vet/test-compile and selected tests for touched and dependent modules, Web typecheck/build on the temporary merge tree | The original PR HEAD SHA (it is a different tree) and any `main` commit after merge; it skips pure Rust changes |
| Post-merge `main` (`main-verify-fix-loop`) | `scripts/operations/main_watch.py` with lanes in `scripts/operations/main_watch_verify.py` on the merged `main` SHA | Persona profile lanes (`go -C server build ./...`, `go -C server vet ./...`, `scripts/ci/guards.sh`, `scripts/ci/scripts.sh`) plus configured `extra_lanes` (`server`, `web`, `android`, `apple`, `macos`, `core`, `runtimes`) | The original PR HEAD SHA or the pre-merge merge tree; a missing platform or tool is not a pass |

Zero new hosted CI is part of this contract: do not add or modify `.github/workflows/*` for these lanes. The
existing hosted fast guards and the path-gated upgrade formal workflow stay unchanged.

`--target exact-pr-head` (default) fails closed with exit 1 when `git status --porcelain` is non-empty; commit or stash
the changes, or run `--target working-tree`, which records `target=working-tree` plus a deterministic tree digest and
never reports `exact-pr-head`.

Copy this template into the PR body and fill in only the targets that actually ran. A skipped or unavailable lane
is written as skipped or unverified, never as passed.

```markdown
## Dual-track verification

### Target 1: exact PR HEAD (author local checks)
- SHA (`git rev-parse HEAD`): <PR_HEAD_SHA>
- Target: <exact-pr-head | working-tree>
- Tree digest (`--target working-tree` only): <TREE_DIGEST>
- Lanes: <selected lanes, e.g. --all-fast --rust>
- Command output summary:
  - <SUMMARY lane=... target=... sha=... [tree=...] status=PASS|FAIL>
- Not evidence for: the pre-merge merge tree or the merged main SHA.

### Target 2: pre-merge merge tree (merge_verify.py)
- Base SHA: <BASE_SHA>
- PR head SHA: <PR_HEAD_SHA>
- Merge tree verified by: `scripts/hooks/merge-pr.sh` -> `scripts/ci/merge_verify.py --base <base> --head <head>`
- Result: <passed | failed | skipped: merge verify: the PR changes no Go or web files; skipped>
- If skipped or the change is pure Rust: the Rust checks are recorded under Target 1 with `--rust`; this skip is not a pass.
- Not evidence for: the original PR HEAD SHA.

### Target 3: post-merge main (main-verify-fix-loop)
- Merged main SHA: <MERGED_MAIN_SHA>
- Profile: persona
- extra_lanes: <none | server, web, android, apple, macos, core, runtimes>
- Command output summary: <lane names, exact SHA, pass or fail per lane; missing platform is unverified>
- Not evidence for: the original PR HEAD SHA or the pre-merge merge tree.
```

## 8. Local runner `scripts/ci/verify_dual_track.sh`

The runner is bash 3.2 compatible on macOS and Linux, uses `set -euo pipefail`, prints the exact
`git rev-parse HEAD` and the target at the start (`exact-pr-head` by default, or `working-tree` with a tree digest),
prints one summary line per lane plus a `tree-integrity` line at the end, fails when a lane fails, when
`--target exact-pr-head` sees a dirty worktree, when `BASE_REF` cannot be resolved for `--changed`, or when the tree
digest changes during the run, and never edits tracked files or workflows. It invokes only existing local tools and
repository scripts. Its regression test is `scripts/test/test_verify_dual_track.py`.

| Option | Lanes and commands |
| --- | --- |
| `--help` | Usage, targets, environment variables and exit codes |
| `--target exact-pr-head` | Default. Refuses staged, unstaged or untracked changes (`git status --porcelain` must be empty) with exit 1 and a hint to commit or stash or pass `--target working-tree` |
| `--target working-tree` | Allows a dirty worktree, records `target=working-tree sha=<HEAD> tree=<digest>`, and fails with `SUMMARY lane=tree-integrity ... status=FAIL` if the digest changes mid-run (including edits to an already-dirty file) |
| `--docs` | `scripts/test/test_doc_paths.py`, `scripts/test/test_doc_sections.py`, `scripts/test/test_doc_wire.py`, `scripts/test/test_doc_go_paths.py`, `scripts/hooks/sync_review_ux.py --check` |
| `--go-rapid` | `go -C server test` with `-run '^TestRapid'` on `permconfirm`, `rolepipeline`, `extmgr` and `sessionlist`; all four packages now carry `^TestRapid` property tests from A1 (#40751) |
| `--go-bench` | `go -C server test` benchmarks for `permconfirm`, `rolepipeline`, `extmgr` and `sessionlist`, covering the A3 benchmarks (#40752) and existing sessionlist/extmgr benchmarks; `BENCHTIME` defaults to `1x` for a fast smoke run and can be raised for recorded numbers |
| `--rust` | `cargo test --locked --manifest-path native/app-core/Cargo.toml -p persona-core` on the existing fixture and property test targets; the full lane remains `scripts/ci/core.sh` |
| `--web-vitals` | Local vitest for `web/src/lib/web-telemetry.test.ts` and `web/src/startup-preload.test.ts`; the Playwright budget spec is `web/e2e/ui/web-vitals-budget.spec.ts` |
| `--formal-existing` | `scripts/ci/upgrade_formal.sh`; `scripts/ci/agy_trace_check.py edges`; `TestTraceExport` plus `scripts/ci/agy_trace_check.py trace`; TLC `normal`, `crash`, `deadlock` for `AgyTurnRecon.tla`; `apple/verify/composer-hold/run.sh` |
| `--formal-permconfirm` | `bash scripts/ci/verify_formal_permconfirm.sh`: bounded `PermConfirmU1.tla` TLC base gates, reachability and graph probes, ablation, mutant matrix, real Go trace export and refinement, and tamper self-test; local opt-in, needs Java and a pinned `tla2tools.jar` |
| `--all-fast` | `--docs`, `--go-rapid` and `--web-vitals` |
| `--changed` | Selects the matching lanes for paths changed against `BASE_REF` (default `origin/main`) plus staged, unstaged and untracked working tree changes, without replacing explicit lane options. Fails closed with exit 1 and instructions to set `BASE_REF=<ref>` when the base ref cannot be resolved. Formal selection covers every path trigger of `.github/workflows/upgrade-formal.yml` (`server/internal/upgrade/**`, `server/internal/update/**`, `server/internal/hub/selfupdate*.go`, `server/internal/hubcli/**`, `server/internal/managerupdate/**`, `server/go.mod`, `server/go.sum`, `scripts/ci/upgrade_formal.sh`, `.github/workflows/upgrade-formal.yml`), the `scripts/ci/agy_trace_check.py` trigger patterns (`server/internal/node/agentexec/agy/turnfsm/`, `server/internal/node/agy*.go`, `server/internal/node/steerrest/agy_stop*.go`, `integrations/antigravity/src/turn-*.ts`, `integrations/antigravity/src/work-progress.ts`, any `.tla` file) and composer-hold; `spec/formal/permconfirm/**`, `scripts/ci/verify_formal_permconfirm.sh` and `server/internal/assistant/task/permconfirm/**` select `formal-permconfirm` (the permconfirm package also selects `go-rapid` and `go-bench`); `spec/fixtures/` selects `go-rapid`, `rust` and `web-vitals`; `schema/` selects `go-rapid` and `web-vitals` |

The working-tree digest covers HEAD, NUL-delimited `git status --porcelain` (raw paths with
`core.quotePath=false`), the staged diff (`git diff --cached --binary HEAD`) and the working-tree diff (both
binary-safe, so distinct MM index blobs cannot collide), and the SHA-256 of every untracked file or symlink target,
including spaces and non-ASCII paths; identical dirty trees yield the same digest across runs, and an edit to an
already-dirty or untracked file changes it even when the porcelain status line stays the same.

Environment variables: `BENCHTIME` (benchmark duration), `BASE_REF` (base for `--changed`; must resolve or the runner
exits 1 with `BASE_REF=<ref>` instructions), `TLA_JAR` or `TLA2TOOLS_JAR` (AGY turnfsm and permconfirm TLC
`tla2tools.jar`), `SKIP_MUTANTS` (`1` skips the permconfirm mutant matrix while iterating), `TLA2TOOLS` (composer-hold
1.7.4 jar). A missing tool or jar is a lane failure with a hint, never a pass.

## 9. Keeping the mapping truthful

- When an invariant gains or loses coverage, update the matching matrix row in the same PR that changes the test,
  fixture or harness. Do not claim coverage a path does not provide.
- When a tracking issue item (`A1`-`A4`, `B1`-`B4`, `C1`-`C5`, `D1`-`D6`, `E1`-`E4`) lands, update the gap pointer for
  its rows and keep the remaining pointers explicit. As of this change, PR 0 and items A2a, A1, A3, B1, A4 and A2
  landed through #40749, #40750, #40751, #40752, #40753, #40754 and #40762; B2-B4, C1-C4, Wave 3 D1-D6 and Wave 4
  E1-E4 remain planned or in progress, and no path is claimed for them until it exists.
- Expected values are never generated from the implementation under test. Minimized counterexamples stay under
  `spec/fixtures/` with the domain README updated, according to `spec/README.md`.
- Before requesting review run the documentation checks, `python3 scripts/test/test_verify_dual_track.py`,
  `scripts/privacy_check.py --range origin/main..HEAD` and the changed-ratchet check for the branch; review
  screenshots stay in the PR.
