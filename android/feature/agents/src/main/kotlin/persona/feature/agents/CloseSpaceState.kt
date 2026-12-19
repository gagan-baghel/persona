package persona.feature.agents

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import persona.core.contracts.Session
import persona.core.contracts.api.AgentOperations
import persona.core.contracts.api.SPACE_CLOSE_MAX_AGENTS
import persona.core.contracts.api.SPACE_CLOSE_UNDO_WINDOW_MS
import persona.core.contracts.api.SpaceCloseErrorKind
import persona.core.contracts.api.SpaceCloseException
import persona.core.contracts.api.SpaceClosePreview
import persona.core.contracts.api.SpaceClosePreviewRequest
import persona.core.contracts.api.SpaceCloseResult
import persona.core.designsystem.FeedbackStyle
import persona.core.designsystem.UiText
import persona.core.designsystem.operationFeedback
import persona.core.domain.sort.AgentSpace
import java.time.Instant

private val CLOSE_SPACE_ENGINE_KINDS = setOf("herdr", "herdr-core", "orca", "tern", "paseo", "rex")

/** Target space for a guarded Close Space operation (#19208, docs/protocol/protocol.md "Close a space"). */
internal data class CloseSpaceTarget(
    val machineId: String,
    val name: String,
    val sessions: List<String>,
    val workspaceId: String? = null,
    val kind: String? = null,
) {
    val previewRequest: SpaceClosePreviewRequest
        get() = SpaceClosePreviewRequest(sessions = sessions, workspaceId = workspaceId, kind = kind)
}

/**
 * Resolves the Close Space target for [space] against the complete unfiltered session inventory [allSessions].
 * Always includes every live non-assistant, non-archived, non-deleted Agent belonging to [workspaceId] on the same
 * computer (even when pinned or filtered out of the visible group), so the hub does not refuse with `409 space_changed`.
 */
internal fun buildCloseSpaceTarget(space: AgentSpace, allSessions: List<Session>): CloseSpaceTarget? {
    val spaceSessions = space.members.map { it.session }
    val workspaceId = if (space.looseFolder != null) {
        null
    } else {
        spaceSessions.firstNotNullOfOrNull { it.workspaceId?.takeIf(String::isNotBlank) }
            ?: space.orderId.takeIf { it.isNotEmpty() && it != "-" }
    }
    val ids = linkedSetOf<String>()
    for (session in spaceSessions) {
        if (!session.assistant && !session.archived && !session.deleted && session.sessionId.isNotBlank()) {
            ids.add(session.sessionId)
        }
    }
    val others = mutableListOf<Session>()
    if (workspaceId != null) {
        for (session in allSessions) {
            if (session.machineId != space.machineId) continue
            if (!session.isLive || session.assistant || session.archived || session.deleted) continue
            if (session.workspaceId != workspaceId && session.spaceId != workspaceId) continue
            if (session.sessionId.isNotBlank() && ids.add(session.sessionId)) {
                others += session
            }
        }
    }
    if (ids.isEmpty()) return null
    val kind = workspaceId?.let { closeSpaceKind(spaceSessions + others) }
    return CloseSpaceTarget(
        machineId = space.machineId,
        name = space.name,
        sessions = ids.toList(),
        workspaceId = workspaceId,
        kind = kind,
    )
}

/**
 * Rebuilds a target against a freshly synced session list before refreshing a preview (for example after
 * `409 space_changed` when another live Agent joined the workspace).
 */
internal fun rebuildCloseSpaceTarget(previous: CloseSpaceTarget, allSessions: List<Session>): CloseSpaceTarget {
    if (allSessions.isEmpty()) return previous
    val onMachine = allSessions.filter {
        it.machineId == previous.machineId && !it.assistant && !it.archived && !it.deleted && it.sessionId.isNotBlank()
    }
    val workspaceId = previous.workspaceId
    if (workspaceId != null) {
        val byId = onMachine.associateBy { it.sessionId }
        val ids = linkedSetOf<String>()
        val matched = mutableListOf<Session>()
        for (id in previous.sessions) {
            val row = byId[id]
            if (row != null) {
                if (ids.add(row.sessionId)) matched += row
            }
        }
        for (row in onMachine) {
            if (!row.isLive) continue
            if (row.workspaceId != workspaceId && row.spaceId != workspaceId) continue
            if (ids.add(row.sessionId)) matched += row
        }
        val sessions = if (ids.isNotEmpty()) ids.toList() else previous.sessions
        val kind = closeSpaceKind(matched) ?: previous.kind
        return previous.copy(sessions = sessions, kind = kind)
    }
    val present = onMachine.map { it.sessionId }.toSet()
    val kept = previous.sessions.filter { it in present }
    return previous.copy(sessions = kept.ifEmpty { previous.sessions })
}

/** Picks the terminal engine kind across [sessions], preferring known engine kinds over companion/runtime kinds. */
internal fun closeSpaceKind(sessions: List<Session>): String? =
    sessions.firstNotNullOfOrNull { it.spaceKind?.takeIf { kind -> kind in CLOSE_SPACE_ENGINE_KINDS } }
        ?: sessions.firstNotNullOfOrNull { it.spaceKind?.takeIf(String::isNotBlank) }

/** Active 10-minute Undo offer kept across screen navigation for the current pairing scope. */
internal data class PendingSpaceCloseUndo(
    val machineId: String,
    val spaceName: String,
    val undoToken: String,
    val expiresAtMillis: Long,
    val message: UiText,
    val partial: Boolean,
    val undoing: Boolean = false,
)

/** Lifecycle state of the Close Space preview and confirmation sheet. */
internal sealed interface CloseSpacePhase {
    data object Loading : CloseSpacePhase
    data class Preview(val preview: SpaceClosePreview, val confirming: Boolean = false) : CloseSpacePhase
    data class Partial(val result: SpaceCloseResult) : CloseSpacePhase
    data class Error(val message: UiText, val needsFreshPreview: Boolean, val canRetry: Boolean) : CloseSpacePhase
}

/**
 * Per-pairing state that outlives a sheet or space screen: cached full-device access per computer and the active
 * 10-minute Undo token. Keyed by pairing scope so switching hubs drops stale tokens.
 */
internal class CloseSpaceRegistry(
    private val calls: CoroutineScope,
    private val nowMillis: () -> Long = System::currentTimeMillis,
) {
    private val _access = MutableStateFlow<Map<String, Boolean>>(emptyMap())
    val access: StateFlow<Map<String, Boolean>> = _access.asStateFlow()

    private val _pendingUndo = MutableStateFlow<PendingSpaceCloseUndo?>(null)
    val pendingUndo: StateFlow<PendingSpaceCloseUndo?> = _pendingUndo.asStateFlow()

    private val asking = mutableSetOf<String>()
    private var expiryJob: Job? = null

    /** Probes once per computer whether this device holds full-device access (`role == "full"`). */
    fun ensureAccess(api: AgentOperations, machineId: String) {
        if (machineId in _access.value || !asking.add(machineId)) return
        calls.launch {
            try {
                val full = api.fullDeviceAccess(machineId)
                _access.update { it + (machineId to full) }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: Exception) {
                _access.update { it + (machineId to false) }
            } finally {
                asking -= machineId
            }
        }
    }

    fun recordUndo(undo: PendingSpaceCloseUndo) {
        val remaining = undo.expiresAtMillis - nowMillis()
        if (remaining <= 0L) {
            clearUndo()
            return
        }
        _pendingUndo.value = undo
        expiryJob?.cancel()
        expiryJob = calls.launch {
            delay(remaining)
            if (_pendingUndo.value?.undoToken == undo.undoToken && !_pendingUndo.value!!.undoing) {
                _pendingUndo.value = null
            }
        }
    }

    fun dismissUndo() {
        if (_pendingUndo.value?.undoing == true) return
        clearUndo()
    }

    private fun clearUndo() {
        expiryJob?.cancel()
        expiryJob = null
        _pendingUndo.value = null
    }

    /** Executes `{undo_token}` at most once, refreshes the session list, and reports the localized outcome. */
    fun undo(
        api: AgentOperations,
        onRestored: () -> Unit,
        onRefresh: () -> Unit,
        onNotify: (UiText, FeedbackStyle) -> Unit,
    ) {
        val current = _pendingUndo.value ?: return
        if (current.undoing) return
        if (current.expiresAtMillis <= nowMillis()) {
            clearUndo()
            onNotify(UiText.Res(R.string.agents_close_space_undo_expired), FeedbackStyle.Error)
            return
        }
        _pendingUndo.value = current.copy(undoing = true)
        calls.launch {
            try {
                val result = api.undoSpaceClose(current.machineId, current.undoToken)
                clearUndo()
                onRestored()
                onRefresh()
                if (result.failed.isEmpty()) {
                    onNotify(UiText.Res(R.string.agents_close_space_undone), FeedbackStyle.Success)
                } else {
                    onNotify(UiText.Res(R.string.agents_close_space_undo_partial), FeedbackStyle.Error)
                }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: SpaceCloseException) {
                clearUndo()
                onRefresh()
                val text = if (error.kind == SpaceCloseErrorKind.UndoExpired) {
                    UiText.Res(R.string.agents_close_space_undo_expired)
                } else {
                    error.serverMessage?.let(UiText::Plain) ?: UiText.Res(R.string.agents_close_space_undo_failed)
                }
                onNotify(text, FeedbackStyle.Error)
            } catch (_: Exception) {
                clearUndo()
                onRefresh()
                onNotify(UiText.Res(R.string.agents_close_space_undo_failed), FeedbackStyle.Error)
            }
        }
    }

    companion object {
        private val registries = mutableMapOf<String, CloseSpaceRegistry>()
        private val processCalls by lazy { CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate) }

        fun of(scope: String): CloseSpaceRegistry = synchronized(registries) {
            registries.getOrPut(scope) { CloseSpaceRegistry(processCalls) }
        }
    }
}

/** Parses RFC 3339 `undo_expires_at`, falling back to [nowMillis] + 10 minutes. */
internal fun parseSpaceCloseUndoExpiry(expiresAt: String?, nowMillis: Long): Long {
    val parsed = expiresAt?.takeIf(String::isNotBlank)?.let {
        runCatching { Instant.parse(it).toEpochMilli() }.getOrNull()
    }
    return parsed ?: (nowMillis + SPACE_CLOSE_UNDO_WINDOW_MS)
}

/** Chooses the summary message after confirmation finishes. */
internal fun closeSpaceDoneMessage(
    result: SpaceCloseResult,
    preview: SpaceClosePreview,
    incomplete: Boolean,
): UiText = when {
    incomplete -> UiText.Res(R.string.agents_close_space_partial)
    preview.workspace?.action == "keep" || result.workspace?.action == "keep" ->
        UiText.Res(R.string.agents_close_space_sessions_done)
    else -> UiText.Res(R.string.agents_close_space_done)
}

/** Maps a preview or confirm failure to a recoverable or terminal [CloseSpacePhase.Error]. */
internal fun mapSpaceCloseFailure(error: Throwable, confirming: Boolean): CloseSpacePhase.Error = when (error) {
    is SpaceCloseException -> when (error.kind) {
        SpaceCloseErrorKind.AgentBusy -> CloseSpacePhase.Error(
            message = error.serverMessage?.let(UiText::Plain) ?: UiText.Res(R.string.agents_close_space_error_busy),
            needsFreshPreview = true,
            canRetry = true,
        )
        SpaceCloseErrorKind.SpaceChanged -> CloseSpacePhase.Error(
            message = error.serverMessage?.let(UiText::Plain) ?: UiText.Res(R.string.agents_close_space_error_changed),
            needsFreshPreview = true,
            canRetry = true,
        )
        SpaceCloseErrorKind.PreviewExpired -> CloseSpacePhase.Error(
            message = error.serverMessage?.let(UiText::Plain) ?: UiText.Res(R.string.agents_close_space_error_expired),
            needsFreshPreview = true,
            canRetry = true,
        )
        SpaceCloseErrorKind.Forbidden -> CloseSpacePhase.Error(
            message = UiText.Res(R.string.agents_close_space_forbidden),
            needsFreshPreview = false,
            canRetry = false,
        )
        SpaceCloseErrorKind.Unsupported -> CloseSpacePhase.Error(
            message = UiText.Res(R.string.agents_close_space_unavailable),
            needsFreshPreview = false,
            canRetry = false,
        )
        SpaceCloseErrorKind.UndoExpired, SpaceCloseErrorKind.Other -> CloseSpacePhase.Error(
            message = error.serverMessage?.let(UiText::Plain)
                ?: UiText.Res(if (confirming) R.string.agents_close_space_unconfirmed else R.string.agents_close_space_failed),
            needsFreshPreview = false,
            canRetry = true,
        )
    }
    else -> CloseSpacePhase.Error(
        message = if (confirming) UiText.Res(R.string.agents_close_space_unconfirmed) else operationFeedback(error).text,
        needsFreshPreview = false,
        canRetry = true,
    )
}

/**
 * State machine for one Close Space dialog flow: preview -> confirm -> 10-minute Undo offer (or partial result /
 * recoverable re-preview on 409/410).
 */
internal class CloseSpaceController(
    initialTarget: CloseSpaceTarget,
    private val api: AgentOperations,
    private val registry: CloseSpaceRegistry,
    private val scope: CoroutineScope,
    private val readSessions: () -> List<Session>,
    private val onRefresh: () -> Unit,
    private val onOfferUndo: (PendingSpaceCloseUndo) -> Unit,
    private val onNotify: (UiText, FeedbackStyle) -> Unit,
    private val onClosed: () -> Unit,
    private val nowMillis: () -> Long = System::currentTimeMillis,
) {
    var target: CloseSpaceTarget = initialTarget
        private set

    private val _phase = MutableStateFlow<CloseSpacePhase>(CloseSpacePhase.Loading)
    val phase: StateFlow<CloseSpacePhase> = _phase.asStateFlow()

    private var previewJob: Job? = null
    private var confirmJob: Job? = null

    val isConfirming: Boolean
        get() = (_phase.value as? CloseSpacePhase.Preview)?.confirming == true

    /** Loads a preview (optionally rebuilding [target] from latest sessions after a 409/410 conflict). */
    fun loadPreview(rebuildTarget: Boolean = false) {
        if (isConfirming) return
        previewJob?.cancel()
        if (rebuildTarget) {
            onRefresh()
            target = rebuildCloseSpaceTarget(target, readSessions())
        }
        if (target.sessions.isEmpty()) {
            _phase.value = CloseSpacePhase.Error(
                message = UiText.Res(R.string.agents_close_space_empty),
                needsFreshPreview = false,
                canRetry = false,
            )
            return
        }
        if (target.sessions.size > SPACE_CLOSE_MAX_AGENTS) {
            _phase.value = CloseSpacePhase.Error(
                message = UiText.Res(R.string.agents_close_space_limit_reached, listOf(SPACE_CLOSE_MAX_AGENTS)),
                needsFreshPreview = false,
                canRetry = false,
            )
            return
        }
        _phase.value = CloseSpacePhase.Loading
        previewJob = scope.launch {
            try {
                val preview = api.previewSpaceClose(target.machineId, target.previewRequest)
                _phase.value = CloseSpacePhase.Preview(preview)
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                _phase.value = mapSpaceCloseFailure(error, confirming = false)
            }
        }
    }

    /** Confirms the current ready preview using its single-use token. */
    fun confirm() {
        val current = _phase.value as? CloseSpacePhase.Preview ?: return
        val token = current.preview.token?.takeIf(String::isNotBlank) ?: return
        if (!current.preview.ready || current.confirming) return
        _phase.value = current.copy(confirming = true)
        confirmJob?.cancel()
        confirmJob = scope.launch {
            try {
                val result = api.confirmSpaceClose(target.machineId, token)
                val incomplete = result.isIncomplete(current.preview)
                val message = closeSpaceDoneMessage(result, current.preview, incomplete)
                val style = if (incomplete) FeedbackStyle.Info else FeedbackStyle.Success
                val undoToken = result.undoToken?.takeIf(String::isNotBlank)
                val now = nowMillis()
                val expiresAt = parseSpaceCloseUndoExpiry(result.undoExpiresAt, now)
                onRefresh()
                if (undoToken != null && expiresAt > now) {
                    val pending = PendingSpaceCloseUndo(
                        machineId = target.machineId,
                        spaceName = target.name,
                        undoToken = undoToken,
                        expiresAtMillis = expiresAt,
                        message = message,
                        partial = incomplete,
                    )
                    registry.recordUndo(pending)
                    onOfferUndo(pending)
                } else {
                    onNotify(message, style)
                }
                if (incomplete) {
                    _phase.value = CloseSpacePhase.Partial(result)
                } else {
                    onClosed()
                }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                val mapped = mapSpaceCloseFailure(error, confirming = true)
                if (!mapped.needsFreshPreview) onRefresh()
                _phase.value = mapped
            }
        }
    }
}
