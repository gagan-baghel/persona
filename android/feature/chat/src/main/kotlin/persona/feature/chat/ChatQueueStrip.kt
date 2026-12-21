package persona.feature.chat

import androidx.compose.runtime.*
import android.content.res.Resources
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.res.stringResource
import persona.core.contracts.ImageLimits
import persona.core.contracts.Session
import persona.core.contracts.api.AssistantManagement
import persona.core.contracts.api.ChatActions
import persona.core.contracts.api.hubCodedFailure
import persona.core.designsystem.JAction
import persona.core.designsystem.JActionSheet
import persona.core.designsystem.LocalHubImageLimits
import persona.core.designsystem.LocalPersonaName
import persona.core.designsystem.QueueRelayFeedback
import persona.core.designsystem.QueueRelayFeedbackTone
import persona.core.designsystem.rememberCopy
import persona.core.designsystem.QueueStrip
import persona.core.designsystem.RelayedQueueItem
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.operationFeedback
import persona.core.designsystem.resolve
import persona.core.domain.MessageContext
import persona.core.domain.contextSummary
import persona.core.domain.sort.canEditQueue
import persona.core.domain.sort.canSend
import persona.core.domain.sort.ownQueued
import persona.core.domain.sort.steersQueue
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/** "2 queued · Claude will handle them in order": how many wait, and for whom (iOS QueueStrip's line). */
internal fun queueTitle(count: Int, agent: String, resources: Resources): String =
    resources.getQuantityString(R.plurals.chat_queue_title, count, count, agent)

/**
 * What to put back when one of the user's [own] queued messages is pulled out: every other one of them, in order (an
 * empty list is meaningful). `keep` indexes only the user's own (docs/protocol/protocol.md, POST …/queue).
 */
internal fun queueKeep(own: Int, index: Int): List<Int> = (0 until own).filter { it != index }

/**
 * The `keep` of POST …/queue that moves the message at [index] [step] places (-1 up, 1 down) and re-queues them all in
 * the new order (iOS `QueueOrder.moved`; `docs/protocol/protocol.md`, POST …/queue); null when that is past either end.
 */
internal fun queueMoved(size: Int, index: Int, step: Int): List<Int>? {
    val to = index + step
    if (step == 0 || index !in 0 until size || to !in 0 until size) return null
    return (0 until size).toMutableList().apply { removeAt(index); add(to, index) }
}

/** What a queued message's sheet offers, in iOS's order. */
internal enum class QueueAction { Edit, MoveUp, MoveDown, Copy, Delete }

/**
 * The actions of the message at [index] among the user's [own] ones, each with whether it can be taken there (iOS
 * QueueStrip's menu): Move Up and Move Down only where the queue can be reordered ([steers]) and the user has more than
 * one there, greyed at the ends. A message past [own], relayed from elsewhere, is only copied.
 */
internal fun queueActions(index: Int, own: Int, steers: Boolean, canEdit: Boolean = true): List<Pair<QueueAction, Boolean>> = buildList {
    if (index >= own) { add(QueueAction.Copy to true); return@buildList }
    if (canEdit) add(QueueAction.Edit to true)
    if (canEdit && steers && own > 1) {
        add(QueueAction.MoveUp to (index > 0))
        add(QueueAction.MoveDown to (index < own - 1))
    }
    add(QueueAction.Copy to true)
    if (canEdit) add(QueueAction.Delete to true)
}

/**
 * Its own queued messages can be reordered: honors `capabilities.queue_edit` when declared (such as Cursor ACP),
 * else Claude Code in a terminal pane or a Persona conversation. Only where the phone may send.
 */
internal val Session.reordersQueue: Boolean get() = canEditQueue

/**
 * Its own queued messages can be sent now (`POST …/queue/send-now`): honors `capabilities.queue_send_now` when
 * declared, else Claude Code in a terminal pane or a Persona conversation. Only where the phone may send.
 */
internal val Session.sendsQueueNow: Boolean
    get() = canSend && (capabilities?.queueSendNow ?: (steersQueue || assistant))

/**
 * What a refused Send Now says: the hub's own sentence for a 409 it words in the reader's language (nothing_queued,
 * send_now_…, node_outdated, as iOS shows them), else the app's words for the failure.
 */
internal fun sendNowFailure(error: Throwable, resources: Resources): String {
    val words = hubCodedFailure(error)?.takeIf { it.status == 409 && it.code in SEND_NOW_REFUSALS }
        ?.let { (it as? Throwable)?.message }?.takeIf { it.isNotBlank() && !it.startsWith("HTTP ") }
    return words ?: operationFeedback(error).text.resolve(resources)
}

private val SEND_NOW_REFUSALS = setOf("nothing_queued", "send_now_unsupported", "send_now_unrecognized", "send_now_in_doubt", "node_outdated",
    // A Persona conversation whose Claude Code refused the interrupt.
    "assistant_control_failed")

/**
 * Queue strip (iOS QueueStrip): what was typed while the agent works and not taken yet, right above the composer
 * (folded to its one line until tapped in every style). Tapping a message offers "Take back to edit" (back into the
 * box, after the draft on a new line), "Copy" and "Delete"; for Claude in a terminal pane and Persona's conversations
 * ([reordersQueue]) also "Move up" / "Move down", and the line's "Send now" at one press (#7170, as the web since
 * #7154). TalkBack reads what that confirmation used to say with the button. In Persona's conversation the line
 * names Persona, and the messages relayed from other conversations or the system come last ([ownQueued]), offering
 * only "Copy". Quiet relays say they arrive with the next message. Editing and moving go
 * through the node's session.queue.edit (POST …/queue {keep}): it pulls the whole queue out of the agent and puts the
 * kept ones back in the order given, and answers with what was queued, so a pulled-back message is read from that
 * answer. Send now is POST …/queue/send-now. Only for a session the phone may send to. [initiallyExpanded]: opened from
 * the start (screenshots).
 */
@Composable
internal fun ChatQueueStrip(
    session: Session?,
    actions: ChatActions?,
    composer: ChatComposerState,
    onNotice: (String) -> Unit,
    refresh: suspend () -> Unit,
    initiallyExpanded: Boolean = false,
    imageLimits: ImageLimits = LocalHubImageLimits.current.forAgent(session?.agent),
    onRestoreContexts: (List<ChatLinkContext>) -> Unit = {},
    assistantManagement: AssistantManagement? = null,
    readOnly: Boolean = false,
    online: Boolean = true,
) {
    val queued = session?.queued.orEmpty()
    if (session == null || queued.isEmpty()) return
    val currentImageLimits by rememberUpdatedState(imageLimits)
    val scope = rememberCoroutineScope()
    val copy = rememberCopy()
    val resources = LocalResources.current
    val context = LocalContext.current
    var busy by remember { mutableStateOf(false) }
    val deliveryGuard = remember {
        object {
            var sessionKey = session.key
            var sessionGen = 0L
            var nextToken = 0L
            var activeToken = 0L
        }
    }
    if (deliveryGuard.sessionKey != session.key) {
        deliveryGuard.sessionKey = session.key
        deliveryGuard.sessionGen += 1L
        deliveryGuard.activeToken = 0L
    }
    var deliveringRelays by remember(session.key) { mutableStateOf(false) }
    var relayFeedback by remember(session.key) { mutableStateOf<QueueRelayFeedback?>(null) }
    // The user's own come first; only they are changed (an index past them is a relayed message).
    val own = session.ownQueued
    val snapshotKey = remember(session.key, own, queued) { QueueSnapshotKey(session.key, own, queued) }
    val relaysSummary = remember(session.key, own, queued) { QueuedRelaysSummary.fromRelayedSlice(queued.drop(own)) }
    var optimistic by remember { mutableStateOf(QueueOptimisticState()) }
    var holdTimerJob by remember { mutableStateOf<Job?>(null) }
    // The row picked, with its words: if the queue moves under the open menu (the agent took one), the menu closes.
    var picked by remember { mutableStateOf<Pair<Int, String>?>(null) }
    LaunchedEffect(snapshotKey) {
        picked?.let { (index, text) -> if (queued.getOrNull(index) != text) picked = null }
        val reconciled = optimistic.reconcile(snapshotKey)
        if (reconciled != optimistic) {
            holdTimerJob?.cancel()
            holdTimerJob = null
            optimistic = reconciled
        }
    }
    LaunchedEffect(session.key, relaysSummary.deliverableCount) {
        if (relaysSummary.deliverableCount == 0 && relayFeedback?.tone == QueueRelayFeedbackTone.Positive) {
            relayFeedback = null
        }
    }
    val visibleOwnIndices = optimistic.visibleOwnIndices(snapshotKey)
    val holding = optimistic.isActiveFor(snapshotKey)
    val locked = busy || holding || deliveringRelays
    val enabled = session.canSend && !readOnly && actions != null
    val canEdit = session.capabilities?.queueEdit != false
    val steers = enabled && session.reordersQueue
    val sendsNow = enabled && session.sendsQueueNow
    val canDeliverRelays = canDeliverQuietRelays(
        session = session,
        summary = relaysSummary,
        hasTransport = assistantManagement != null,
        readOnly = readOnly,
        online = online,
    )
    val persona = LocalPersonaName.current.takeIf { session.assistant }
    // One operation at a time; apply optimistic row hiding/reordering at 0ms, roll back on failure, and hold until
    // the hub snapshot changes (session.key / own / queued) or QUEUE_HOLD_MS elapses (Web #17643 / #17656).
    fun operate(
        failed: (Exception) -> String,
        optimisticOrder: List<Int>? = null,
        operation: suspend (ChatActions) -> Boolean,
    ) {
        val service = actions ?: return
        if (locked || !session.canSend) return
        busy = true
        picked = null
        val holdId = optimisticOrder?.let { order ->
            holdTimerJob?.cancel()
            holdTimerJob = null
            val (next, id) = optimistic.begin(snapshotKey, order)
            optimistic = next
            id
        }
        scope.launch {
            var keepHold = false
            try { keepHold = operation(service) }
            catch (e: CancellationException) {
                holdId?.let { optimistic = optimistic.release(it) }
                throw e
            }
            catch (e: Exception) {
                holdId?.let { optimistic = optimistic.release(it) }
                onNotice(failed(e))
            }
            finally {
                if (holdId != null) {
                    if (keepHold && optimistic.hold?.id == holdId) {
                        holdTimerJob?.cancel()
                        holdTimerJob = scope.launch {
                            delay(QUEUE_HOLD_MS)
                            optimistic = optimistic.release(holdId)
                        }
                    } else if (!keepHold) {
                        optimistic = optimistic.release(holdId)
                    }
                }
                try { refresh() } catch (e: CancellationException) { throw e } catch (_: Exception) { }
                busy = false
            }
        }
    }
    val changeFailed = { e: Exception -> resources.getString(R.string.chat_queue_failed, operationFeedback(e).text.resolve(resources)) }
    fun edit(index: Int, delete: Boolean) {
        if (index >= own) return
        val keep = queueKeep(own, index)
        operate(changeFailed, optimisticOrder = keep) { service ->
            val pulled = service.editQueue(session, keep)
            if (delete) { onNotice(resources.getString(R.string.chat_queue_deleted)); return@operate true }
            val taken = pulled.queue.getOrNull(index)
            if (taken == null) { onNotice(resources.getString(R.string.chat_queue_not_found)); return@operate false }
            // A Persona conversation's photos come beside the queue as base64 (the words carry no paths for them): they
            // go back into the draft as photos, and what could not is said (iOS `restoreQueued`).
            val photos = pulled.imagesOf(index)
            val restoredContexts = composer.restoreQueued(taken, photosBeside = photos.size)
            if (restoredContexts.isNotEmpty()) onRestoreContexts(restoredContexts)
            val restored = if (photos.isEmpty()) null else withContext(Dispatchers.IO) {
                restoredPhotos(context, photos, limits = currentImageLimits)
            }
            restored?.let { composer.restorePhotos(it.attachments) }
            onNotice(if (restored != null && restored.lost > 0) resources.getQuantityString(R.plurals.chat_queue_photos_lost, restored.lost, restored.lost)
                else resources.getString(R.string.chat_queue_restored))
            true
        }
    }
    fun move(index: Int, step: Int) {
        val keep = queueMoved(own, index, step) ?: return
        val unchanged = keep.indices.all { queued.getOrNull(keep[it]) == queued.getOrNull(it) }
        operate(changeFailed, optimisticOrder = keep) {
            it.editQueue(session, keep)
            !unchanged
        }
    }
    fun sendNow() {
        val order = sendNowOptimisticOrder(own, isRuntime = session.sourceKind == "runtime")
        operate({ sendNowFailure(it, resources) }, optimisticOrder = order) {
            it.sendQueuedNow(session)
            onNotice(resources.getString(R.string.chat_queue_sent_now))
            true
        }
    }
    fun deliverQuietRelays() {
        val service = assistantManagement ?: return
        if (locked || !canDeliverRelays) return
        val targetKey = session.key
        val targetGen = deliveryGuard.sessionGen
        val token = ++deliveryGuard.nextToken
        deliveryGuard.activeToken = token
        deliveringRelays = true
        picked = null
        fun isCurrentRun() =
            deliveryGuard.sessionKey == targetKey &&
                deliveryGuard.sessionGen == targetGen &&
                deliveryGuard.activeToken == token
        scope.launch {
            try {
                val result = service.deliverQuietRelays(targetKey)
                if (!isCurrentRun()) return@launch
                val feedback = quietRelayDeliveryFeedback(result, resources)
                relayFeedback = feedback
                onNotice(feedback.text)
            } catch (e: CancellationException) {
                throw e
            } catch (_: Exception) {
                if (!isCurrentRun()) return@launch
                val feedback = quietRelayDeliveryFailureFeedback(resources)
                relayFeedback = feedback
                onNotice(feedback.text)
            } finally {
                if (isCurrentRun()) {
                    try { refresh() } catch (e: CancellationException) { throw e } catch (_: Exception) { }
                    deliveringRelays = false
                }
            }
        }
    }
    val sendNowLabel = stringResource(R.string.chat_queue_send_now)
    // What the confirmation used to say, now spoken with the button and not drawn (#7170).
    val sendNowDescription = persona?.let { stringResource(R.string.chat_queue_send_now_message_persona, it) }
        ?: stringResource(R.string.chat_queue_send_now_message)
    val deliverNowLabel = stringResource(R.string.chat_queue_deliver_now)
    val deliverNowBusyLabel = stringResource(R.string.chat_queue_deliver_now_busy)
    val deliverNowDescription = stringResource(R.string.chat_queue_deliver_now_description)
    val photoMark = stringResource(R.string.chat_composer_photo_placeholder)
    val videoMark = stringResource(R.string.chat_composer_video_placeholder)
    val contextLabel: (List<MessageContext>) -> String = { contextSummary(it).resolve(resources) }
    val visibleOwnTexts = visibleOwnIndices.map { queued[it] }
    // Every style says how many photos a Persona message carries under its words (iOS's "N images", from what this phone sent), not as a mark among them.
    val photoCounts = if (persona != null) visibleOwnTexts.map(::composerPhotoCount)
        else emptyList()
    // The owner's own rows and the ones other conversations sent in are separate: since #6394 the latter collapse to
    // one summary line inside QueueStrip instead of spreading over the composer.
    val ownEntries = visibleOwnTexts.mapIndexed { displayIndex, text ->
        val preview = composerMessagePreview(text, if (photoCounts.getOrElse(displayIndex) { 0 } > 0) "" else photoMark, videoMark, contextLabel)
        preview to composerContextNote(text, preview, contextLabel)
    }
    val ownItems = ownEntries.map { it.first }
    val ownNotes = ownEntries.map { it.second }
    val relayedItems = relaysSummary.entries.map { (raw, relay) ->
        val preview = composerMessagePreview(relay?.text ?: raw, photoMark, videoMark, contextLabel)
        val text = relay?.let { resources.getString(R.string.chat_queue_relayed_from, it.source, preview) } ?: preview
        val note = when (relay?.kind) {
            QueuedRelayKind.Quiet -> resources.getString(R.string.chat_queue_relayed_note_no_wake)
            QueuedRelayKind.Deferred -> resources.getString(R.string.chat_queue_relayed_note_deferred)
            QueuedRelayKind.Normal, null ->
                if (relaysSummary.mixedTiming) resources.getString(R.string.chat_queue_relayed_note_normal) else null
        }
        RelayedQueueItem(text, note)
    }
    val relayedSummary = relayedItems.takeIf { it.isNotEmpty() && ownItems.isNotEmpty() }?.let {
        resources.getQuantityString(R.plurals.chat_queue_relayed_summary, it.size, it.size)
    }
    val shownTotal = visibleOwnIndices.size + relayedItems.size
    val title = if (relaysSummary.hasDeliverable) resources.getString(R.string.chat_queue_count, shownTotal)
        else queueTitle(shownTotal, persona ?: session.agentLabel, resources)
    // A new session's queue starts folded across every style, as each chat's does on iOS. The title counts everything waiting;
    // when both own and relayed rows exist, own rows stay editable and the relayed backlog folds behind its summary line
    // (#6394); when only relayed rows exist, opening the outer strip reveals them directly without a second nested fold.
    key(session.key) {
        QueueStrip(title,
            ownItems,
            onItem = { displayIndex ->
                visibleOwnIndices.getOrNull(displayIndex)?.let { realIndex ->
                    queued.getOrNull(realIndex)?.let { picked = realIndex to it }
                }
            }, busy = locked, enabled = enabled,
            sendNow = sendNowLabel.takeIf { sendsNow && visibleOwnIndices.isNotEmpty() },
            sendNowDescription = sendNowDescription.takeIf { sendsNow && visibleOwnIndices.isNotEmpty() }, onSendNow = { sendNow() },
            notes = ownNotes,
            initiallyExpanded = initiallyExpanded, photos = photoCounts,
            relayedItems = relayedItems, relayedSummary = relayedSummary,
            onRelayedItem = { index ->
                val realIndex = own + (index - visibleOwnIndices.size)
                if (realIndex in own until queued.size) picked = realIndex to queued[realIndex]
            },
            deliverRelays = deliverNowLabel.takeIf { canDeliverRelays },
            deliverRelaysBusyLabel = deliverNowBusyLabel.takeIf { canDeliverRelays || deliveringRelays },
            deliverRelaysDescription = deliverNowDescription.takeIf { canDeliverRelays || deliveringRelays },
            deliverRelaysBusy = deliveringRelays,
            relayFeedback = relayFeedback,
            onDeliverRelays = { deliverQuietRelays() })
    }
    val (index, text) = picked ?: return
    val labels = mapOf(
        QueueAction.Edit to stringResource(R.string.chat_queue_edit), QueueAction.MoveUp to stringResource(R.string.chat_queue_move_up),
        QueueAction.MoveDown to stringResource(R.string.chat_queue_move_down), QueueAction.Copy to stringResource(R.string.chat_queue_copy),
        QueueAction.Delete to stringResource(R.string.chat_queue_delete),
    )
    JActionSheet(queueActions(index, own, steers, canEdit = canEdit).map { (action, allowed) ->
        val writes = action != QueueAction.Copy
        JAction(labels.getValue(action), when (action) {
            QueueAction.Edit -> PersonaIcons.edit
            QueueAction.MoveUp -> PersonaIcons.queueUp
            QueueAction.MoveDown -> PersonaIcons.queueDown
            QueueAction.Copy -> PersonaIcons.copy
            QueueAction.Delete -> PersonaIcons.delete
        }, destructive = action == QueueAction.Delete, enabled = allowed && (!writes || (enabled && !locked))) {
            when (action) {
                QueueAction.Edit -> edit(index, delete = false)
                QueueAction.MoveUp -> move(index, -1)
                QueueAction.MoveDown -> move(index, 1)
                QueueAction.Copy -> copy(composerMessageCopyText(text, photoMark, videoMark, contextLabel), null)
                QueueAction.Delete -> edit(index, delete = true)
            }
        }
    }, onDismiss = { picked = null }, title = relayedItems.getOrNull(index - own)?.text ?: composerMessagePreview(text))
}
