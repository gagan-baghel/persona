package persona.core.designsystem

import android.content.res.Resources
import androidx.annotation.StringRes
import androidx.compose.runtime.Composable
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.res.stringResource
import java.time.Instant
import java.time.ZoneId
import java.util.Locale
import persona.core.contracts.generated.TodoWait
import persona.core.contracts.generated.TodoWaitKind
import persona.core.contracts.generated.TodoWaitPRBlocker
import persona.core.domain.tasks.WaitSummarySpec
import persona.core.domain.tasks.resolveNaturalWaitSummary

private const val WaitBlockerSeparator = " · "

@StringRes
fun naturalWaitKindRes(kind: TodoWaitKind): Int = when (kind) {
    TodoWaitKind.PersonReply -> R.string.designsystem_wait_kind_person_reply
    TodoWaitKind.MergeReview -> R.string.designsystem_wait_kind_merge_review
    TodoWaitKind.PrMerge -> R.string.designsystem_wait_kind_pr_merge
    TodoWaitKind.ExternalEvent -> R.string.designsystem_wait_kind_external_event
    TodoWaitKind.Date -> R.string.designsystem_wait_kind_date
    TodoWaitKind.TodoHandoff -> R.string.designsystem_wait_kind_todo_handoff
    TodoWaitKind.Agent -> R.string.designsystem_wait_kind_agent
    TodoWaitKind.UsageLimit -> R.string.designsystem_wait_kind_usage_limit
    TodoWaitKind.Parked -> R.string.designsystem_wait_kind_parked
    is TodoWaitKind.Unknown -> R.string.designsystem_wait_kind_unknown
}

@Composable
fun naturalWaitKindLabel(kind: TodoWaitKind): String = stringResource(naturalWaitKindRes(kind))

fun Resources.naturalWaitKindLabel(kind: TodoWaitKind): String = getString(naturalWaitKindRes(kind))

/** Renders a [TodoWait] into a natural localized summary without mechanical enum prefixes (Web PR #21408, #11090). */
fun Resources.naturalWaitSummary(
    wait: TodoWait,
    now: Instant,
    zone: ZoneId = ZoneId.systemDefault(),
    locale: Locale = Locale.getDefault(),
): String = formatNaturalWaitSpec(resolveNaturalWaitSummary(wait, now, zone, locale))

/** Renders a [WaitSummarySpec] using this [Resources] catalog. */
fun Resources.formatNaturalWaitSpec(spec: WaitSummarySpec): String = when (spec) {
    is WaitSummarySpec.DateTime -> getString(R.string.designsystem_wait_summary_date_time, spec.formattedTime)
    is WaitSummarySpec.DateTarget -> getString(R.string.designsystem_wait_summary_date, spec.target)
    is WaitSummarySpec.PersonReply -> getString(R.string.designsystem_wait_summary_person_reply, spec.target)
    is WaitSummarySpec.MergeReview -> getString(R.string.designsystem_wait_summary_merge_review, spec.target)
    is WaitSummarySpec.PrMerge -> getString(R.string.designsystem_wait_summary_pr_merge, spec.target)
    is WaitSummarySpec.ExternalEvent -> getString(R.string.designsystem_wait_summary_external_event, spec.target)
    is WaitSummarySpec.TodoHandoff -> getString(R.string.designsystem_wait_summary_todo_handoff, spec.target)
    is WaitSummarySpec.Agent -> getString(R.string.designsystem_wait_summary_agent, spec.target)
    is WaitSummarySpec.UsageLimit -> getString(R.string.designsystem_wait_summary_usage_limit, spec.target)
    is WaitSummarySpec.DirectText -> spec.text
    WaitSummarySpec.WatchFallback -> getString(R.string.designsystem_wait_kind_watch)
    is WaitSummarySpec.KindFallback -> naturalWaitKindLabel(spec.kind)
}

@Composable
fun naturalWaitSummary(
    wait: TodoWait,
    now: Instant,
    zone: ZoneId = ZoneId.systemDefault(),
    locale: Locale = LocalConfiguration.current.locales[0],
): String = LocalResources.current.naturalWaitSummary(wait, now, zone, locale)

@StringRes
private fun naturalWaitBlockerRes(blocker: TodoWaitPRBlocker): Int? = when (blocker) {
    TodoWaitPRBlocker.ReviewRequired -> R.string.designsystem_wait_blocker_review_required
    TodoWaitPRBlocker.ChangesRequested -> R.string.designsystem_wait_blocker_changes_requested
    TodoWaitPRBlocker.ChecksPending -> R.string.designsystem_wait_blocker_checks_pending
    TodoWaitPRBlocker.ChecksFailing -> R.string.designsystem_wait_blocker_checks_failing
    TodoWaitPRBlocker.Conflicts -> R.string.designsystem_wait_blocker_conflicts
    is TodoWaitPRBlocker.Unknown -> null
}

fun Resources.naturalWaitBlockerSummary(blockers: List<TodoWaitPRBlocker>?): String? {
    if (blockers.isNullOrEmpty()) return null
    val labels = ArrayList<String>(blockers.size)
    for (blocker in blockers) {
        val resId = naturalWaitBlockerRes(blocker) ?: continue
        labels += getString(resId)
    }
    return labels.takeIf { it.isNotEmpty() }?.joinToString(WaitBlockerSeparator)
}

@Composable
fun naturalWaitBlockerSummary(blockers: List<TodoWaitPRBlocker>?): String? =
    LocalResources.current.naturalWaitBlockerSummary(blockers)
