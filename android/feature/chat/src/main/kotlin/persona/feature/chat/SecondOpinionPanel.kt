package persona.feature.chat

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.style.TextOverflow
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.launch
import persona.core.contracts.SECOND_OPINION_FEATURE
import persona.core.contracts.SecondOpinionDraftTask
import persona.core.contracts.SecondOpinionFinding
import persona.core.contracts.SecondOpinionFindingSeverity
import persona.core.contracts.SecondOpinionKind
import persona.core.contracts.SecondOpinionOutcome
import persona.core.contracts.SecondOpinionRequest
import persona.core.contracts.SecondOpinionResponse
import persona.core.contracts.TaskPlan
import persona.core.contracts.TodoAsk
import persona.core.contracts.api.AssistantManagerChoice
import persona.core.contracts.api.ReviewApi
import persona.core.contracts.SecondOpinionHash
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JDivider
import persona.core.designsystem.JIcon
import persona.core.designsystem.JSpinner
import persona.core.designsystem.JTag
import persona.core.designsystem.JTextButton
import persona.core.designsystem.LocalHubFeatures
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.Tone
import persona.core.designsystem.tone
import persona.core.designsystem.icons.PersonaIcons
import persona.core.domain.tasks.SecondOpinionErrorKind
import persona.core.domain.tasks.classifySecondOpinionError

/**
 * Stateful request coordinator for [SecondOpinionPanel].
 *
 * Maintains a monotonic request generation and cancels in-flight [Job]s on target switch, explicit
 * re-evaluation, or composable disposal. [CancellationException] never produces an error banner, and
 * re-entering composition after a scroll-out cancellation auto-recovers when both [opinion] and [error] are null.
 */
internal class SecondOpinionController(
    private val api: ReviewApi,
    private val scope: CoroutineScope,
) {
    var opinion: SecondOpinionResponse? by mutableStateOf(null)
        private set
    var loading: Boolean by mutableStateOf(false)
        private set
    var error: SecondOpinionErrorKind? by mutableStateOf(null)
        private set
    var showUncovered: Boolean by mutableStateOf(true)

    private var activeTargetKey: String? = null
    private var requestSeq: Long = 0L
    private var activeJob: Job? = null

    /** Switches targets cleanly, canceling any prior job and wiping stale state immediately. */
    fun bindTarget(targetKey: String) {
        if (activeTargetKey == targetKey) return
        activeTargetKey = targetKey
        cancelInFlight()
        opinion = null
        error = null
        showUncovered = true
    }

    /** Cancels any in-flight request without surfacing an error (used on scroll-out / disposal). */
    fun cancelInFlight() {
        requestSeq += 1L
        activeJob?.cancel()
        activeJob = null
        loading = false
    }

    /** Executes a second-opinion request for [targetKey]; ignores stale or cancelled completions. */
    fun evaluate(
        targetKey: String,
        request: SecondOpinionRequest,
        manager: String?,
        fallbackMessage: String,
    ) {
        if (activeTargetKey != targetKey) bindTarget(targetKey)
        if (loading && !request.forceRefresh) return
        activeJob?.cancel()
        val seq = ++requestSeq
        loading = true
        error = null
        val job = scope.launch {
            try {
                val response = api.requestSecondOpinion(request, manager)
                if (requestSeq == seq && activeTargetKey == targetKey) {
                    opinion = response
                    error = null
                    showUncovered = true
                }
            } catch (cancelled: CancellationException) {
                if (requestSeq == seq) loading = false
                throw cancelled
            } catch (failure: Throwable) {
                if (requestSeq == seq && activeTargetKey == targetKey) {
                    error = classifySecondOpinionError(failure, fallbackMessage)
                }
            } finally {
                if (requestSeq == seq) {
                    loading = false
                    activeJob = null
                }
            }
        }
        activeJob = job
    }
}

/** Resolves the target manager for a plan's second opinion, mirroring `TasksStore.planOwner`. */
internal fun resolvePlanSecondOpinionManager(plan: TaskPlan, manager: String?): String? =
    manager?.trim()?.takeIf(String::isNotEmpty)
        ?: AssistantManagerChoice.itemHeader(listOf("assistant", "conversations", plan.conversation))
            ?.trim()?.takeIf(String::isNotEmpty)

/** One-tap Second Opinion entry and inline panel for a `TaskPlan` (including live draft edits in `PlanEditSheet`). */
@Composable
fun PlanSecondOpinionSection(
    plan: TaskPlan,
    draftTasks: List<SecondOpinionDraftTask>? = null,
    manager: String? = null,
    reviewApi: ReviewApi? = null,
    features: Set<String> = LocalHubFeatures.current,
    enabled: Boolean = true,
    modifier: Modifier = Modifier,
) {
    val api = reviewApi ?: LocalReviewApi.current
    if (SECOND_OPINION_FEATURE !in features || api == null) return
    val effectiveManager = resolvePlanSecondOpinionManager(plan, manager)
    val targetKey = "plan:${effectiveManager.orEmpty()}:${plan.id}"
    var open by rememberSaveable(targetKey) { mutableStateOf(false) }
    val normalizedTasks = remember(plan.tasks, draftTasks) {
        if (draftTasks != null) SecondOpinionHash.normalizeDraftTasks(draftTasks)
        else SecondOpinionHash.draftTasksFromPlan(plan.tasks)
    }
    val currentHash = remember(plan.id, normalizedTasks) {
        SecondOpinionHash.planDraftContentHash(plan.id, normalizedTasks)
    }
    val requestBuilder: (Boolean) -> SecondOpinionRequest = remember(plan.id, draftTasks, normalizedTasks) {
        { forceRefresh ->
            SecondOpinionRequest(
                kind = SecondOpinionKind.Plan,
                planId = plan.id,
                draftTasks = if (draftTasks != null) normalizedTasks else null,
                forceRefresh = forceRefresh,
            )
        }
    }
    Column(modifier = modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
        if (!open) {
            JButton(
                text = stringResource(R.string.chat_second_opinion_trigger),
                onClick = { open = true },
                modifier = Modifier.testTag("second-opinion-trigger-plan-${plan.id}"),
                kind = JButtonKind.Secondary,
                size = JButtonSize.Small,
                icon = PersonaIcons.pullRequest,
                enabled = enabled,
            )
        } else {
            SecondOpinionPanel(
                kind = SecondOpinionKind.Plan,
                targetKey = targetKey,
                currentHash = currentHash,
                buildRequest = requestBuilder,
                manager = effectiveManager,
                reviewApi = api,
                onClose = { open = false },
            )
        }
    }
}

/** One-tap Second Opinion entry and inline panel for a `needs_user` owner decision. */
@Composable
fun DecisionSecondOpinionSection(
    todoId: String,
    title: String,
    ask: TodoAsk?,
    manager: String? = null,
    reviewApi: ReviewApi? = null,
    features: Set<String> = LocalHubFeatures.current,
    enabled: Boolean = true,
    modifier: Modifier = Modifier,
) {
    val api = reviewApi ?: LocalReviewApi.current
    if (SECOND_OPINION_FEATURE !in features || api == null || ask == null) return
    val effectiveManager = manager?.trim()?.takeIf(String::isNotEmpty)
    val targetKey = "decision:${effectiveManager.orEmpty()}:$todoId:${ask.askedAt}"
    var open by rememberSaveable(targetKey) { mutableStateOf(false) }
    val currentHash = remember(todoId, title, ask) {
        SecondOpinionHash.decisionContentHash(todoId, title, ask)
    }
    val requestBuilder: (Boolean) -> SecondOpinionRequest = remember(todoId) {
        { forceRefresh ->
            SecondOpinionRequest(
                kind = SecondOpinionKind.Decision,
                todoId = todoId,
                forceRefresh = forceRefresh,
            )
        }
    }
    Column(modifier = modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
        if (!open) {
            JButton(
                text = stringResource(R.string.chat_second_opinion_trigger),
                onClick = { open = true },
                modifier = Modifier.testTag("second-opinion-trigger-decision-$todoId"),
                kind = JButtonKind.Secondary,
                size = JButtonSize.Small,
                icon = PersonaIcons.pullRequest,
                enabled = enabled,
            )
        } else {
            SecondOpinionPanel(
                kind = SecondOpinionKind.Decision,
                targetKey = targetKey,
                currentHash = currentHash,
                buildRequest = requestBuilder,
                manager = effectiveManager,
                reviewApi = api,
                onClose = { open = false },
            )
        }
    }
}

/**
 * Anti-rubber-stamp Second Opinion review panel for plans and owner decisions.
 *
 * - `blocking_found`: danger badge (`Tone.Danger`); `no_blocking_found`: strictly neutral grey (`Tone.Neutral`,
 *   never green/positive).
 * - `uncovered_scope`: expanded by default so review blind spots remain immediately visible.
 * - Live staleness: compares [currentHash] against `opinion.contentHash` and surfaces an orange stale banner
 *   with `Re-evaluate` immediately when content diverges.
 * - `Cached` tag appears strictly once in the header (never duplicated in the footer).
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun SecondOpinionPanel(
    kind: SecondOpinionKind,
    targetKey: String,
    currentHash: String,
    buildRequest: (forceRefresh: Boolean) -> SecondOpinionRequest,
    manager: String?,
    reviewApi: ReviewApi,
    autoRun: Boolean = true,
    onClose: (() -> Unit)? = null,
    controller: SecondOpinionController? = null,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    val resources = LocalResources.current
    val scope = rememberCoroutineScope()
    val state = controller ?: remember(reviewApi, scope) { SecondOpinionController(reviewApi, scope) }
    val fallbackMessage = stringResource(R.string.chat_second_opinion_unknown_error)

    val effectiveKey = "$targetKey|${manager.orEmpty()}"

    LaunchedEffect(effectiveKey, autoRun, state) {
        state.bindTarget(effectiveKey)
        if (autoRun && state.opinion == null && state.error == null && !state.loading) {
            state.evaluate(effectiveKey, buildRequest(false), manager, fallbackMessage)
        }
    }
    DisposableEffect(state) {
        onDispose { state.cancelInFlight() }
    }

    val opinion = state.opinion
    val loading = state.loading
    val error = state.error
    val isStale = opinion != null &&
        currentHash.isNotEmpty() &&
        opinion.contentHash.isNotEmpty() &&
        opinion.contentHash != currentHash

    fun triggerReEvaluate() {
        if (loading) return
        state.evaluate(effectiveKey, buildRequest(true), manager, fallbackMessage)
    }

    Column(
        modifier = modifier
            .fillMaxWidth()
            .clip(PersonaTheme.shapes.controlShape)
            .background(palette.sunken)
            .padding(horizontal = Tokens.Space.m, vertical = Tokens.Space.s)
            .testTag("second-opinion-panel"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.SpaceBetween,
        ) {
            FlowRow(
                modifier = Modifier.weight(1f),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                Text(
                    text = stringResource(
                        if (kind == SecondOpinionKind.Plan) R.string.chat_second_opinion_kind_plan
                        else R.string.chat_second_opinion_kind_decision,
                    ),
                    style = type.caption,
                    color = palette.ink,
                )
                if (opinion != null) {
                    val isBlocking = opinion.outcome == SecondOpinionOutcome.BlockingFound
                    JTag(
                        text = stringResource(
                            if (isBlocking) R.string.chat_second_opinion_outcome_blocking
                            else R.string.chat_second_opinion_outcome_no_blocking,
                        ),
                        tone = if (isBlocking) Tone.Danger else Tone.Neutral,
                        modifier = Modifier.testTag(
                            if (isBlocking) "second-opinion-outcome-blocking"
                            else "second-opinion-outcome-no-blocking",
                        ),
                    )
                }
                if (opinion?.cached == true) {
                    JTag(
                        text = stringResource(R.string.chat_second_opinion_cached_tag),
                        tone = Tone.Neutral,
                        modifier = Modifier.testTag("second-opinion-cached"),
                    )
                }
            }
            Row(
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                JTextButton(
                    text = stringResource(R.string.chat_second_opinion_re_evaluate),
                    onClick = ::triggerReEvaluate,
                    enabled = !loading,
                    modifier = Modifier.testTag("second-opinion-reevaluate"),
                )
                if (onClose != null) {
                    JTextButton(
                        text = stringResource(R.string.chat_second_opinion_close),
                        onClick = onClose,
                        modifier = Modifier.testTag("second-opinion-close"),
                    )
                }
            }
        }

        if (isStale) {
            val caution = palette.tone(Tone.Caution)
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .clip(PersonaTheme.shapes.controlShape)
                    .background(caution.tint)
                    .padding(horizontal = Tokens.Space.s, vertical = Tokens.Space.xs)
                    .testTag("second-opinion-stale"),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                Text(
                    text = stringResource(R.string.chat_second_opinion_stale_badge),
                    style = type.caption,
                    color = palette.cautionText,
                    modifier = Modifier.weight(1f),
                )
                JButton(
                    text = stringResource(R.string.chat_second_opinion_re_evaluate),
                    onClick = ::triggerReEvaluate,
                    kind = JButtonKind.Secondary,
                    size = JButtonSize.Small,
                    enabled = !loading,
                    modifier = Modifier.testTag("second-opinion-stale-reevaluate"),
                )
            }
        }

        if (loading) {
            Row(
                modifier = Modifier.fillMaxWidth().testTag("second-opinion-loading"),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                JSpinner()
                Text(
                    text = stringResource(R.string.chat_second_opinion_loading),
                    style = type.callout,
                    color = palette.ink2,
                )
            }
        }

        if (error != null) {
            val message = when (error) {
                SecondOpinionErrorKind.NotConfigured ->
                    stringResource(R.string.chat_second_opinion_not_configured)
                is SecondOpinionErrorKind.QuotaExceeded ->
                    stringResource(R.string.chat_second_opinion_quota_exceeded, error.used, error.limit)
                SecondOpinionErrorKind.TargetNotFound ->
                    stringResource(R.string.chat_second_opinion_target_not_found)
                SecondOpinionErrorKind.ReviewerUnavailable ->
                    stringResource(R.string.chat_second_opinion_reviewer_unavailable)
                is SecondOpinionErrorKind.Unknown ->
                    stringResource(R.string.chat_second_opinion_failed, error.displayMessage)
            }
            Text(
                text = message,
                style = type.callout,
                color = palette.danger.text,
                modifier = Modifier
                    .fillMaxWidth()
                    .clip(PersonaTheme.shapes.controlShape)
                    .background(palette.danger.tint)
                    .padding(horizontal = Tokens.Space.s, vertical = Tokens.Space.xs)
                    .testTag("second-opinion-error"),
            )
        }

        if (opinion != null && !loading) {
            if (opinion.summary.isNotBlank()) {
                Text(
                    text = opinion.summary,
                    style = type.callout,
                    color = palette.ink,
                    modifier = Modifier.testTag("second-opinion-summary"),
                )
            }

            if (opinion.findings.isNotEmpty()) {
                Column(
                    modifier = Modifier.fillMaxWidth().testTag("second-opinion-findings"),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                ) {
                    opinion.findings.forEachIndexed { index, finding ->
                        SecondOpinionFindingCard(finding, index)
                    }
                }
            }

            if (opinion.uncoveredScope.isNotEmpty()) {
                Column(
                    modifier = Modifier.fillMaxWidth().testTag("second-opinion-uncovered"),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                ) {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .clip(PersonaTheme.shapes.controlShape)
                            .clickable(role = Role.Button) { state.showUncovered = !state.showUncovered }
                            .padding(vertical = Tokens.Space.xxs)
                            .testTag("second-opinion-uncovered-toggle"),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    ) {
                        JIcon(
                            if (state.showUncovered) PersonaIcons.expand else PersonaIcons.disclosure,
                            decorative = true,
                            size = Tokens.Space.m,
                            tint = palette.ink2,
                        )
                        Text(
                            text = stringResource(
                                R.string.chat_second_opinion_uncovered_toggle,
                                opinion.uncoveredScope.size,
                            ),
                            style = type.caption,
                            color = palette.ink2,
                        )
                    }
                    if (state.showUncovered) {
                        Column(
                            modifier = Modifier
                                .fillMaxWidth()
                                .clip(PersonaTheme.shapes.controlShape)
                                .background(palette.surfaceStrong)
                                .padding(horizontal = Tokens.Space.s, vertical = Tokens.Space.xs)
                                .testTag("second-opinion-uncovered-list"),
                            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
                        ) {
                            opinion.uncoveredScope.forEach { item ->
                                Text(
                                    text = "• $item",
                                    style = type.caption,
                                    color = palette.ink2,
                                )
                            }
                        }
                    }
                }
            }

            if (opinion.contextFiles.isNotEmpty()) {
                Column(
                    modifier = Modifier.fillMaxWidth().testTag("second-opinion-files"),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
                ) {
                    Text(
                        text = stringResource(
                            R.string.chat_second_opinion_files_read_heading,
                            opinion.contextFiles.size,
                        ),
                        style = type.micro,
                        color = palette.ink3,
                    )
                    opinion.contextFiles.forEach { receipt ->
                        val shortHash = receipt.sha256.take(12)
                        val line = if (shortHash.isNotEmpty()) "${receipt.path} ($shortHash)" else receipt.path
                        Text(
                            text = line,
                            style = type.micro,
                            color = palette.ink3,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                }
            }

            JDivider()
            val reviewer = opinion.model.ifBlank { opinion.provider }
            val quotaText = resources.getString(
                R.string.chat_second_opinion_quota_line,
                opinion.quota.used,
                opinion.quota.limit,
            )
            val footerMeta = if (reviewer.isNotBlank()) "$reviewer · $quotaText" else quotaText
            FlowRow(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.SpaceBetween,
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
            ) {
                Text(
                    text = stringResource(R.string.chat_second_opinion_advisory_only),
                    style = type.micro,
                    color = palette.ink3,
                    modifier = Modifier.testTag("second-opinion-advisory"),
                )
                Text(
                    text = footerMeta,
                    style = type.micro,
                    color = palette.ink3,
                    modifier = Modifier.testTag("second-opinion-footer-meta"),
                )
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun SecondOpinionFindingCard(finding: SecondOpinionFinding, index: Int) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    val (labelRes, tone) = when (finding.severity) {
        SecondOpinionFindingSeverity.Blocking -> R.string.chat_second_opinion_severity_blocking to Tone.Danger
        SecondOpinionFindingSeverity.Concern -> R.string.chat_second_opinion_severity_concern to Tone.Caution
        SecondOpinionFindingSeverity.Note -> R.string.chat_second_opinion_severity_note to Tone.Neutral
    }
    Column(
        modifier = Modifier
            .fillMaxWidth()
            .clip(PersonaTheme.shapes.controlShape)
            .background(palette.surface)
            .padding(horizontal = Tokens.Space.s, vertical = Tokens.Space.xs)
            .testTag("second-opinion-finding-$index"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
    ) {
        FlowRow(
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
        ) {
            JTag(stringResource(labelRes), tone)
            Text(
                text = finding.title,
                style = type.callout,
                color = palette.ink,
            )
        }
        if (finding.detail.isNotBlank()) {
            Text(
                text = finding.detail,
                style = type.caption,
                color = palette.ink2,
            )
        }
        if (finding.evidenceRef.isNotBlank()) {
            Text(
                text = stringResource(R.string.chat_second_opinion_evidence_label, finding.evidenceRef),
                style = type.micro,
                color = palette.ink3,
            )
        }
        if (finding.whatWouldChangeDecision.isNotBlank()) {
            Text(
                text = stringResource(
                    R.string.chat_second_opinion_change_decision_label,
                    finding.whatWouldChangeDecision,
                ),
                style = type.micro,
                color = palette.ink2,
            )
        }
    }
}
