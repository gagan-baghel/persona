package persona.feature.inbox

import java.time.Clock
import java.time.Instant
import java.time.LocalDate
import kotlin.math.abs
import persona.core.contracts.AssistantNotificationAck
import persona.core.contracts.AssistantNotificationRecord
import persona.core.contracts.PushIntercept
import persona.core.contracts.parseTime
import persona.core.domain.tasks.HeldPushDestination
import persona.core.domain.tasks.heldPushDestination

/** The two top-level views inside the Inbox segmented switch (`Inbox | History`, #23024). */
enum class InboxTab { Inbox, History }

/** History tab filters (`All · Unhandled · Handled`), with [All] first and no numeric counts. */
enum class InboxHistoryFilter { All, Unhandled, Handled }

/** Load lifecycle for the Inbox History tab. */
enum class InboxHistoryLoadState { Idle, Loading, Ready, Unsupported, Failed }

/**
 * Plain-language reason a held notification or push stayed silent, mapped from wire `held_reason` / `reason`
 * without exposing internal codes (`docs/assistant/inbox.md` "History tab").
 */
enum class HistoryHeldReason {
    NotOwnerAction,
    QuoteUnverified,
    QuoteUsed,
    Briefing,
    Silent,
    Dedup12h,
    FragmentBatch,
    Immersive,
    Quiet,
    DeepDeferred,
    Generic,
    ;

    companion object {
        fun resolve(held: Boolean, reason: String?): HistoryHeldReason? {
            if (!held) return null
            return when (reason?.trim()) {
                "decision_gate_not_owner_action" -> NotOwnerAction
                "decision_gate_quote_unverified" -> QuoteUnverified
                "decision_gate_quote_used" -> QuoteUsed
                "ln_p1_held" -> Briefing
                "ln_p2_silent" -> Silent
                "ln_dedup_12h" -> Dedup12h
                "attn_fragment_batch" -> FragmentBatch
                "attn_immersive_held" -> Immersive
                "attn_quiet_held" -> Quiet
                "attn_deep_deferred" -> DeepDeferred
                else -> Generic
            }
        }
    }
}

/** Where a History entry opens when tapped or via its source button. */
sealed interface InboxHistoryDestination {
    data class Conversation(val machineId: String, val sessionId: String) : InboxHistoryDestination
    data class SourceConversation(val machineId: String, val sessionId: String) : InboxHistoryDestination
    data class Session(val group: String?, val machineId: String, val sessionId: String) : InboxHistoryDestination
    data class Todo(val todoId: String) : InboxHistoryDestination
    data class Url(val url: String) : InboxHistoryDestination
}

/** Pre-derived History row model so composables render without sorting, filtering, or date parsing. */
data class InboxHistoryEntry(
    val id: String,
    val record: AssistantNotificationRecord? = null,
    val intercept: PushIntercept? = null,
    val at: Instant? = null,
    val title: String,
    val summary: String? = null,
    val extraLines: List<String> = emptyList(),
    val sourceLabel: String? = null,
    val isRoutine: Boolean = false,
    val isHandled: Boolean = false,
    val canAck: Boolean = false,
    val heldReason: HistoryHeldReason? = null,
    val destination: InboxHistoryDestination? = null,
) {
    val isHeldPush: Boolean get() = intercept != null && record == null
}

/**
 * Pure domain projection for the Inbox History tab:
 * - Merges `/api/v1/assistant/notifications` with today's `/api/v1/push/intercepts` when push grading is on.
 * - Deduplicates hub intercepts already logged in assistant notifications (120s window).
 * - Excludes pending cards and waiting decisions that belong in Needs you (DESIGN_SYSTEM 3.4, one home per request).
 * - Filters `All · Unhandled · Handled` (held pushes cannot be marked handled and show under `All` only).
 * - Resolves deep-link `focus` IDs (`/notifications/<id>`, `/inbox?view=history&focus=<id>`).
 */
object InboxHistoryLogic {
    private const val DEDUPE_WINDOW_SECONDS = 120L

    private fun trimmed(value: String?): String? = value?.trim()?.takeIf { it.isNotEmpty() }

    private fun oneLine(value: String?): String = value.orEmpty().trim().replace(Regex("\\s+"), " ")

    private fun normalizedReason(value: String?): String = value.orEmpty().trim().lowercase()

    private fun relatedTodoId(relatedKey: String?): String? {
        val related = trimmed(relatedKey) ?: return null
        if (!related.startsWith("todo:")) return null
        val rest = related.removePrefix("todo:")
        return trimmed(rest.substringBefore('@').substringBefore(':'))
    }

    fun destinationFor(
        record: AssistantNotificationRecord,
        defaultMachineId: String? = null,
    ): InboxHistoryDestination? {
        val sessionId = trimmed(record.sessionId)
        val machineId = trimmed(record.machineId) ?: trimmed(defaultMachineId)
        if (sessionId != null && machineId != null) {
            return InboxHistoryDestination.Conversation(machineId, sessionId)
        }
        val originSession = trimmed(record.originSessionId)
        val originMachine = trimmed(record.originMachineId)
        if (originSession != null && originMachine != null) {
            return InboxHistoryDestination.SourceConversation(originMachine, originSession)
        }
        trimmed(record.todoId)?.let { return InboxHistoryDestination.Todo(it) }
        return null
    }

    private fun destinationForIntercept(
        record: PushIntercept,
        knownTodoIds: Set<String>,
    ): InboxHistoryDestination? = when (val target = heldPushDestination(record, knownTodoIds)) {
        is HeldPushDestination.Todo -> InboxHistoryDestination.Todo(target.id)
        is HeldPushDestination.Session -> InboxHistoryDestination.Session(target.group, target.machineId, target.sessionId)
        is HeldPushDestination.Url -> InboxHistoryDestination.Url(target.url)
        null -> null
    }

    fun entriesFromNotifications(
        records: List<AssistantNotificationRecord>,
        defaultMachineId: String? = null,
    ): List<InboxHistoryEntry> {
        val seen = HashSet<String>(records.size)
        val out = ArrayList<InboxHistoryEntry>(records.size)
        for (rec in records) {
            val id = rec.id.trim()
            if (id.isEmpty() || !seen.add(id)) continue
            val title = trimmed(rec.title) ?: trimmed(rec.taskTitle) ?: trimmed(rec.conversationTitle) ?: ""
            val summary = trimmed(rec.body)
            val source = trimmed(rec.taskTitle) ?: trimmed(rec.conversationTitle)
            val sourceLabel = source?.takeIf { it != title }
            out += InboxHistoryEntry(
                id = id,
                record = rec,
                intercept = null,
                at = parseTime(rec.at),
                title = title,
                summary = summary,
                extraLines = emptyList(),
                sourceLabel = sourceLabel,
                isRoutine = rec.kind == "routine_push",
                isHandled = rec.isHandled,
                canAck = true,
                heldReason = HistoryHeldReason.resolve(held = rec.held, reason = rec.heldReason),
                destination = destinationFor(rec, defaultMachineId),
            )
        }
        return sortNewestFirst(out)
    }

    private data class HeldNotificationRef(
        val record: AssistantNotificationRecord,
        val date: Instant,
        val reason: String,
        val title: String,
        val body: String,
    )

    fun merge(
        notifications: List<AssistantNotificationRecord>,
        intercepts: List<PushIntercept>,
        includeIntercepts: Boolean,
        clock: Clock = Clock.systemDefaultZone(),
        defaultMachineId: String? = null,
        knownTodoIds: Set<String> = emptySet(),
        shownManager: String? = null,
        defaultManager: String? = null,
    ): List<InboxHistoryEntry> {
        val out = entriesFromNotifications(notifications, defaultMachineId).toMutableList()
        if (!includeIntercepts || intercepts.isEmpty()) return out

        val heldNotifs = notifications.mapNotNull { rec ->
            if (!rec.held) return@mapNotNull null
            val date = parseTime(rec.at) ?: return@mapNotNull null
            HeldNotificationRef(
                record = rec,
                date = date,
                reason = normalizedReason(rec.heldReason),
                title = oneLine(rec.title),
                body = oneLine(rec.body),
            )
        }

        val today = LocalDate.now(clock)
        val shownMgr = trimmed(shownManager)
        val defaultMgr = trimmed(defaultManager)
        val occurrences = HashMap<String, Int>()

        for (rec in intercepts) {
            val reason = normalizedReason(rec.reason)
            if (reason.isEmpty()) continue
            if (rec.level.isNotEmpty() && rec.level !in VALID_LEVELS) continue
            val date = parseTime(rec.at) ?: continue
            if (date.atZone(clock.zone).toLocalDate() != today) continue

            val recMgr = trimmed(rec.manager)
            val targetMgr = shownMgr ?: defaultMgr
            if (recMgr != null && targetMgr != null && recMgr != targetMgr) continue

            val primary = listOf(rec.title, rec.summary).map(::oneLine).firstOrNull { it.isNotEmpty() }.orEmpty()
            val bodyText = oneLine(rec.body)
            val alsoTitles = rec.also.orEmpty().map(::oneLine).filter { it.isNotEmpty() }

            val primaryCovered = isCovered(primary, bodyText, rec, date, reason, heldNotifs)
            val remainingAlso = alsoTitles.filterNot { extra ->
                isCovered(extra, "", rec, date, reason, heldNotifs)
            }
            if (primaryCovered && remainingAlso.isEmpty()) continue

            val displayTitle: String
            val displaySummary: String?
            val extraLines: List<String>
            when {
                primaryCovered -> {
                    displayTitle = remainingAlso.firstOrNull().orEmpty()
                    displaySummary = null
                    extraLines = remainingAlso.drop(1)
                }
                primary.isNotEmpty() -> {
                    displayTitle = primary
                    displaySummary = bodyText.takeIf { it.isNotEmpty() && it != primary }
                    extraLines = remainingAlso
                }
                else -> {
                    displayTitle = bodyText
                    displaySummary = null
                    extraLines = remainingAlso
                }
            }

            val base = listOf(rec.at, rec.level, rec.reason, rec.relatedKey.orEmpty(), rec.manager.orEmpty())
                .joinToString("\u001e")
            val occurrence = occurrences[base] ?: 0
            occurrences[base] = occurrence + 1
            val rowId = if (occurrence == 0) "intercept:$base" else "intercept:$base#$occurrence"

            out += InboxHistoryEntry(
                id = rowId,
                record = null,
                intercept = rec,
                at = date,
                title = displayTitle,
                summary = displaySummary,
                extraLines = extraLines,
                sourceLabel = null,
                isRoutine = false,
                isHandled = false,
                canAck = false,
                heldReason = HistoryHeldReason.resolve(held = true, reason = rec.reason),
                destination = destinationForIntercept(rec, knownTodoIds),
            )
        }

        return sortNewestFirst(out)
    }

    private fun isCovered(
        title: String,
        body: String,
        intercept: PushIntercept,
        date: Instant,
        reason: String,
        heldNotifs: List<HeldNotificationRef>,
    ): Boolean {
        val recSession = trimmed(intercept.sessionId)
        val recMachine = trimmed(intercept.machineId)
        val recTodo = trimmed(intercept.todoId) ?: relatedTodoId(intercept.relatedKey)

        for (notif in heldNotifs) {
            if (abs(notif.date.epochSecond - date.epochSecond) > DEDUPE_WINDOW_SECONDS) continue
            if (notif.reason.isNotEmpty() && notif.reason != reason) continue

            val notifSession = trimmed(notif.record.sessionId)
            val notifMachine = trimmed(notif.record.machineId)
            val notifTodo = trimmed(notif.record.todoId)

            if (recSession != null && notifSession != null) {
                if (recSession != notifSession) continue
                if (recMachine != null && notifMachine != null && recMachine != notifMachine) continue
            }
            if (recTodo != null && notifTodo != null && recTodo != notifTodo) continue

            val sameSession = recSession != null && recSession == notifSession &&
                (recMachine == null || notifMachine == null || recMachine == notifMachine)
            val sameTodo = recTodo != null && recTodo == notifTodo
            val sameTarget = sameSession || sameTodo

            if (title.isNotEmpty() && notif.title.isNotEmpty() && title == notif.title) return true
            if (sameTarget && body.isNotEmpty() && notif.body.isNotEmpty()) {
                if (body == notif.body) return true
                if (body.endsWith("…") && notif.body.startsWith(body.dropLast(1))) return true
            }
        }
        return false
    }

    /**
     * One home per request (`docs/design/DESIGN_SYSTEM.md` 3.4): cards and to-do decisions still waiting
     * stay in Needs you only and never appear in History.
     */
    fun isWaitingRequest(entry: InboxHistoryEntry, waitingIds: Set<String>): Boolean {
        val rec = entry.record
        val kind = rec?.kind?.trim()?.lowercase().orEmpty()
        if (rec != null && !entry.isHandled && (kind == "needs_user" || kind == "interaction")) {
            return true
        }
        if (waitingIds.isEmpty()) return false
        if (entry.id in waitingIds) return true
        if (rec != null) {
            if (rec.id in waitingIds) return true
            if ((kind == "needs_user" || kind == "interaction") && rec.todoId != null && rec.todoId in waitingIds) {
                return true
            }
        }
        val intercept = entry.intercept
        if (intercept != null) {
            val related = trimmed(intercept.relatedKey)
            if (related != null && related in waitingIds) return true
            if (related != null && related.startsWith("interaction:") && related.removePrefix("interaction:") in waitingIds) {
                return true
            }
        }
        return false
    }

    fun excludeWaitingRequests(
        entries: List<InboxHistoryEntry>,
        waitingIds: Set<String> = emptySet(),
    ): List<InboxHistoryEntry> = entries.filterNot { isWaitingRequest(it, waitingIds) }

    /**
     * Filters entries by `All · Unhandled · Handled` after excluding still-waiting requests.
     * Held pushes cannot be marked handled, so they appear under [InboxHistoryFilter.All] only.
     */
    fun filterEntries(
        entries: List<InboxHistoryEntry>,
        filter: InboxHistoryFilter,
        waitingIds: Set<String> = emptySet(),
    ): List<InboxHistoryEntry> {
        val visible = excludeWaitingRequests(entries, waitingIds)
        return when (filter) {
            InboxHistoryFilter.All -> visible
            InboxHistoryFilter.Unhandled -> visible.filter { it.canAck && !it.isHandled }
            InboxHistoryFilter.Handled -> visible.filter { it.canAck && it.isHandled }
        }
    }

    /** Applies an optimistic or server-confirmed ack transition to [records]. */
    fun applyAckUpdate(
        records: List<AssistantNotificationRecord>,
        id: String,
        handled: Boolean,
        serverRecord: AssistantNotificationRecord? = null,
        at: String? = null,
    ): List<AssistantNotificationRecord> {
        val nextState = if (handled) AssistantNotificationAck.HANDLED else AssistantNotificationAck.UNHANDLED
        return records.map { rec ->
            if (rec.id != id) rec
            else serverRecord ?: rec.copy(ack = AssistantNotificationAck(state = nextState, at = if (handled) at else null))
        }
    }

    /** Restores a single notification's ack state in [records] without clobbering concurrent edits or refreshes. */
    fun restoreAck(
        records: List<AssistantNotificationRecord>,
        id: String,
        ack: AssistantNotificationAck,
    ): List<AssistantNotificationRecord> = records.map { rec ->
        if (rec.id != id) rec else rec.copy(ack = ack)
    }

    /** Resolves a deep-link `focus` identifier against the visible History entries. */
    fun resolveFocusedEntryId(entries: List<InboxHistoryEntry>, focus: String?): String? {
        val target = trimmed(focus) ?: return null
        val bare = target.removePrefix("ntf:")
        return entries.firstOrNull { entry ->
            entry.id == target ||
                entry.id == bare ||
                entry.record?.id == target ||
                entry.record?.id == bare
        }?.id
    }

    private fun sortNewestFirst(entries: List<InboxHistoryEntry>): List<InboxHistoryEntry> =
        entries.sortedWith(
            compareByDescending<InboxHistoryEntry> { it.at ?: Instant.MIN }
                .thenByDescending { it.id },
        )

    private val VALID_LEVELS = setOf("P0", "P1", "P2")
}
