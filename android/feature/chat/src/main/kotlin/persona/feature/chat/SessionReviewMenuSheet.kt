package persona.feature.chat

import android.content.res.Resources
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.launch
import persona.core.contracts.Interaction
import persona.core.contracts.SESSION_REVIEW_FEATURE
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.SessionReviewOption
import persona.core.contracts.SessionReviewRequest
import persona.core.contracts.SessionReviewStateResponse
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.ReviewApi
import persona.core.designsystem.JAction
import persona.core.designsystem.JRow
import persona.core.designsystem.JSheet
import persona.core.designsystem.JTag
import persona.core.designsystem.LocalAppFeedback
import persona.core.designsystem.LocalHubFeatures
import persona.core.designsystem.Tone
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.operationFeedback
import persona.core.domain.tasks.SessionReviewPresentation

/**
 * Per-session state controller for independent session review (`GET`/`POST /api/v1/sessions/{mid}/{sid}/review`).
 *
 * Isolates availability, checking, error, and in-flight POST states strictly by [SessionKey] so switching
 * conversations while a review request is in flight can never pollute the new session's `running` state.
 */
internal class SessionReviewMenuController(
    private val api: ReviewApi,
    private val scope: CoroutineScope,
) {
    private val statesBySession = mutableStateMapOf<SessionKey, SessionReviewStateResponse>()
    private val errorsBySession = mutableStateMapOf<SessionKey, String>()
    private val checkFailedKeys = mutableStateMapOf<SessionKey, Boolean>()
    private val checkingKeys = mutableStateMapOf<SessionKey, Boolean>()
    private val startingKeys = mutableStateMapOf<SessionKey, Boolean>()
    private val loadSeqBySession = mutableMapOf<SessionKey, Long>()
    private val loadJobsBySession = mutableMapOf<SessionKey, Job>()

    var loadedKey: SessionKey? by mutableStateOf(null)
        private set

    fun stateFor(key: SessionKey): SessionReviewStateResponse? = statesBySession[key]
    fun errorFor(key: SessionKey): String? = errorsBySession[key]
    fun isCheckFailed(key: SessionKey): Boolean = checkFailedKeys[key] == true
    fun isChecking(key: SessionKey): Boolean = checkingKeys[key] == true
    fun isStarting(key: SessionKey): Boolean = startingKeys[key] == true

    /** Refreshes review availability for [key], clearing any previous error for that session first. */
    fun refresh(key: SessionKey, resources: Resources? = null) {
        loadJobsBySession[key]?.cancel()
        val seq = (loadSeqBySession[key] ?: 0L) + 1L
        loadSeqBySession[key] = seq
        errorsBySession.remove(key)
        checkFailedKeys.remove(key)
        checkingKeys[key] = true
        loadedKey = key
        val job = scope.launch {
            try {
                val response = api.getSessionReviewState(key.machineId, key.sessionId)
                if (loadSeqBySession[key] == seq) {
                    statesBySession[key] = response
                    errorsBySession.remove(key)
                    checkFailedKeys.remove(key)
                }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                if (loadSeqBySession[key] == seq) {
                    if (isNotGitRepoFailure(error)) {
                        statesBySession[key] = SessionReviewStateResponse(
                            running = false,
                            hasChanges = false,
                            notGitRepo = true,
                        )
                        errorsBySession.remove(key)
                        checkFailedKeys.remove(key)
                    } else {
                        checkFailedKeys[key] = true
                        errorsBySession[key] = formatReviewError(error, resources)
                    }
                }
            } finally {
                if (loadSeqBySession[key] == seq) {
                    checkingKeys.remove(key)
                    loadJobsBySession.remove(key)
                }
            }
        }
        loadJobsBySession[key] = job
    }

    /** Cancels any in-flight availability refresh for [key] and advances its sequence so stale GET replies are dropped. */
    private fun invalidateInFlightRefresh(key: SessionKey) {
        loadJobsBySession.remove(key)?.cancel()
        loadSeqBySession[key] = (loadSeqBySession[key] ?: 0L) + 1L
        checkingKeys.remove(key)
    }

    /** Starts an independent review strictly scoped to [key], updating only [key]'s state map entry. */
    fun startReview(
        key: SessionKey,
        request: SessionReviewRequest = SessionReviewRequest(),
        resources: Resources? = null,
        onNotice: (String) -> Unit = {},
    ) {
        if (startingKeys[key] == true) return
        invalidateInFlightRefresh(key)
        startingKeys[key] = true
        errorsBySession.remove(key)
        checkFailedKeys.remove(key)
        resources?.getString(R.string.chat_session_review_starting)?.let(onNotice)
        scope.launch {
            try {
                val started = api.startSessionReview(key.machineId, key.sessionId, request)
                invalidateInFlightRefresh(key)
                val previous = statesBySession[key]
                statesBySession[key] = (previous ?: SessionReviewStateResponse(hasChanges = true)).copy(
                    running = started.running || true,
                    startedAt = started.startedAt ?: previous?.startedAt,
                    hasChanges = previous?.hasChanges ?: true,
                    notGitRepo = false,
                )
                errorsBySession.remove(key)
                checkFailedKeys.remove(key)
                resources?.getString(R.string.chat_session_review_requested)?.let(onNotice)
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                if (isNotGitRepoFailure(error)) {
                    statesBySession[key] = SessionReviewStateResponse(
                        running = false,
                        hasChanges = false,
                        notGitRepo = true,
                    )
                    errorsBySession.remove(key)
                    val message = resources?.getString(R.string.chat_session_review_not_git)
                        ?: formatReviewError(error, resources)
                    onNotice(message)
                } else {
                    val reason = formatReviewError(error, resources)
                    errorsBySession[key] = reason
                    val message = resources?.getString(R.string.chat_session_review_failed, reason) ?: reason
                    onNotice(message)
                }
            } finally {
                startingKeys.remove(key)
            }
        }
    }

    private fun isNotGitRepoFailure(error: Throwable): Boolean {
        val message = error.message?.trim().orEmpty()
        return message.contains("not a git repository", ignoreCase = true) ||
            message.contains("not_git_repo", ignoreCase = true) ||
            message.equals("not_git", ignoreCase = true)
    }

    private fun formatReviewError(error: Throwable, resources: Resources?): String {
        val localized = if (resources != null) {
            runCatching { operationFeedback(error).text.resolve(resources) }.getOrNull()
        } else {
            null
        }
        return localized?.takeIf(String::isNotBlank)
            ?: error.message?.trim()?.takeIf(String::isNotEmpty)
            ?: error::class.simpleName.orEmpty()
    }
}

/**
 * Remembers and synchronizes a [SessionReviewMenuController] with menu visibility, connection recovery,
 * and pending `persona_session_review` card changes so `running == true` never gets stuck.
 */
@Composable
internal fun rememberSessionReviewMenuController(
    session: Session?,
    reviewApi: ReviewApi?,
    menuOpen: Boolean,
    connection: ConnectionState?,
    pendingInteractions: List<Interaction>,
    readOnly: Boolean,
    features: Set<String> = LocalHubFeatures.current,
): SessionReviewMenuController? {
    val eligible = SESSION_REVIEW_FEATURE in features &&
        session != null &&
        !session.assistant &&
        reviewApi != null &&
        !readOnly
    val scope = rememberCoroutineScope()
    val resources = LocalResources.current
    val controller = remember(reviewApi, scope) {
        reviewApi?.let { SessionReviewMenuController(it, scope) }
    }
    val sessionKey = session?.key
    val online = connection == null || connection == ConnectionState.Online
    val pendingReviewIds = remember(sessionKey, pendingInteractions) {
        if (sessionKey == null) {
            emptyList()
        } else {
            pendingInteractions
                .filter { it.sessionKey == sessionKey && it.isSessionReview }
                .map { "${it.id}:${it.createdAt.orEmpty()}" }
        }
    }
    var previousReviewIds by remember(sessionKey) { mutableStateOf(pendingReviewIds) }

    LaunchedEffect(eligible, sessionKey, menuOpen, online, controller) {
        if (eligible && sessionKey != null && menuOpen && online && controller != null) {
            controller.refresh(sessionKey, resources)
        }
    }
    LaunchedEffect(eligible, sessionKey, online, controller) {
        if (eligible && sessionKey != null && online && controller != null) {
            if (controller.stateFor(sessionKey)?.running == true || controller.errorFor(sessionKey) != null) {
                controller.refresh(sessionKey, resources)
            }
        }
    }
    LaunchedEffect(eligible, sessionKey, pendingReviewIds, online, controller) {
        val changed = pendingReviewIds != previousReviewIds
        previousReviewIds = pendingReviewIds
        if (changed && eligible && sessionKey != null && online && controller != null) {
            if (controller.stateFor(sessionKey)?.running == true || controller.loadedKey == sessionKey) {
                controller.refresh(sessionKey, resources)
            }
        }
    }
    return if (eligible) controller else null
}

/** Builds `"Review this work"` and conditional `"Review with…"` actions for [ChatActionsSheet]. */
@Composable
internal fun sessionReviewMenuActions(
    session: Session?,
    controller: SessionReviewMenuController?,
    pendingInteractions: List<Interaction>,
    online: Boolean,
    onNotice: (String) -> Unit,
    onOpenPicker: () -> Unit,
): List<JAction> {
    if (session == null || controller == null) return emptyList()
    val resources = LocalResources.current
    val feedback = LocalAppFeedback.current
    val key = session.key
    val sessionPending = remember(key, pendingInteractions) {
        pendingInteractions.filter { it.sessionKey == key }
    }
    val reviewState = controller.stateFor(key)
    val checkFailed = controller.isCheckFailed(key)
    val checking = controller.isChecking(key)
    val starting = controller.isStarting(key)
    val sourceBusy = SessionReviewPresentation.isSourceBusy(session, sessionPending, starting = starting)
    // Never render unexpected GET status-check error strings as menu items (#26541, #26611).
    // When not_git_repo is reported, show a calm disabled requirement; when a status check fails
    // unexpectedly, leave the action available so an explicit tap reports any real start failure.
    val detail: String? = when {
        starting -> stringResource(R.string.chat_session_review_starting)
        sourceBusy -> stringResource(R.string.chat_session_review_busy)
        !online -> null
        checking -> stringResource(R.string.chat_session_review_checking)
        reviewState?.notGitRepo == true -> stringResource(R.string.chat_session_review_not_git)
        reviewState == null && checkFailed -> null
        reviewState == null -> stringResource(R.string.chat_session_review_checking)
        reviewState.running -> stringResource(R.string.chat_session_review_running)
        !reviewState.hasChanges -> stringResource(R.string.chat_session_review_no_change)
        else -> null
    }
    val enabled = online && detail == null
    val emitNotice: (String) -> Unit = { message ->
        if (feedback?.notice(message) != true) onNotice(message)
    }
    val primary = JAction(
        label = stringResource(R.string.chat_session_review_this_work),
        icon = PersonaIcons.pullRequest,
        enabled = enabled,
        subtitle = detail,
        onClick = {
            controller.startReview(key, SessionReviewRequest(), resources, emitNotice)
        },
    )
    if (!enabled || !SessionReviewPresentation.showReviewerPicker(reviewState)) {
        return listOf(primary)
    }
    val picker = JAction(
        label = stringResource(R.string.chat_session_review_with),
        icon = PersonaIcons.pullRequest,
        enabled = true,
        onClick = onOpenPicker,
    )
    return listOf(primary, picker)
}

/** Hosts [SessionReviewPickerSheet] and forwards reviewer selection to [controller] with user feedback. */
@Composable
internal fun SessionReviewPickerHost(
    session: Session?,
    controller: SessionReviewMenuController?,
    open: Boolean,
    onDismiss: () -> Unit,
    onNotice: (String) -> Unit,
) {
    if (!open || session == null || controller == null) return
    val reviewState = controller.stateFor(session.key) ?: return
    val resources = LocalResources.current
    val feedback = LocalAppFeedback.current
    SessionReviewPickerSheet(
        session = session,
        state = reviewState,
        onPick = { option ->
            controller.startReview(
                key = session.key,
                request = SessionReviewRequest(launcher = option.launcher),
                resources = resources,
                onNotice = { message -> if (feedback?.notice(message) != true) onNotice(message) },
            )
        },
        onDismiss = onDismiss,
    )
}

/** Bottom sheet listing heterogeneous read-only reviewers offered by the hub for [session]. */
@Composable
internal fun SessionReviewPickerSheet(
    session: Session,
    state: SessionReviewStateResponse,
    onPick: (SessionReviewOption) -> Unit,
    onDismiss: () -> Unit,
) {
    val defaultLauncher = state.defaultLauncher?.trim().orEmpty()
    JSheet(
        onDismiss = onDismiss,
        title = stringResource(R.string.chat_session_review_picker_title),
        scrollable = true,
    ) {
        Column(Modifier.fillMaxWidth().testTag("session-review-picker")) {
            state.reviewers.forEach { option ->
                val isDefault = defaultLauncher.isNotEmpty() && option.launcher.trim() == defaultLauncher
                JRow(
                    title = option.label.ifBlank { option.launcher },
                    modifier = Modifier.testTag("session-review-option-${option.launcher}"),
                    leadingIcon = PersonaIcons.pullRequest,
                    trailing = if (isDefault) {
                        { JTag(stringResource(R.string.chat_session_review_default_tag), Tone.Neutral) }
                    } else {
                        null
                    },
                    chevron = false,
                    onClick = {
                        onDismiss()
                        onPick(option)
                    },
                )
            }
        }
    }
}
