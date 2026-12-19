package persona.feature.inbox

import kotlinx.serialization.Serializable
import persona.core.inbox.*

/** One source and where its last item was handed: a fixed entry or a typed machine/session path. */
@Serializable
data class HandOffMemoryEntry(val source: String, val target: String)

/**
 * Where "Hand to AI" last sent an item from each source (#2121; docs/assistant/inbox.md "Item actions";
 * spec/fixtures/inbox/handoff_memory.json, which iOS and the web read too): the repository, else the chat, else the
 * sender (the item's mute options), in the hub group. The next item from that source starts on that target, marked
 * Last time; nothing is sent until the user sends. Kept on the device in the group's own data (gone with the group):
 * ids only, the [LIMIT] most recent sources, never synced.
 */
object InboxHandOffMemory {
    const val LIMIT = 200
    const val MAIN = "main"

    /** Most specific first: an item from a repository goes by the repository, not by who wrote it. */
    private val tags = listOf("repo", "chat", "sender")

    /** The item's source key ("github|repo:example/weather"); null when it has none of the three (a Lark doc, …). */
    fun key(source: String, mutes: List<InboxMuteOption>?): String? {
        for (tag in tags) {
            val value = mutes?.firstOrNull { it.tag == tag && it.value.isNotEmpty() }?.value ?: continue
            return "$source|$tag:$value"
        }
        return null
    }

    fun key(record: InboxRecord): String? {
        val source = key(record.source, record.mutes) ?: return null
        val owner = record.handOffOwner()
        return if (owner == persona.core.contracts.api.ManagerRoster.ASSISTANT_MANAGER) source else "manager:$owner|$source"
    }

    fun recall(entries: List<HandOffMemoryEntry>, key: String): String? = entries.firstOrNull { it.source == key }?.target

    /** The entries with [key] going to [target] now: latest first, one per source, at most [LIMIT]. */
    fun remember(entries: List<HandOffMemoryEntry>, key: String, target: String): List<HandOffMemoryEntry> =
        (listOf(HandOffMemoryEntry(key, target)) + entries.filter { it.source != key }).take(LIMIT)
}
