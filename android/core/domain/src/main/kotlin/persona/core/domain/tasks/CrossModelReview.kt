package persona.core.domain.tasks

import persona.core.contracts.AgentState
import persona.core.contracts.AutoReview
import persona.core.contracts.AutoReviewOutcome
import persona.core.contracts.Interaction
import persona.core.contracts.QuestionOption
import persona.core.contracts.Resolution
import persona.core.contracts.ReviewKind
import persona.core.contracts.Session
import persona.core.contracts.SessionReviewStateResponse
import persona.core.contracts.Supervision
import persona.core.contracts.api.SecondOpinionApiException
import persona.core.contracts.api.hubCodedFailure

/** Unified status projection covering active execution plus all 10 terminal [AutoReviewOutcome] values. */
enum class AutoReviewStatusKind {
    Running,
    Clean,
    Blocking,
    ReworkCapReached,
    TimedOut,
    BudgetExceeded,
    PermissionBlocked,
    Unavailable,
    Skipped,
    Failed,
    Cancelled,
    Unknown,
}

/** Presentation-ready projection of a supervised task's automatic independent code review. */
data class AutoReviewProjection(
    val kind: AutoReviewStatusKind,
    val isRunning: Boolean,
    val reviewerLabel: String?,
    val count: Int = 0,
    val blocking: Int = 0,
    val reworkRound: Int = 0,
    val turns: Int = 0,
    val toolCalls: Int = 0,
    val dedupJoined: Boolean = false,
    val findings: String? = null,
    val error: String? = null,
) {
    val hasExpandableContent: Boolean
        get() = !findings.isNullOrBlank() || !error.isNullOrBlank()
}

/** Projects [AutoReview] into a UI-ready status model covering running and all 10 terminal outcomes. */
fun AutoReview.toProjection(runningOverride: Boolean = false): AutoReviewProjection {
    val active = runningOverride || isRunning
    val resolvedOutcome = outcome
    val kind = when {
        active -> AutoReviewStatusKind.Running
        resolvedOutcome != null -> resolvedOutcome.toStatusKind()
        else -> when (state.trim()) {
            "running" -> AutoReviewStatusKind.Running
            "clean" -> AutoReviewStatusKind.Clean
            "blocking" -> AutoReviewStatusKind.Blocking
            "skipped" -> AutoReviewStatusKind.Skipped
            "failed" -> AutoReviewStatusKind.Failed
            "cancelled" -> AutoReviewStatusKind.Cancelled
            else -> AutoReviewStatusKind.Unknown
        }
    }
    return AutoReviewProjection(
        kind = kind,
        isRunning = active,
        reviewerLabel = SessionReviewPresentation.formatReviewerLabel(launcher, model),
        count = count,
        blocking = blocking,
        reworkRound = reworkRound,
        turns = turns,
        toolCalls = toolCalls,
        dedupJoined = dedupJoined,
        findings = findings?.trim()?.takeIf(String::isNotEmpty),
        error = error?.trim()?.takeIf(String::isNotEmpty),
    )
}

/** Projects [Supervision.autoReview] / [Supervision.autoReviewRunning]; null when no auto-review ran or runs. */
fun Supervision.autoReviewProjection(): AutoReviewProjection? {
    val record = autoReview
    if (record != null) return record.toProjection(runningOverride = autoReviewRunning)
    if (autoReviewRunning) {
        return AutoReviewProjection(
            kind = AutoReviewStatusKind.Running,
            isRunning = true,
            reviewerLabel = null,
        )
    }
    return null
}

private fun AutoReviewOutcome.toStatusKind(): AutoReviewStatusKind = when (this) {
    AutoReviewOutcome.Clean -> AutoReviewStatusKind.Clean
    AutoReviewOutcome.Blocking -> AutoReviewStatusKind.Blocking
    AutoReviewOutcome.ReworkCapReached -> AutoReviewStatusKind.ReworkCapReached
    AutoReviewOutcome.TimedOut -> AutoReviewStatusKind.TimedOut
    AutoReviewOutcome.BudgetExceeded -> AutoReviewStatusKind.BudgetExceeded
    AutoReviewOutcome.PermissionBlocked -> AutoReviewStatusKind.PermissionBlocked
    AutoReviewOutcome.Unavailable -> AutoReviewStatusKind.Unavailable
    AutoReviewOutcome.Skipped -> AutoReviewStatusKind.Skipped
    AutoReviewOutcome.Failed -> AutoReviewStatusKind.Failed
    AutoReviewOutcome.Cancelled -> AutoReviewStatusKind.Cancelled
    AutoReviewOutcome.Unknown -> AutoReviewStatusKind.Unknown
}

/** Presentation model for an explicit independent review card (`persona_session_review`). */
data class SessionReviewCardModel(
    val uid: String,
    val questionKey: String,
    val title: String,
    val headerFallback: String,
    val summaryOverride: String?,
    val reviewKind: ReviewKind,
    val reviewCount: Int?,
    val blockingCount: Int?,
    val reviewerLabel: String?,
    val reportMarkdown: String,
    val isLongReport: Boolean,
    val showAdvisoryNotice: Boolean,
    val sendOption: QuestionOption,
    val dismissOption: QuestionOption,
) {
    /** Builds the wire [Resolution] keyed strictly by the full original `question` text. */
    fun resolutionFor(optionLabel: String): Resolution =
        Resolution(answers = mapOf(questionKey to optionLabel))
}

/** Shared domain rules for independent session review menus and cards across Phone, Tablet, and SpacePro. */
object SessionReviewPresentation {
    private const val LONG_REPORT_LINE_THRESHOLD = 8
    private const val LONG_REPORT_CHAR_THRESHOLD = 420

    /** Formats `launcher (model)` when both are distinct, or whichever non-blank name is present. */
    fun formatReviewerLabel(launcher: String?, model: String?): String? {
        val cleanLauncher = launcher?.trim().orEmpty()
        val cleanModel = model?.trim().orEmpty()
        return when {
            cleanLauncher.isNotEmpty() && cleanModel.isNotEmpty() && cleanModel != cleanLauncher ->
                "$cleanLauncher ($cleanModel)"
            cleanLauncher.isNotEmpty() -> cleanLauncher
            cleanModel.isNotEmpty() -> cleanModel
            else -> null
        }
    }

    /**
     * Shows the "Review with…" picker when multiple reviewers exist OR when the single offered reviewer
     * differs from `default_launcher` (matching Web `SessionReviewMenuItem.tsx`).
     */
    fun showReviewerPicker(state: SessionReviewStateResponse?): Boolean {
        val reviewers = state?.reviewers.orEmpty()
        if (reviewers.isEmpty()) return false
        if (reviewers.size > 1) return true
        val defaultLauncher = state?.defaultLauncher?.trim().orEmpty()
        return reviewers.single().launcher.trim() != defaultLauncher
    }

    /** True when the session cannot start an independent review because it is busy, starting, or blocked elsewhere. */
    fun isSourceBusy(
        session: Session?,
        pendingInteractions: List<Interaction>,
        starting: Boolean = false,
    ): Boolean {
        if (session == null) return true
        val pendingReviews = pendingInteractions.count { it.isSessionReview }
        val otherPending = pendingInteractions.size - pendingReviews
        val unlistedOther = (session.pendingInteractions - pendingInteractions.size).coerceAtLeast(0)
        val agentState = session.agentState
        return starting ||
            session.starting ||
            session.status == "starting" ||
            session.status == "working" ||
            agentState == AgentState.Working ||
            otherPending > 0 ||
            unlistedOther > 0 ||
            (agentState == AgentState.NeedsYou && pendingReviews == 0)
    }

    /** Unique occurrence key identifying a specific interaction instance across sessions and timestamps. */
    fun occurrenceKey(interaction: Interaction): String =
        "${interaction.machineId}\u0000${interaction.sessionId}\u0000${interaction.id}\u0000${interaction.createdAt.orEmpty()}"

    /** Extracts the structured review card model when [interaction] is a valid 2-option `persona_session_review` card. */
    fun cardOf(interaction: Interaction): SessionReviewCardModel? {
        if (!interaction.isSessionReview) return null
        val question = interaction.questions?.firstOrNull() ?: return null
        val options = question.options
        if (options.size != 2) return null
        val sendOption = options.firstOrNull { it.action != "defer" } ?: options[0]
        val dismissOption = options.firstOrNull { it.action == "defer" }
            ?: options.firstOrNull { it != sendOption }
            ?: return null
        if (sendOption == dismissOption) return null

        val firstLine = question.question.lineSequence().firstOrNull()?.trim().orEmpty()
        val header = question.header?.trim().orEmpty()
        val title = firstLine.ifEmpty { header }
        val summaryOverride = interaction.summary?.trim()?.takeIf(String::isNotEmpty)
        val kind = interaction.reviewKind ?: ReviewKind.Code
        val report = interaction.reviewReport.orEmpty()
        val lineCount = if (report.isEmpty()) 0 else report.lineSequence().count()
        val isLongReport = lineCount > LONG_REPORT_LINE_THRESHOLD || report.length > LONG_REPORT_CHAR_THRESHOLD
        val uid = occurrenceKey(interaction)

        return SessionReviewCardModel(
            uid = uid,
            questionKey = question.question,
            title = title,
            headerFallback = header,
            summaryOverride = summaryOverride,
            reviewKind = kind,
            reviewCount = interaction.reviewCount,
            blockingCount = interaction.blockingCount,
            reviewerLabel = formatReviewerLabel(interaction.reviewerLauncher, interaction.reviewerModel),
            reportMarkdown = report,
            isLongReport = isLongReport,
            showAdvisoryNotice = kind == ReviewKind.Plan || kind == ReviewKind.Decision,
            sendOption = sendOption,
            dismissOption = dismissOption,
        )
    }
}

/** Classified second-opinion error categories for friendly localized UI messaging. */
sealed interface SecondOpinionErrorKind {
    data object NotConfigured : SecondOpinionErrorKind
    data class QuotaExceeded(val used: Int, val limit: Int) : SecondOpinionErrorKind
    data object TargetNotFound : SecondOpinionErrorKind
    data object ReviewerUnavailable : SecondOpinionErrorKind
    data class Unknown(val detail: String?, val fallbackMessage: String) : SecondOpinionErrorKind {
        val displayMessage: String get() = detail?.takeIf(String::isNotBlank) ?: fallbackMessage
    }
}

/** Classifies a second-opinion failure while preserving localized [fallbackMessage] on unknown errors. */
fun classifySecondOpinionError(error: Throwable, fallbackMessage: String): SecondOpinionErrorKind {
    val apiError = generateSequence(error) { it.cause }
        .take(8)
        .filterIsInstance<SecondOpinionApiException>()
        .firstOrNull()
    val coded = if (apiError == null) hubCodedFailure(error) else null
    val code = apiError?.code?.trim()?.lowercase()
        ?: coded?.code?.trim()?.lowercase()
    return when (code) {
        "not_configured" -> SecondOpinionErrorKind.NotConfigured
        "quota_exceeded" -> SecondOpinionErrorKind.QuotaExceeded(
            used = apiError?.quota?.used ?: 0,
            limit = apiError?.quota?.limit ?: 10,
        )
        "target_not_found" -> SecondOpinionErrorKind.TargetNotFound
        "reviewer_unavailable" -> SecondOpinionErrorKind.ReviewerUnavailable
        else -> SecondOpinionErrorKind.Unknown(
            detail = apiError?.serverMessage?.trim()?.takeIf(String::isNotEmpty)
                ?: error.message?.trim()?.takeIf(String::isNotEmpty),
            fallbackMessage = fallbackMessage,
        )
    }
}
