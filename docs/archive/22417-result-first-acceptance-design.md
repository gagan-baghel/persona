# Result-first task acceptance: design review gate

Refs #22417.

Audience: everyday users deciding whether completed work meets their request.
This tracks the wider design investigation and the owner-selected decision-card implementation. The acceptance-layout candidates remain proposals.

## Proposed hierarchy

1. Task title and review status.
2. One plain-language result sentence.
3. Large screenshot, an instruction describing what to inspect, and fullscreen access.
4. Collapsed criteria summary with satisfied/total semantics preserved.
5. Collapsed technical details and task-scoped attachments.
6. One fixed action group: Approve, Return, Ask.

Bulk approval must first list the exact affected tasks for confirmation. Waiting copy must describe a verified impact or explicitly say that the impact is unknown.

## Current directions to compare

- C: keep one vertical card, with the result followed by larger evidence and collapsed criteria/details.
- D: use the same incumbent components; on Web only, place collapsed criteria/details beside the evidence inside the same card. Mobile keeps the same vertical hierarchy as C.

The initial generated A/B directions were rejected and withdrawn because they replaced the incumbent visual identity. The current prototypes reuse real serving component output and CSS. Review images and source measurements are delivered privately, not committed to this public repository. Screenshot content comes from the requested real task; simulated re-review states are labeled rather than presented as live facts.

The separate bulk-confirmation preview names the selected task and never submits an approval. Fullscreen and disclosures use local-only preview behavior; business actions are stubs. Those prototype-only captures did not include application changes or deployment. The selected decision-card implementation is described below; production before/after verification remains a deployment checkpoint.

## Attachment investigation and repair

The strongest explanation for the reported unrelated ZIP is that the translation task stayed in `user_check` with an open, reused Agent binding while the same session later handled a deployment-batch repair. The fallback read that session's latest turn and projected its final reply into the earlier task's products. This is a proven source/data mechanism, not a claimed end-to-end reproduction of the historical HTTP response; the original response and browser capture were unavailable.

At the investigated source, `web/src/views/assistant/TaskRows.tsx:279-281` mounted the products and `web/src/views/assistant/TaskDeliverables.tsx:39-65` requested the fallback when both file and image artifacts were not registered. `server/internal/assistant/todo_deliverables.go:44-61` bounded an open task only by `now`; `:84-103` read each open binding's latest turn without a task identity or acceptance-round anchor. `server/internal/assistant/done.go:1004-1016` explicitly requested only the latest turn, and `server/internal/assistant/task_completion.go:26-68` excluded side/peer/meeting/injected sources but did not prove that an ordinary later request belonged to this task. The separate persisted-`done` branch at `todo_deliverables.go:64-81` had the same open-ended upper bound.

Read-only database and session evidence matched that explanation: the translation task `todo_bd25dc47ddc47945` remained `user_check` with one unreleased binding to a session whose later ordinary request repaired the deployment batch; its final reply named `main-content-refresh-evidence.zip`, while the task's registered artifacts contained only a PNG. The investigation did not read the serving hub token or claim that the running build matched the inspected source.

The repair anchors both fallback branches at the latest accepted `user_check` review while the owner's Pass is pending. A later turn or persisted report cannot cross that boundary, while registered criterion artifacts and the reviewed round remain available. Regression coverage keeps the reviewed PNG/final reply and rejects a later unrelated ZIP in both branches. Removing the bound makes both new cases fail with the ZIP in `Sources`; restoring it passes. It deliberately does not filter by filename extension or claim that every reused-session attribution problem is solved outside the pending-acceptance state.

## Stop conditions and later work

Keep this PR Draft. Acceptance-layout changes still require explicit owner selection. For the selected decision-card direction, implement only the approved corrections, run focused tests and demonstrate removal of each fix makes its test fail. The designated deployment Agent owns deployment. Serving before/after screenshots and main-conversation acceptance are required before Ready. No merge or deployment is authorized in this checkpoint.

## Delivery-change refusal and supervisor re-review

Refs the additional owner request recorded on #22417. A refused Pass must not leave an unchanged card and a transient error toast. Submit a re-review request to the task's owning supervisor conversation; keep the card as returned for supervisor review, explain the changed delivery inputs, and disable Pass. Restore it only after a fresh supervisor review covers the current delivery revision. Never mark the task approved on the owner's behalf.

Source trace at `b72b125ab7f1c680f2c6fd94a06067c6dba5b189`:

- `server/internal/assistant/acceptance_reply.go:475`: owner Pass uses the latest review's verified delivery guard. Lines 482–499 restore the pending owner response after failure; only investigation finding errors explicitly trigger their own supervisor notice there.
- `server/internal/db/todo_supervision.go:277`: changed stage PR/PRs returns `ErrTodoDeliveryChanged`; line 341 compares repository-link revision. `server/internal/assistant/supervise_review_delivery.go:76` also rejects a changed completion mode.
- `server/internal/assistant/todo_accept_route.go:95`: these delivery errors become HTTP 422, code `todo_accept_delivery_changed`; the branch returns without requesting a delivery re-review.
- `server/internal/i18n/locales/zh-Hans/assistant-reports.json:235`: the existing human-facing message asks the owner to tell the supervisor.
- `web/src/lib/accept-brief.ts:50`: the 422 is rethrown rather than projected into a persistent review state. `web/src/views/assistant/Brief.tsx:150` resets to idle and shows the generic failure toast.

The response currently does not carry an old/new delivery diff. Prototypes must label example changes as illustrative; implementation must derive specific changes from authoritative old/current records, never infer them from the translated error string. Existing supervisor routing (`server/internal/assistant/supervise_leader.go:265` and `server/internal/assistant/supervise_queue.go:202`) distinguishes task supervisors and legacy routes; do not hard-code Main chat as the destination.

Prototype additions: returned-for-review and review-restored states in both current directions, mobile and Web. Request submission, confirmed delivery, and failed delivery must remain distinct. Durable pending state, deduplication for repeated Pass/reload, route failures, and current-revision review before unlocking are implementation acceptance criteria, not implemented behavior in this documentation-only PR.

## Current direction: preserve the existing Persona appearance

The owner rejected both initial directions because they replaced the incumbent visual language. Those images are withdrawn and are not approval to implement either layout.

The revised prototype uses a read-only snapshot of the actual serving Needs you list and the requested acceptance card, with its real text and stored screenshot. It reuses the exact serving CSS, font assets and rendered Button markup. Only the card's information order changes: result first, larger screenshot with inspection guidance, collapsed criteria and technical details, grouped footer actions, and the returned/re-reviewed states. No fictional conversation or replacement navigation is introduced.

Measured incumbent tokens: page `#111113`, surface `#161618`, field `#1b1b1e`, primary text `#f5f5f7`, secondary text `#a3a3ab`, link accent `#3d9aff`; card radius 14px and control radius 8px. Existing small Button is 28px high, with 12.5px type and normal weight on this card. Font stack starts with Inter and uses the existing system CJK fallbacks. These are captured values, not a new theme.

The static preview lives outside the repository and has no task API, message delivery, approval persistence or production route. Simulated re-review states are explicitly labeled; an unavailable change diff is shown as unavailable rather than invented. Desktop and mobile current-versus-proposed captures, style measurements and remaining limitations accompany the private review package. Keep this PR Draft and wait for explicit owner selection before functional implementation.

## Maintained design-system alignment

The owner identified the existing maintained design project. Its screens and all three design-system assets were read back before publishing revised review resources. The canonical source-components asset preserves a design document byte-identical to this checkout's root `DESIGN.md`; eight sampled runtime dark-theme tokens match it. The existing source component capture and relevant dark desktop/mobile reference images were inspected.

Differences are recorded in the private discrepancy ledger: project defaults are light while this card is dark; older derived palettes are not literal source tokens; generic Button weight is 500 while this card applies a normal-weight override; task-detail headings are not acceptance-tray headings; and an imported source screen's title does not accurately describe its PNG dimensions. Synthetic reference tasks are not substituted for the real task.

The native HTML source and accurate-width pixel references were added to that same maintained project. No new project, design-system asset or theme was created. Readback confirms the existing design-system contents and project theme are unchanged. Uploaded pixel references were downloaded and compared, with no changed pixels. These resources are source/PNG imports, not model-generated redraws. Private account screenshots remain in the local complete review package, with an explicit placeholder in the external component copy. This does not change the owner-selection or implementation gates.

## Blurry image evidence

Include image fidelity in the same screenshot-enlargement scope. Source trace at `a13bdd09e9`:

- `web/src/views/assistant/AcceptanceEvidence.tsx:118` uses `fileThumbURL` with no size override, a fixed `h-24` height and intrinsic aspect-ratio width. It supplies neither `srcSet` nor DPR-aware sizing. Wide screenshots can therefore enlarge a small bitmap even before the proposed larger layout.
- `web/src/lib/api.ts:581` defaults the requested longest edge to 256 pixels. `server/internal/hub/download.go:172` forwards the size to the node. `server/internal/proto/download.go:46` defines the default 256 and maximum 1024.
- `server/internal/node/thumb.go:74` applies the default and size limits; line 101 selects the image decoder. Lines 183–192 fit the longest edge and resample; lines 195–199 encode opaque images as JPEG at quality 82. Thus an opaque text screenshot loses resolution and may also gain compression artifacts.
- `web/src/views/assistant/AcceptanceEvidence.tsx:93` already opens the authenticated file panel. `web/src/views/session/files/FileView.tsx:67` obtains original image bytes, and lines 714–756 use those bytes for the image and larger viewer unless decoding requires a fallback. Preserve this path and make original-size viewing discoverable.

Private serving measurements confirm 256-pixel-wide evidence bitmaps displayed wider than 256 CSS pixels, with no `srcset`. Exact task data, screenshots and readouts stay in the private review package. Browser zoom and available card width affect the measured display width; do not present the reported approximate width as a reproduced exact measurement.

Proposed behavior for both current candidates: use the original PNG for enlarged screenshot evidence, keeping its aspect ratio and the existing authenticated viewer. If a later implementation uses size candidates instead, select against rendered CSS width multiplied by DPR and use the original beyond the thumbnail ceiling. A 1024-pixel thumbnail alone cannot cover every wide high-DPR card. Do not modify the global thumbnail encoder merely to repair this card.

Focused regression coverage after owner selection must exercise a wide text screenshot, DPR 1/2, narrow layout, failed image loading, and opening the original; removing the source-selection fix must fail its regression. Local source-swap comparisons are prototype evidence only. Actual repaired serving before/after screenshots remain a deployment checkpoint.

## Decision card readability

The owner rejected the reordered, folded-explanation decision prototype as less clear. Preserve the incumbent decision structure, order, buttons and directly visible explanation. Limit the new prototype to three corrections: remove the four-line explanation clamp, render raw source markers as readable quotations and image previews, and keep image previews sharp without upscaling while opening the original on click. Do not move choices or recommendations, add source disclosures, or fold ordinary explanations. Only exceptionally long explanations may have a trailing expansion control; the prototype's 30-line boundary is a design example, not an approved product constant.

Keep the original source contents in storage. Convert attachment transport markers, local paths, comment serialization and selected-text wrappers into ordinary quotations and media presentation. Missing media must not be substituted with another task's image. Use the original image when needed to meet displayed CSS pixels multiplied by DPR, cap display size to available source resolution, and preserve the existing authorized viewer in implementation.

Source inspection at `8cacc9df10` establishes several distinct paths, not the reported incident's final cause:

- `web/src/views/assistant/DecisionRow.tsx:262` clamps the question to five lines; lines 267 and 274 clamp background and option consequences to two. Lines 293–304 already provide a conditional expand control. `web/src/ui/use-clamped.ts:16` measures overflow with layout, font and resize/mutation observation. Do not claim this path universally lacks expansion.
- `web/src/views/assistant/Brief.tsx:194` clamps non-outcome detail to four lines and puts the full detail in a title attribute; it supplies no inline full-detail disclosure there. A tooltip does not give touch users an equivalent reading path.
- `web/src/views/assistant/TaskBrief.tsx:27` has a separate reusable disclosure pattern for its own clamped brief content. `web/src/views/assistant/TaskSourceLabel.tsx:50` names and links a source conversation; it does not itself render a raw source passage.

The original incident screenshot was permanently removed by temporary-file cleanup. The owner explicitly authorized proceeding with a long-explanation and raw-source fixture; recovering that screenshot is no longer a prerequisite. The exact historical renderer and deployed revision remain unverified, and are not inferred from this reproduction.

The synthetic-only decision mockups are withdrawn as current visual evidence. The latest checkpoint uses one real decision from the serving main conversation and the same decision round, question, provenance and options in a complete local Persona frontend. Temporary changes to the existing DecisionRow/Brief components produce the comparison; they are saved outside the repository and removed from the delivery branch afterward. Same-viewport screenshots check button styles, typography, untruncated text, readable provenance and original-image viewing without submitting the decision.

An additional Stitch model-edited version starts from the actual serving decision screenshot in the existing maintained component project. This is a model edit of an existing screen, distinct from the earlier HTML/PNG imports. Downloaded provider pixels, source/component screenshots, density-normalization metadata and visual differences are retained with the private review evidence. Model output does not imply pixel identity or approval; any remaining mismatch is reported for owner review. The shared project theme and maintained design-system assets must stay unchanged. That prototype checkpoint included no production implementation, deployment, Ready transition or merge. The owner subsequently selected the real-component version described below.

## Selected decision-card implementation

The owner selected the real-component decision-card version after comparing serving, local-component and Stitch output. Implementation is limited to readability and original-image presentation; it does not adopt either acceptance-layout candidate or introduce acceptance/re-review state transitions. Keep this PR Draft and leave deployment to the designated deployment Agent.

Ordinary questions, background and briefing detail are directly readable. Exceptionally long prose (over 2,000 characters and overflowing 30 lines) retains the existing expansion pattern. Option order, consequences, recommendations, answers and submission admission stay unchanged. This local presentation guard does not alter stored decision text.

The renderer uses the existing comment/quote and path parsers. Only recognized source transport envelopes are formatted; ordinary comparison signs and literal examples remain text. Local image references become filenames and aspect-preserving original-image previews, with the existing original-image viewer and retry on failure. Source images use the known source conversation computer, never an arbitrary task executor. Missing or ambiguous computer identity keeps filenames without guessing. Source text already clipped by an older hub cannot be reconstructed by this client.

Acceptance evidence also loads original image bytes rather than the default 256-pixel thumbnail, preserving its existing click target and dimensions without enlarging small originals. Original bytes avoid a thumbnail density ceiling at DPR 1 or 2; the trade-off is more transfer and decode work for large screenshots. Previews remain size-constrained. Expanded decision cards request their previews immediately: a lazy image with no intrinsic placeholder dimensions can remain zero-sized and never load.

Focused tests cover ordinary and exceptional explanations, readable canonical/flattened provenance, unchanged options and answers, source computer binding, original-image viewing and retry. Verification evidence and screenshots remain outside the repository; passing local checks do not establish deployment. Independent removal checks and real Web/mobile captures are required before handing the change to the deployment Agent.
