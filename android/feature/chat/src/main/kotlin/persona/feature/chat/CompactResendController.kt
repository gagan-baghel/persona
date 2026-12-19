package persona.feature.chat

import android.content.res.Resources
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.Stable
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.launch
import persona.core.contracts.Item
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AssistantManagement
import persona.core.contracts.api.AssistantRefused
import persona.core.contracts.api.ChatRepository
import persona.core.contracts.api.MessageSender
import persona.core.designsystem.operationFeedback
import persona.core.domain.lines.ChatLine
import persona.core.domain.sort.canSend
import java.util.UUID

internal enum class CompactResendPhase {
    Idle,
    Compacting,
    Resending,
}

@Immutable
internal data class CompactResendUiState(
    val lineId: String? = null,
    val phase: CompactResendPhase = CompactResendPhase.Idle,
    val errorMessage: String? = null,
) {
    val busy: Boolean get() = phase != CompactResendPhase.Idle
}

/**
 * Coordinates safe "Compact and send again" recovery for `images_too_large` (#13045) and `context_too_long` (#24951):
 * - Caches recent outgoing payloads keyed by `client_msg_id` so exact raw text and images replay without refetching.
 * - Tracks internal `/compact` command IDs separately so they are never mistaken for the user's failed message.
 * - Captures/recovers original payload BEFORE triggering compaction; aborts cleanly if text or images are unavailable.
 * - Waits for compaction settlement (`session.compaction` or terminal working -> post-command boundary -> idle) and
 *   resends only if compaction succeeded and the session remains writable and error-free.
 */
@Stable
internal class CompactResendController(
    private val key: SessionKey,
    private val scope: CoroutineScope,
    private val resources: Resources,
    private val repository: ChatRepository,
    private val sender: MessageSender,
    private val sessionFlow: StateFlow<Session?>,
    private val itemsFlow: StateFlow<List<Item>>,
    private val assistantManagement: () -> AssistantManagement?,
    private val refreshSessions: suspend () -> Unit,
    private val followEnd: () -> Unit,
    private val onNotice: (String) -> Unit,
    private val onOwnSend: ((String, OutgoingPayload) -> Unit)? = null,
    private val uuid: () -> String = { UUID.randomUUID().toString() },
    private val timeoutMs: Long = COMPACTION_WAIT_TIMEOUT_MS,
    private val settleMs: Long = TERMINAL_COMPACTION_SETTLE_MS,
) {
    val uiState = mutableStateOf(CompactResendUiState())

    private val capturedPayloads = LinkedHashMap<String, OutgoingPayload>()
    private val internalCompactIds = LinkedHashSet<String>()
    private var activeJob: Job? = null

    fun recordUserSend(clientMessageId: String, payload: OutgoingPayload) {
        if (clientMessageId.isBlank() || clientMessageId in internalCompactIds) return
        if (capturedPayloads.size >= MAX_CAPTURED_PAYLOADS) {
            val oldest = capturedPayloads.keys.firstOrNull()
            if (oldest != null) capturedPayloads.remove(oldest)
        }
        capturedPayloads[clientMessageId] = payload
    }

    fun discardUserSend(clientMessageId: String) {
        capturedPayloads.remove(clientMessageId)
    }

    fun candidateFor(lines: List<ChatLine>, rawItems: List<Item>, tailErrorId: String): FailedTurnCandidate? =
        failedTurnToResend(lines, rawItems, tailErrorId, internalCompactIds, capturedPayloads)

    fun cancel() {
        activeJob?.cancel()
        activeJob = null
        if (uiState.value.busy) {
            uiState.value = uiState.value.copy(phase = CompactResendPhase.Idle)
        }
    }

    fun clearErrorIfLineChanged(activeLineId: String?) {
        val current = uiState.value
        if (!current.busy && current.lineId != null && current.lineId != activeLineId) {
            uiState.value = CompactResendUiState()
        }
    }

    fun trigger(
        lineId: String,
        mode: CompactResendMode,
        lines: List<ChatLine>,
        rawItems: List<Item>,
        launcher: String? = null,
        model: String? = null,
    ): Boolean {
        if (activeJob?.isActive == true || uiState.value.busy) return false
        val candidate = candidateFor(lines, rawItems, lineId)
        if (!canResendFailedTurn(candidate)) {
            reportFailure(lineId, resources.getString(R.string.chat_compact_resend_unrecoverable))
            return false
        }
        uiState.value = CompactResendUiState(lineId = lineId, phase = CompactResendPhase.Compacting, errorMessage = null)
        activeJob = scope.launch {
            try {
                val resolved = resolveFailedTurnPayload(
                    candidate = candidate,
                    session = key,
                    fetchFullText = { target, item -> repository.fullText(target, item.id) },
                    fetchImage = { target, item -> repository.loadImage(target, item.id) },
                )
                if (resolved is ResolvedPayload.Failed) {
                    val message = resources.getString(
                        when (resolved.reason) {
                            PayloadRecoveryFailure.ImagesUnavailable -> R.string.chat_compact_resend_unrecoverable
                            PayloadRecoveryFailure.TextUnavailable,
                            PayloadRecoveryFailure.Empty,
                            -> R.string.chat_compact_resend_text_unavailable
                        },
                    )
                    reportFailure(lineId, message)
                    return@launch
                }
                val payload = (resolved as ResolvedPayload.Ready).payload

                val compactionResult = when (mode) {
                    CompactResendMode.Assistant -> runAssistantCompaction(lineId)
                    CompactResendMode.ClaudeTerminal,
                    CompactResendMode.Agy,
                    -> runTerminalCompaction(lineId)
                } ?: return@launch

                when (compactionResult.outcome) {
                    CompactionOutcome.Done -> Unit
                    CompactionOutcome.Failed -> {
                        val detail = compactionResult.error?.takeIf(String::isNotBlank)
                        val message = if (detail != null) {
                            resources.getString(R.string.chat_compact_resend_failed_reason, detail)
                        } else {
                            resources.getString(R.string.chat_compact_resend_failed)
                        }
                        reportFailure(lineId, message)
                        return@launch
                    }
                    CompactionOutcome.TimedOut -> {
                        reportFailure(lineId, resources.getString(R.string.chat_compact_resend_timeout))
                        return@launch
                    }
                    CompactionOutcome.Cancelled -> {
                        uiState.value = CompactResendUiState(lineId = lineId, phase = CompactResendPhase.Idle)
                        return@launch
                    }
                }

                // Re-verify session is still idle/writable before sending the captured payload.
                val settledSession = sessionFlow.value
                if (settledSession == null || !settledSession.canSend || settledSession.isUnavailableActivityForCompact()) {
                    reportFailure(lineId, resources.getString(R.string.chat_compact_resend_failed))
                    return@launch
                }

                uiState.value = CompactResendUiState(lineId = lineId, phase = CompactResendPhase.Resending, errorMessage = null)
                val resendId = uuid()
                recordUserSend(resendId, payload)
                onOwnSend?.invoke(resendId, payload)
                try {
                    if (payload.images.isNotEmpty()) {
                        sender.send(key, payload.text, resendId, null, launcher, model, null, payload.images)
                    } else {
                        sender.send(key, payload.text, resendId, null, launcher, model)
                    }
                } catch (cancelled: CancellationException) {
                    discardUserSend(resendId)
                    throw cancelled
                } catch (error: Exception) {
                    discardUserSend(resendId)
                    reportFailure(lineId, operationFeedback(error).text.resolve(resources))
                    return@launch
                }
                followEnd()
                uiState.value = CompactResendUiState()
            } catch (cancelled: CancellationException) {
                uiState.value = CompactResendUiState(lineId = lineId, phase = CompactResendPhase.Idle)
                throw cancelled
            } finally {
                activeJob = null
            }
        }
        return true
    }

    private suspend fun runAssistantCompaction(lineId: String): CompactionResult? {
        val api = assistantManagement()
        if (api == null) {
            reportFailure(lineId, resources.getString(R.string.chat_compact_resend_failed))
            return null
        }
        val before = sessionFlow.value?.compaction
        try {
            api.compactConversation(key)
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (refused: AssistantRefused) {
            reportFailure(lineId, resources.getString(R.string.chat_compact_resend_start_failed, refused.message.orEmpty().ifBlank { refused.code }))
            return null
        } catch (error: Exception) {
            val detail = operationFeedback(error).text.resolve(resources)
            reportFailure(lineId, resources.getString(R.string.chat_compact_resend_start_failed, detail))
            return null
        }
        try {
            refreshSessions()
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            /* Live WebSocket push can still deliver session.compaction updates. */
        }
        return waitForAssistantCompaction(sessionFlow, before, timeoutMs)
    }

    private suspend fun runTerminalCompaction(lineId: String): CompactionResult? {
        val compactId = uuid()
        internalCompactIds += compactId
        val snapshot = snapshotTerminalCompaction(itemsFlow.value, compactId)
        val watcher = TerminalCompactionWatcher(scope, snapshot, sessionFlow, itemsFlow, timeoutMs, settleMs)
        try {
            sender.send(key, COMPACT_COMMAND, compactId)
        } catch (cancelled: CancellationException) {
            watcher.cancel()
            throw cancelled
        } catch (error: Exception) {
            watcher.cancel()
            val detail = operationFeedback(error).text.resolve(resources)
            reportFailure(lineId, resources.getString(R.string.chat_compact_resend_start_failed, detail))
            return null
        }
        watcher.markDelivered()
        return CompactionResult(watcher.await())
    }

    private fun reportFailure(lineId: String, message: String) {
        uiState.value = CompactResendUiState(lineId = lineId, phase = CompactResendPhase.Idle, errorMessage = message)
        onNotice(message)
    }

    private companion object {
        const val MAX_CAPTURED_PAYLOADS = 20
        const val COMPACT_COMMAND = "/compact"
    }
}

@Composable
internal fun rememberChatCompactResend(
    key: SessionKey,
    scope: CoroutineScope,
    resources: Resources,
    repository: ChatRepository,
    sender: MessageSender,
    session: Session?,
    items: List<Item>,
    assistantManagement: AssistantManagement?,
    refreshSessions: suspend () -> Unit,
    followEnd: () -> Unit,
    onNotice: (String) -> Unit,
    onOwnSend: ((String, OutgoingPayload) -> Unit)? = null,
): CompactResendController {
    val sessionFlow = remember(key) { MutableStateFlow(session) }
    val itemsFlow = remember(key) { MutableStateFlow(items) }
    SideEffect {
        sessionFlow.value = session
        itemsFlow.value = items
    }
    val currentManagement = rememberUpdatedState(assistantManagement)
    val currentRefresh = rememberUpdatedState(refreshSessions)
    val currentFollow = rememberUpdatedState(followEnd)
    val currentNotice = rememberUpdatedState(onNotice)
    val currentOwnSend = rememberUpdatedState(onOwnSend)
    val controller = remember(key, scope, resources, repository, sender) {
        CompactResendController(
            key = key,
            scope = scope,
            resources = resources,
            repository = repository,
            sender = sender,
            sessionFlow = sessionFlow,
            itemsFlow = itemsFlow,
            assistantManagement = { currentManagement.value },
            refreshSessions = { currentRefresh.value.invoke() },
            followEnd = { currentFollow.value.invoke() },
            onNotice = { currentNotice.value.invoke(it) },
            onOwnSend = { id, payload -> currentOwnSend.value?.invoke(id, payload) },
        )
    }
    DisposableEffect(controller) {
        onDispose { controller.cancel() }
    }
    return controller
}
