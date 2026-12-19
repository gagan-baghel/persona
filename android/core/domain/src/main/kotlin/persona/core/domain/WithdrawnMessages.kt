package persona.core.domain

import persona.core.contracts.ImagePayload
import persona.core.contracts.Item
import persona.core.contracts.MessageEcho
import persona.core.contracts.SessionKey
import persona.core.contracts.api.DeliveryState
import persona.core.contracts.api.OutboxMessage

/**
 * Messages Claude Code took back before answering them (`Item.withdrawn`, #24231, #24370,
 * `docs/protocol/protocol.md` "Withdrawn messages").
 *
 * Every item of a withdrawn message (its text item and its image items sharing the entry prefix before `#`) stays in
 * the transcript store for tracking and history, but is never drawn as a sent message, never starts a turn or
 * "Thinking" / awaiting-reply state, and is skipped by edit-last-message. Only the device that sent the message puts
 * its words, pictures, and attachments back into its own composer once while it is still the newest owner message.
 */
object WithdrawnMessages {
    /** Entry prefix before `#` shared by a transcript message's text and image items. */
    fun entryPrefix(itemId: String): String = itemId.substringBefore('#')

    /**
     * All item IDs belonging to withdrawn messages in [items], including both items directly marked `withdrawn = true`
     * and any user items sharing the same `#` entry prefix as a withdrawn item.
     */
    fun hiddenItemIds(items: List<Item>): Set<String> {
        if (items.none { it.withdrawn }) return emptySet()
        val withdrawnEntries = HashSet<String>()
        val ids = HashSet<String>()
        for (item in items) {
            if (!item.withdrawn) continue
            ids += item.id
            if ('#' in item.id) withdrawnEntries += entryPrefix(item.id)
        }
        if (withdrawnEntries.isNotEmpty()) {
            for (item in items) {
                if (item.role == "user" && '#' in item.id && entryPrefix(item.id) in withdrawnEntries) {
                    ids += item.id
                }
            }
        }
        return ids
    }

    /** True when [item] is a user-authored prompt item (text or user image, not wake/injected/cross-session). */
    fun isOwnerPromptItem(item: Item): Boolean =
        item.role == "user" &&
            (item.kind == "text" || (item.kind == "image" && item.toolUseId == null)) &&
            item.wake != true &&
            item.from.isNullOrBlank() &&
            item.injected == null &&
            injectedOf(item) == null &&
            item.source == null &&
            sourceOf(item) == null

    /**
     * True when the newest non-queued, non-wake owner message in [items] was withdrawn and no non-withdrawn
     * follow-up item (assistant reply, wake, or later user prompt) landed after it.
     *
     * Matches Web's `withdrawnTail`: the turn ends the moment the withdrawn mark arrives even if the hub's
     * idle session update lands later on a separate stream.
     */
    fun isWithdrawnTail(items: List<Item>): Boolean {
        val lastIdx = items.indexOfLast { isOwnerPromptItem(it) && it.queued != true }
        if (lastIdx < 0) return false
        val last = items[lastIdx]
        val hidden = hiddenItemIds(items)
        if (last.id !in hidden) return false
        for (i in (lastIdx + 1) until items.size) {
            val next = items[i]
            if (next.kind == "turn_duration" || next.id in hidden) continue
            return false
        }
        return true
    }

    /**
     * Finds the newest withdrawn message in [items] that this device should restore to its composer, or `null` when:
     * - the newest owner message (including queued messages) is not withdrawn,
     * - the withdrawn message carries no `client_msg_id` (e.g. typed in the terminal),
     * - this device has no record of sending that `client_msg_id` (sent from another device),
     * - that `client_msg_id` was already restored once for [chatKey], or
     * - this device has a newer non-failed pending/outbox message in [sessionKey] written after the withdrawn send.
     */
    fun findRestorable(
        chatKey: String,
        sessionKey: SessionKey,
        items: List<Item>,
        pending: List<OutboxMessage>,
        history: OwnSendHistory,
    ): WithdrawnCandidate? {
        val last = items.lastOrNull(::isOwnerPromptItem) ?: return null
        val hidden = hiddenItemIds(items)
        if (last.id !in hidden) return null
        val entry = entryPrefix(last.id)
        val messageItems = items.filter { item ->
            item.id in hidden && (item.id == last.id || ('#' in item.id && entryPrefix(item.id) == entry))
        }
        val clientMsgId = messageItems.firstNotNullOfOrNull(MessageEcho::tag) ?: return null
        if (history.wasRestored(chatKey, clientMsgId)) return null
        val send = history.find(chatKey, clientMsgId) ?: return null
        val hasNewerPending = pending.any { outbox ->
            outbox.session == sessionKey &&
                !outbox.clientMessageId.equals(clientMsgId, ignoreCase = true) &&
                outbox.state != DeliveryState.Refused &&
                outbox.state != DeliveryState.Rejected &&
                (outbox.createdAt ?: Long.MAX_VALUE) >= send.sentAtMillis
        }
        if (hasNewerPending) return null
        return WithdrawnCandidate(send = send, items = messageItems)
    }
}

/** Returns [this] without any withdrawn items or user items sharing a withdrawn `#` entry prefix. */
fun List<Item>.withoutWithdrawn(): List<Item> {
    val hidden = WithdrawnMessages.hiddenItemIds(this)
    return if (hidden.isEmpty()) this else filterNot { it.id in hidden }
}

/** One message sent by this device, remembered past echo in case Claude Code withdraws it before answering. */
data class OwnSendRecord(
    val chatKey: String,
    val clientMessageId: String,
    val text: String,
    val imageCount: Int = 0,
    val sentAtMillis: Long = 0L,
    /** Memory-only inline image payloads (e.g. compact-and-resend); never written to disk. */
    val images: List<ImagePayload> = emptyList(),
)

/** A withdrawn message eligible for one-shot restoration into this device's composer. */
data class WithdrawnCandidate(
    val send: OwnSendRecord,
    val items: List<Item>,
)

/**
 * Bounded device-local record of recent sends and already-restored withdrawn message IDs (matching Web `own-sends.ts`
 * and iOS `OwnSends` in `WithdrawnMessages.swift`). Pure domain state; callers handle disk persistence off the main thread.
 */
class OwnSendHistory(
    private val maxSends: Int = DEFAULT_MAX_SENDS,
    private val maxRestored: Int = DEFAULT_MAX_RESTORED,
    private val maxWithImages: Int = DEFAULT_MAX_WITH_IMAGES,
    private val keepMillis: Long = DEFAULT_KEEP_MILLIS,
) {
    private val entries = ArrayDeque<OwnSendRecord>()
    private val restored = LinkedHashSet<String>()

    fun record(
        chatKey: String,
        clientMessageId: String,
        text: String,
        imageCount: Int,
        sentAtMillis: Long,
        images: List<ImagePayload> = emptyList(),
        nowMillis: Long = sentAtMillis,
    ) {
        if (chatKey.isBlank() || clientMessageId.isBlank()) return
        pruneExpired(nowMillis)
        entries.removeAll { it.chatKey == chatKey && it.clientMessageId.equals(clientMessageId, ignoreCase = true) }
        val normalizedImages = images.map { ImagePayload(mime = it.mime.ifBlank { "image/png" }, data = it.data) }
        entries.addLast(
            OwnSendRecord(
                chatKey = chatKey,
                clientMessageId = clientMessageId,
                text = text,
                imageCount = maxOf(imageCount, normalizedImages.size),
                sentAtMillis = sentAtMillis,
                images = normalizedImages,
            ),
        )
        trimBounds()
    }

    fun discard(chatKey: String, clientMessageId: String) {
        entries.removeAll { it.chatKey == chatKey && it.clientMessageId.equals(clientMessageId, ignoreCase = true) }
    }

    fun find(chatKey: String, clientMessageId: String): OwnSendRecord? =
        entries.lastOrNull { it.chatKey == chatKey && it.clientMessageId.equals(clientMessageId, ignoreCase = true) }

    fun wasRestored(chatKey: String, clientMessageId: String): Boolean =
        restoredKey(chatKey, clientMessageId) in restored

    /**
     * Claims restoring [clientMessageId] in [chatKey] once. Returns `true` the first time and `false` on any
     * subsequent attempt (including across refreshes or restarts after persistence).
     */
    fun claimRestore(chatKey: String, clientMessageId: String): Boolean {
        val key = restoredKey(chatKey, clientMessageId)
        if (!restored.add(key)) return false
        while (restored.size > maxRestored) restored.remove(restored.first())
        entries.removeAll { it.chatKey == chatKey && it.clientMessageId.equals(clientMessageId, ignoreCase = true) }
        return true
    }

    /** Merges persisted entries and restored keys loaded asynchronously beneath what this session already recorded. */
    fun adopt(savedEntries: List<OwnSendRecord>, savedRestored: List<String>, nowMillis: Long) {
        val mergedRestored = LinkedHashSet<String>()
        savedRestored.forEach { mergedRestored.add(it) }
        restored.forEach { mergedRestored.add(it) }
        while (mergedRestored.size > maxRestored) mergedRestored.remove(mergedRestored.first())
        restored.clear()
        restored.addAll(mergedRestored)

        val live = entries.toList()
        val liveKeys = live.mapTo(HashSet()) { restoredKey(it.chatKey, it.clientMessageId) }
        val keptSaved = savedEntries.filter { entry ->
            val key = restoredKey(entry.chatKey, entry.clientMessageId)
            key !in liveKeys && key !in restored && (nowMillis - entry.sentAtMillis) <= keepMillis
        }
        entries.clear()
        keptSaved.forEach { entries.addLast(it.copy(images = emptyList())) }
        live.filterNot { restoredKey(it.chatKey, it.clientMessageId) in restored }.forEach { entries.addLast(it) }
        trimBounds()
    }

    fun snapshotEntries(): List<OwnSendRecord> = entries.toList()
    fun snapshotRestored(): List<String> = restored.toList()

    private fun pruneExpired(nowMillis: Long) {
        entries.removeAll { (nowMillis - it.sentAtMillis) > keepMillis }
    }

    private fun trimBounds() {
        while (entries.size > maxSends) entries.removeFirst()
        var keptWithImages = 0
        val list = entries.toMutableList()
        for (i in list.lastIndex downTo 0) {
            if (list[i].images.isNotEmpty()) {
                keptWithImages++
                if (keptWithImages > maxWithImages) {
                    list[i] = list[i].copy(images = emptyList())
                }
            }
        }
        entries.clear()
        list.forEach { entries.addLast(it) }
    }

    companion object {
        const val DEFAULT_MAX_SENDS = 50
        const val DEFAULT_MAX_RESTORED = 200
        const val DEFAULT_MAX_WITH_IMAGES = 10
        const val DEFAULT_KEEP_MILLIS = 86_400_000L

        fun restoredKey(chatKey: String, clientMessageId: String): String =
            "$chatKey\n${clientMessageId.lowercase()}"
    }
}
