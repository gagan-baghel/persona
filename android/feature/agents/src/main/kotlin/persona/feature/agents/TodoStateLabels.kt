package persona.feature.agents

import androidx.compose.runtime.Composable
import androidx.compose.ui.res.stringResource
import persona.core.contracts.TodoState
import persona.core.domain.tasks.TodoRestStatus

/**
 * Localized labels for the core to-do state and its review/rest statuses.
 *
 * Extracted from the legacy `TodosScreen` shell so the live `TodoPickerSheet`
 * (hosted by `AgentsOverlaysHost`) can render `TodoState.label` without
 * depending on the shell file. `core:contracts`' `TodoState.title` is the
 * model-facing Chinese label; these resources carry the on-screen language.
 */

/** A to-do's state in the language on screen (core:contracts' `TodoState.title` is the Chinese). */
internal val TodoState.label: String @Composable get() = stringResource(when (this) {
    TodoState.Done -> R.string.agents_todos_done
    TodoState.NeedsYou -> R.string.agents_todo_state_needs_you
    TodoState.Unread -> R.string.agents_todo_state_unread
    TodoState.Working -> R.string.agents_todo_state_working
    TodoState.FollowUp -> R.string.agents_todo_state_follow_up
    TodoState.NotStarted -> R.string.agents_todo_state_not_started
})

internal val TodoRestStatus.label: String @Composable get() = stringResource(when (this) {
    TodoRestStatus.PrConflicts -> R.string.agents_todo_state_pr_conflicts
    TodoRestStatus.PrChangesRequested -> R.string.agents_todo_state_pr_changes_requested
    TodoRestStatus.PrChecksFailed -> R.string.agents_todo_state_pr_checks_failed
    TodoRestStatus.PrInReview -> R.string.agents_todo_state_pr_in_review
    TodoRestStatus.PrChecksPending -> R.string.agents_todo_state_pr_checks_pending
    TodoRestStatus.PrWaitingMerge -> R.string.agents_todo_state_pr_waiting_merge
    TodoRestStatus.ParkedMergeReview -> R.string.agents_todo_state_parked_merge_review
    TodoRestStatus.Parked -> R.string.agents_todo_state_parked
    TodoRestStatus.ConcernTracking -> R.string.agents_todo_state_tracking
})
