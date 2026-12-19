# Changed-delivery acceptance recovery

Refs #22940; follows the remaining recovery requirement from #22417 without changing #22425.
Audience: everyday users accepting completed work in Needs you.

## Approved behavior and existing mechanisms

The delivery guard remains a 422 refusal. It hands the current delivery back to the task's actual supervisor once,
persists the reason and waiting condition, and keeps the owner card visible with Pass disabled. Only a fresh accepted
review of the latest delivery restores the owner's Pass; it must not silently close the task instead.

The existing supervision ledger stores review metadata in its Reviews JSON. The existing durable supervision outbox,
conversation routing and event fingerprints provide delivery and restart recovery. Decision rechecks already use
these mechanisms, but currently hide a needs_user decision; this acceptance wait must retain its owner card.

Related issues #20992, #19473 and #10839 cover refusal classification, criterion freshness and stale review answers.
They do not implement this owner-Pass recovery loop. No new external messaging channel is needed.

## Verification plan

Use the acceptance HTTP route, durable task/read projection, existing supervision-delivery boundary, supervisor review
tool and rendered Web card as test seams. Cover main/lead routing, repeated/concurrent attempts and restarts, queue
failure, latest accepted review recovery and stale review rejection. Independently remove corrections and require
regressions to fail. Capture complete local Web screens in both themes and at phone width; keep screenshots outside
the repository. The implementation uses the existing ledger and durable outbox. Directed route, routing, persistence, restart, review-version and rendered-card checks accompany the change; exact run results and local screenshot evidence are recorded in the Draft PR. No new table or messaging provider is introduced.

Serving deployment belongs to the designated deployment Agent. Keep this PR Draft; do not merge or change #22425.
