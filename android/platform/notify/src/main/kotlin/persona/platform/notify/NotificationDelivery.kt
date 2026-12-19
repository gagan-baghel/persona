package persona.platform.notify

import persona.core.contracts.GroupKeys
import persona.core.contracts.Interaction
import persona.core.contracts.InteractionEvent
import persona.core.contracts.InteractionResolvedEvent
import persona.core.contracts.NotifyEvent
import persona.core.contracts.ServerEvent
import persona.core.contracts.SessionKey
import persona.core.contracts.api.DeviceNotificationPreferences
import persona.core.contracts.api.DoneNotification
import persona.core.contracts.api.InteractionCenter
import persona.core.contracts.api.SessionsRepository
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.buffer
import kotlinx.coroutines.flow.filter
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.delay
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.withTimeout
import kotlinx.coroutines.withTimeoutOrNull
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import java.time.Instant

private const val NOTIFICATION_TIMEOUT_MS = 8_000L
private const val NOTIFICATION_RETRIES = 2

/**
 * The events [NotificationDelivery.accept] acts on, taken off the hub's event flow at once and handed on in order (#4038).
 * The merged event flow has no buffer: `emit` returns only after every subscriber took the event, so a subscriber busy
 * with one (accept reads the preferences and the cards over the network) held up every other live event, chat
 * streaming included, until it was done.
 */
internal fun Flow<ServerEvent>.notificationEvents(): Flow<ServerEvent> =
    filter { it is NotifyEvent || it is InteractionEvent || it is InteractionResolvedEvent }.buffer(64)

/**
 * The resident service's delivery loop over the hub's events ([HubService]): a notice given up on goes to [failed] and the
 * next one is still delivered. Only this loop's own cancellation ends it; a callee's `CancellationException` (a preferences
 * lookup whose route was replaced: "Pairing changed") is one failed notice (#28878).
 */
internal suspend fun Flow<ServerEvent>.deliverTo(delivery: NotificationDelivery, failed: (Exception) -> Unit) =
    notificationEvents().collect { event ->
        try {
            delivery.accept(event)
        } catch (failure: Exception) {
            if (failure is CancellationException) currentCoroutineContext().ensureActive()
            failed(failure)
        }
    }

internal class NotificationReceipts {
    private val mutex = Mutex()
    private val handled = mutableMapOf<String?, LinkedHashSet<String>>()

    /**
     * Runs [handle] until it reports the notice handled, at most [NOTIFICATION_RETRIES] more times, each try bounded. A
     * notice without a delivery id (a hub or socket without per-device replay) is never sent again, so it is retried just
     * the same: preferences are not ready while every reconnect picks its route (#28878). Only one with an id is
     * deduplicated and acknowledged.
     */
    suspend fun deliver(id: String?, acknowledge: (String) -> Boolean, handle: suspend () -> Boolean) {
        for (attempt in 0..NOTIFICATION_RETRIES) {
            if (attempt > 0) delay(250L shl (attempt - 1))
            try {
                if (id.isNullOrEmpty()) {
                    if (withTimeoutOrNull(NOTIFICATION_TIMEOUT_MS) { handle() } == true) return
                    continue
                }
                val complete = mutex.withLock {
                    val recent = handled.getOrPut(GroupKeys.namespaceOf(id)) { linkedSetOf() }
                    if (id !in recent) {
                        withTimeoutOrNull(NOTIFICATION_TIMEOUT_MS) {
                            if (handle()) {
                                recent.add(id)
                                if (recent.size > 512) recent.remove(recent.first())
                            }
                        }
                        if (id !in recent) return@withLock false
                    }
                    acknowledge(id)
                }
                if (complete) return
            } catch (failure: Exception) {
                // This delivery's own cancellation ends it; a timeout or a callee's cancellation is one failed try.
                if (failure is CancellationException) currentCoroutineContext().ensureActive()
                if (attempt == NOTIFICATION_RETRIES) throw failure
            }
        }
    }
}

/** Live alerts require hub-approved notify events; [catchUp] is the bounded fallback when no live service can run. */
internal class NotificationDelivery(
    private val interactions: InteractionCenter,
    private val sessions: SessionsRepository,
    private val suppressed: (SessionKey) -> Boolean,
    /** Catch-up supplies its own hub group's preferences; live passes null so Notifier rechecks the current setting. */
    private val postInteraction: (Interaction, Boolean, DeviceNotificationPreferences?) -> Unit,
    /** Only the default of [postWithPreferences]: every notice is built with the preferences delivery checked. */
    postNotify: (NotifyEvent) -> Unit,
    private val retract: (String) -> Unit,
    private val preferences: suspend () -> DeviceNotificationPreferences? = { DeviceNotificationPreferences() },
    private val notified: () -> Set<String> = { emptySet() },
    private val desktopOnline: (String) -> Boolean? = { null },
    private val now: () -> Instant = Instant::now,
    private val catchUpPreferences: suspend () -> Map<String?, DeviceNotificationPreferences> = {
        preferences()?.let { mapOf<String?, DeviceNotificationPreferences>(null to it) }.orEmpty()
    },
    /** Only notifications showing now, not the delivered/dismissed history used to suppress a second arrival. */
    private val showing: () -> Set<String> = notified,
    private val retractOccurrence: ((String, String) -> Unit)? = null,
    private val notifiedOccurrences: () -> Map<String, String?> = { emptyMap() },
    private val receipts: NotificationReceipts = NotificationReceipts(),
    private val acknowledge: (String) -> Boolean = { false },
    private val groupPreferences: suspend (String?) -> DeviceNotificationPreferences? = { preferences() },
    private val postWithPreferences: (NotifyEvent, DeviceNotificationPreferences) -> Unit = { event, _ -> postNotify(event) },
) {
    private fun retractCard(id: String, createdAt: String?) {
        if (createdAt != null && retractOccurrence != null) retractOccurrence.invoke(id, createdAt) else retract(id)
    }

    suspend fun accept(event: ServerEvent) {
        // A notify is in no snapshot a refetch reads: [receipts] bounds each try and retries it.
        if (event is NotifyEvent) acceptOnce(event)
        else withTimeout(NOTIFICATION_TIMEOUT_MS) { acceptOnce(event) }
    }

    private suspend fun acceptOnce(event: ServerEvent) {
        when (event) {
            is InteractionResolvedEvent -> retractCard(event.id, event.createdAt)
            is InteractionEvent -> {
                // A current snapshot is not a new arrival. Only redraw a notification this device already delivered,
                // with the server's latest deadline and without notifying again for an unseen card.
                if (event.interaction.isDisplayMirror || event.interaction.isSupervisorHeld || !event.interaction.canClarify || event.interaction.id !in showing()) return
                interactions.refresh()
                val current = interactions.pending.value.firstOrNull { it.id == event.interaction.id } ?: return
                if (current.isSupervisorHeld) return
                if (NotificationPolicy.expired(current)) { retractCard(current.id, current.createdAt); return }
                val session = current.sessionKey.takeIf { it.machineId.isNotBlank() && it.sessionId.isNotBlank() }
                if (session == null || !suppressed(session)) postInteraction(current, false, null)
            }
            is NotifyEvent -> receipts.deliver(event.deliveryId, acknowledge) {
                val session = NotificationPolicy.session(event)
                if (session != null && (suppressed(session) || quiet(session))) return@deliver true
                if (event.kind != "interaction" && NotificationPolicy.channel(event) == null) return@deliver true
                val deliveryId = event.deliveryId
                val settings = if (deliveryId == null) preferences() else groupPreferences(GroupKeys.namespaceOf(deliveryId))
                if (settings == null) return@deliver false
                if ((event.kind == "interaction" || event.kind == "alert" || event.kind == "reply") && !settings.input) return@deliver true
                if (event.kind == "done" && settings.done == DoneNotification.Off) return@deliver true
                // Long/Always and session mute/seen suppression remain the hub's decision.
                if (session != null && event.kind != "assistant" && sessions.sessions.value.none { it.key == session }) sessions.refresh()
                if (event.kind == "interaction") {
                    val id = event.interactionId ?: return@deliver true
                    interactions.refresh()
                    // A card outside any session (`personad ask` in a plain terminal, #4515) has an empty session id: it
                    // is found by the event's own ids, and with no conversation of its own to be looking at, never held back.
                    val key = SessionKey(event.machineId, event.sessionId)
                    val ix = interactions.pending.value.firstOrNull { it.id == id && it.sessionKey == key } ?: return@deliver true
                    if (ix.isDisplayMirror || ix.isSupervisorHeld) return@deliver true
                    if (NotificationPolicy.expired(ix)) { retractCard(id, ix.createdAt); return@deliver true }
                    if (session == null || !suppressed(session)) postInteraction(ix, event.quiet, settings.takeIf { deliveryId != null })
                } else if (session == null || !suppressed(session)) {
                    // Built with the preferences just checked: the binding may be gone again while a route is picked.
                    postWithPreferences(event, settings)
                }
                true
            }
            else -> Unit
        }
    }

    /**
     * Fetches the current pending cards once when Android could not run the resident service. Null preferences and a
     * failed refresh throw so WorkManager retries; no card is treated as absent merely because startup is incomplete.
     */
    suspend fun catchUp() {
        val settings = catchUpPreferences()
        check(settings.isNotEmpty()) { "Notification preferences are not ready" }
        if (settings.values.none { it.input }) return
        sessions.refresh()
        interactions.refresh()
        val currentTime = now()
        val pending = interactions.pending.value.filterNot { it.isDisplayMirror || it.isSupervisorHeld }.map { ix ->
            ix to checkNotNull(settings[GroupKeys.namespaceOf(ix.machineId)]) {
                "Notification preferences are not ready for the request's hub group"
            }
        }
        val alreadyNotified = notified()
        val occurrences = notifiedOccurrences()
        val pendingIds = pending.mapTo(HashSet()) { it.first.id }
        // A resolved occurrence clears only its own alert and history, never a same-ID replacement's.
        ((alreadyNotified + occurrences.keys) - pendingIds).forEach { retractCard(it, occurrences[it]) }
        pending.forEach { (ix, groupSettings) ->
            if (NotificationPolicy.expired(ix, currentTime)) {
                retractCard(ix.id, ix.createdAt)
                return@forEach
            }
            val delivered = if (ix.createdAt != null && occurrences.isNotEmpty()) occurrences[ix.id] == ix.createdAt else ix.id in alreadyNotified
            if (
                !groupSettings.input ||
                delivered ||
                (ix.manager ?: "assistant") in groupSettings.mutedManagers.orEmpty()
            ) return@forEach
            if (groupSettings.muteWhileDesktop == true && desktopOnline(ix.machineId) == true) return@forEach
            val session = ix.sessionKey.takeIf { it.machineId.isNotBlank() && it.sessionId.isNotBlank() }
            if (session != null && (suppressed(session) || quiet(session))) return@forEach
            postInteraction(ix, NotificationPolicy.hushForCatchUp(groupSettings.quiet, currentTime), groupSettings)
        }
    }

    /** A quiet task's agent (#1731): the hub sends no alert for it; one from an older hub is not shown either. */
    private fun quiet(session: SessionKey) = sessions.sessions.value.any { it.key == session && it.quiet }
}
