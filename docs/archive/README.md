# Archive: point-in-time records

Only retain records with unique measurements, unresolved acceptance boundaries, or design decisions not captured by a maintained guide.
The records below describe their stated date, not the current product. Source filenames, immutable commit references and test counts may be historical;
local documentation links are kept current so readers can reach the maintained contract. Current module guides and lessons take precedence.

Development screenshots and recordings are not stored here. Keep new verification media outside the checkout and attach it to the associated PR.
Place necessary historical text under its module directory and list it below.

| File | Contents |
| --- | --- |
| `22940-acceptance-rereview.md` | Approved delivery-change supervisor re-review workflow and verification boundaries (#22940) |
| `22417-result-first-acceptance-design.md` | Result-first acceptance card design gate, delivery-change refusal trace, and incumbent-style prototype review boundaries (#22417) |
| `operations/2026-12-10-user-copy-internal-names-28390.md` | Every Persona server, iOS and lost-tasks string reworded to drop node, personad and plugin, before and after in each language, what was kept and why, and how older wordings stay recognizable (#28390) |
| `operations/2026-12-10-web-copy-persona-server-28457.md` | Every web string on the Settings, admin and Computers pages and the entry points that stopped calling the Persona server "hub", before and after in each language, with the names used and what was kept (#28457) |
| `operations/2026-12-10-ios-copy-persona-server-28743.md` | Every iPhone, iPad and Apple Watch catalog string that stopped calling the Persona server "hub", before and after in each language, with what was kept (#28743) |
| `operations/2026-12-05-web-memory.md` | Web cache retention measurements, transcript and preview limits, recovery tests and remaining boundaries |
| `assistant/knowledge-prompt-language-6272.md` | Caller inventory, generated/source-language boundaries and compatibility verification |
| `assistant/agent-prompt-language-6268.md` | Complete Agent prompt caller/parser inventory, language and source-data boundaries, legacy compatibility and synthetic verification scope (#6268) |
| `assistant/2026-11-18-inbox-prompt-language.md` | Inbox prompt migration caller/parser inventory, bounded phases, source-language and provenance boundaries (#6271) |
| `operations/2026-11-16-web-update-review-6923.md` | Web development update: review reproductions, admission/Edge/boot recovery, owned route declarations, retained platform identity, real PostgreSQL dump/restore and recovery input validation (#6923) |
| `operations/2026-11-12-skill-zip-timeout-5581.md` | Skill ZIP import five-package 600-second timeout reproduction, exact main comparison, fixture boundaries and unresolved verification (#5478 / #5581) |
| `operations/2026-11-12-server-test-latency-5730.md` | Fixed-revision shared node fixture latency, bounded package-set comparisons, terminal accounting, verifier adoption limits and November 13 main synchronization (#5730) |
| `operations/cpu-memory-2026-11-13.md` | CPU and memory optimization measurements, equivalence checks and independent round reviews |
| `operations/2026-11-09-client-error-semantics.md` | Cross-client error classification audit, narrow legacy compatibility, recording retry boundaries and unverified native/UI gates (#1915) |
| `android/2026-11-09-inbox-completion-section-read.md` | Completion projection, assistant-section read controls and synthetic UI/API checks (#1807) |
| `android/2026-11-08-inbox-conversation-identity.md` | Grouped inbox chat-kind and sender identity loss, historical negative controls and native render checks (#1583) |
| `android/2026-11-08-android-inbox-swipe.md` | Grouped inbox swipe regression, historical cause, synthetic pointer and reconciliation checks (#1491) |
| `assistant/task-completion-6525.md` | Completion race reproductions, reconnect ordering, and historical evidence limits (#6525) |
| `apple/apple-rolling-compatibility-6192-acceptance.md` | Actual pre-rename hub interoperability, final Apple full-suite counts, inspected GUI evidence, preserved baseline failures and native-system limits (#6192 / #6277) |
| `apple/apple-extension-stream-6176.md` | Apple native extension streams: isolated-hub acceptance, atomic reduction, consent/fences and remaining GUI/unit gates (#6176) |
| `android/android-p0-acceptance.md` | Android P0 round 4 joint acceptance checklist |
| `android/android-p0-status.md` | Android v1 P0 status |
| `apple/agents-grouping-5766.md` | iPhone Agents grouping and initial long-list limits (#5766) |
| `apple/agents-list-5929-local-acceptance.md` | Bounded Agents list API: local acceptance (#5929) |
| `apple/apple-html-mac-normal-20261106.md` | Apple HTML: normal Mac matrix for the latest Coordinator (2026-11-06) |
| `apple/ios-perf-5730-final.md` | iOS 60 FPS optimization closeout and remaining performance limits (#5730) |
| `apple/live-updates.md` | Live updates must not interrupt user actions (2026-10-31) |
| `apple/ios-state-records.md` | iOS redraw work: data flow before it, root causes, staged plan, per-step push costs and the pre-#1046 follow-latest review (2026-11-04) |
| `apple/live-activity-records.md` | Live Activity: build 92 avatar investigation and battery-investigation push counts (2026-11-02) |
| `apple/mac-records.md` | Mac acceptance checklist review history and real-window roles and checklist rules (2026-11-01 to 2026-11-03, #403) |
| `apple/mac.md` | Retired native Mac app: its former frozen scope, implementation and performance records (#6770) |
| `apple/mac-design.md` | Retired native Mac design language and historical layout conventions (#6770) |
| `apple/persona-native-6152-acceptance.md` | Apple native naming migration acceptance (#6152) |
| `apple/persona-native-6152-reversible-acceptance.md` | Apple reversible native-state compatibility acceptance (#6152) |
| `assistant/assistant-rich-ui-predeployment-2026-11-06.md` | Main chat rich UI: pre-deployment acceptance |
| `assistant/assistant-records.md` | Main chat before the 2026-10-26 capability upgrade, the tests added for it, and the capability measurements and retest on the production hub (2026-10-26 to 2026-10-31) |
| `assistant/voice-plan.md` | Voice mode phase one: work breakdown, acceptance and test plan, risks and the design-review answers (2026-11-05 / 06) |
| `extensions/2026-12-imessage-provider-16271.md` | Isolated-hub Linux verification of the iMessage built-in hand-off to the signed official package (#16271) |
| `extensions/feishu-records.md` | Lark gateway topic paging: read-only review of the gateway's source (2026-10-31) |
| `extensions/plan-telegram.md` | Plan: Telegram connector (the user's own account) |
| `extensions/source-extension-migration-2026-11-07.md` | Server-rendered source extensions: migration and acceptance record |
| `integrations/codex-project-hierarchy-verification.md` | Codex project and task hierarchy verification |
| `integrations/msg-render-plan.md` | Message reading and rendering pipeline: diagnosis and rework plan |
| `integrations/msg-render-verification.md` | Real-data verification of the message pipeline lane (stages 2–4) |
| `integrations/session-verify.md` | Real-data verification of session reading and message sending (2026-10-31) |
| `integrations/terminal-records.md` | Terminal measurements: latency and frame intervals, phone control, pane streams, two full clients, CJK widths and focus-sync runs (2026-10-29 to 2026-11-05) |
| `integrations/codex-app-server-records.md` | Codex app-server first implementation: acceptance record (2026-11-02) |
| `integrations/codex-app-server-research.md` | Codex app-server: source research behind the integration, pinned upstream and Persona line references (2026-11-01 to 2026-11-07) |
| `operations/tab-switch-performance-739.md` | Persona/Agents switching CPU and request measurements, targeted fixes and the separate Mac/TestFlight acceptance boundary (#739) |
| `operations/apple-tab-switch-validation-739.md` | Original Apple 240-sample matrix, cadence/payload observations, hidden HTTP follow-up and open acceptance gates (#739 / #1159) |
| `operations/node-link-update-validation.md` | Persona Link node update acceptance (#1158) |
| `operations/persona-only-277-acceptance.md` | Persona-only naming acceptance (#277) |
| `apple/plan-chat-topbar.md` | Superseded Apple chat-header proposal and decisions; current implementation is in the iOS guide |
| `operations/plan-hub-center.md` | Historical primary-hub design and rollout plan; current contract is in the mesh guide |
| `operations/plan-hub-mesh.md` | Superseded multi-hub topology proposal; current primary/member behavior is in the mesh guide |
| `operations/rolling-upgrade-compatibility-verification.md` | Rolling-upgrade verification (#6223) |
| `operations/windows-records.md` | node on Windows: real-machine checks of Orca, herdr, install, tray, Claude outside Persona's terminals and Codex (2026-11-03 to 2026-11-07) |
| `operations/link-menu-tray.md` | Retired Mac menu bar and Windows tray implementation and migration record; current independent Link service is in `docs/operations/link.md` (#6770) |
| `operations/hub-restart-records.md` | Seamless hub restarts: measured results after #1617 and the before-change journal (2026-11-04) |
| `redesign/android.md` | Android plan |
| `redesign/flows.md` | Main feature flow diagrams |
| `redesign/hub-changes.md` | Hub change list |
| `redesign/ios-refactor.md` | iOS refactoring steps |
| `redesign/parity.md` | Feature parity matrix (existing iOS features + redesign additions) |
| `redesign/research/android-cn-roms.md` | Persona Android: research on Chinese vendor ROMs and Android-version compatibility |
| `redesign/research/android-tech.md` | Persona Android technology research notes |
| `redesign/research/bh-architecture.md` | Architecture and engineering research on a reference app (for Persona's iOS refactor and new Android version) |
| `redesign/research/bh-ui-qa.md` | Reference app design language, prototype review, and test acceptance (compared with Persona) |
| `redesign/research/hub-network-current.md` | Current hub networking audit (direct public connectivity / IPv6 priority / TLS / pairing) |
| `redesign/research/persona-features.md` | Persona iOS feature inventory (source for the Android parity matrix) |
| `redesign/research/persona-ios-arch.md` | Current Persona iOS architecture and technical debt (redesign baseline) |
| `redesign/research/persona-protocol.md` | Persona hub protocol research (for a new Android client) |
| `redesign/research/public-direct-ipv6.md` | Direct public connectivity, IPv6, TLS, and persistent-connection keepalive: research notes |
| `redesign/ux.md` | Interaction and UI specification (shared by both platforms) |
| `apple/2026-11-09-ios-idle-energy.md` | Six synthetic before/after energy-workload windows, single-flight boundaries, lifecycle regressions and preserved Instruments/device acceptance gaps (#1634 / #1633) |
| `native-rewind-5878/acceptance.md` | Native conversation rewind for Codex and Antigravity in the web app: native runtime runs, browser checks in both themes at large text, and synthetic completion latency (#5878 / #5919) |
| `worktree-mark-6644/acceptance.md` | Worktree rows in the By-repository sidebar without the bare branch glyph: web browser and Android Robolectric screenshots in both themes; iOS not captured (#6644 / #6701) |

The [historical redesign index](redesign/README.md) groups the retained interaction drafts and research.
The retained [chat-header prototype](apple/prototypes/chat-topbar.html) is a text-only historical design, not a production screen.
