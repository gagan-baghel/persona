package persona.core.domain

import persona.core.contracts.api.CONVERSATION_GROUPS_MAX
import persona.core.contracts.api.CONVERSATION_GROUP_NAME_MAX_CODE_POINTS
import persona.core.contracts.api.CONVERSATION_GROUP_TAGS_MAX
import persona.core.contracts.api.ConversationGroup
import persona.core.contracts.api.ConversationGroupColors
import persona.core.contracts.api.ConversationGroupsSetting
import persona.core.contracts.api.ConversationTagFilters

/** One rendered conversation group section and its member chats in display order. */
data class ConversationGroupSection<T>(
    val group: ConversationGroup,
    val items: List<T>,
)

/** Conversations partitioned into ordered groups (each chat in at most one) and the ungrouped remainder. */
data class GroupedConversations<T>(
    val sections: List<ConversationGroupSection<T>>,
    val ungrouped: List<T>,
)

/** Validation problem for a conversation group name. */
enum class ConversationGroupNameProblem { Empty, TooLong, Taken }

/**
 * First unused color starting from the second entry (`blue`, `green`, `amber`, `orange`, `pink`, `purple`, `teal`,
 * `gray`), wrapping in the same order when all eight are taken. Matches `convtags.nextColor` and web `nextGroupColor`.
 */
fun nextConversationGroupColor(groups: List<ConversationGroup>): String {
    val colors = ConversationGroupColors
    for (i in colors.indices) {
        val candidate = colors[(i + 1) % colors.size]
        if (groups.none { it.color == candidate }) return candidate
    }
    return colors[((groups.size % colors.size) + 1) % colors.size]
}

/**
 * Effective sidebar conversation groups for display and conditional writes:
 * - An explicit list in [setting] (including `emptyList()`) always wins, even if [tagFilters] exist.
 * - When [setting] is absent or `null`, projects [tagFilters] in order with [nextConversationGroupColor] up to
 *   [CONVERSATION_GROUPS_MAX] entries, matching `convtags.Groups` and web `conversationGroups`.
 */
fun effectiveConversationGroups(
    setting: ConversationGroupsSetting,
    tagFilters: ConversationTagFilters,
    conditional: Boolean = false,
): List<ConversationGroup> {
    setting.entries?.let { return it }
    val rawFilters = tagFilters.entries ?: return emptyList()
    val out = ArrayList<ConversationGroup>(minOf(rawFilters.size, CONVERSATION_GROUPS_MAX))
    for (raw in rawFilters) {
        val tag = if (conditional) raw else raw.trim()
        if (!conditional && (tag.isEmpty() || out.any { it.tag == tag })) continue
        out += ConversationGroup(tag = tag, color = nextConversationGroupColor(out))
        if (out.size == CONVERSATION_GROUPS_MAX) break
    }
    return out
}

/**
 * First group in [groups] order whose tag appears in [tags], or null when ungrouped (`convtags.GroupOf`).
 */
fun conversationGroupOf(tags: List<String>?, groups: List<ConversationGroup>): String? {
    if (tags.isNullOrEmpty() || groups.isEmpty()) return null
    return groups.firstOrNull { group -> group.tag in tags }?.tag
}

/**
 * Partitions [conversations] into [groups] (keeping empty groups so users can drop into them) and [GroupedConversations.ungrouped].
 * Preserves input order; a chat carrying several group tags joins only the first matching group.
 */
fun <T> partitionConversationsByGroup(
    conversations: List<T>,
    groups: List<ConversationGroup>,
    tagsOf: (T) -> List<String>?,
): GroupedConversations<T> {
    if (groups.isEmpty()) {
        return GroupedConversations(sections = emptyList(), ungrouped = conversations)
    }
    val buckets = LinkedHashMap<String, MutableList<T>>(groups.size)
    for (group in groups) {
        buckets.putIfAbsent(group.tag, ArrayList())
    }
    val ungrouped = ArrayList<T>()
    for (item in conversations) {
        val owner = conversationGroupOf(tagsOf(item), groups)
        if (owner != null) {
            buckets[owner]?.add(item) ?: ungrouped.add(item)
        } else {
            ungrouped.add(item)
        }
    }
    val seen = HashSet<String>(groups.size)
    val sections = groups.mapNotNull { group ->
        if (!seen.add(group.tag)) return@mapNotNull null
        ConversationGroupSection(group = group, items = buckets[group.tag].orEmpty())
    }
    return GroupedConversations(sections = sections, ungrouped = ungrouped)
}

/**
 * Tags a conversation carries after moving into [destination] (blank removes it from every group):
 * every other group tag is removed, ordinary tags stay in order, and [destination] is appended if absent.
 * Returns null if the resulting tag set would exceed [CONVERSATION_GROUP_TAGS_MAX].
 */
fun movedConversationGroupTags(
    tags: List<String>?,
    groups: List<ConversationGroup>,
    destination: String,
): List<String>? {
    val target = destination.trim()
    val groupTags = groups.mapTo(HashSet()) { it.tag }
    val out = ArrayList<String>()
    for (raw in tags.orEmpty()) {
        val tag = raw.trim()
        if (tag.isEmpty()) continue
        if (tag == target || tag !in groupTags) {
            if (tag !in out) out += tag
        }
    }
    if (target.isNotEmpty() && target !in out) {
        out += target
    }
    return if (out.size <= CONVERSATION_GROUP_TAGS_MAX) out else null
}

/**
 * Tags with [from] replaced by [to] in place (deduplicated keeping first occurrence), or null if [tags] does not carry [from].
 */
fun renamedConversationGroupTags(
    tags: List<String>?,
    from: String,
    to: String,
): List<String>? {
    val current = tags ?: return null
    if (from !in current) return null
    val out = ArrayList<String>(current.size)
    for (tag in current) {
        val mapped = if (tag == from) to else tag
        if (mapped !in out) out += mapped
    }
    return out
}

/** Reorders [groups] by moving [tag] to [targetIndex], returning the unchanged list if out of bounds or missing. */
fun moveConversationGroupTo(
    groups: List<ConversationGroup>,
    tag: String,
    targetIndex: Int,
): List<ConversationGroup> {
    val from = groups.indexOfFirst { it.tag == tag }
    if (from < 0 || targetIndex !in groups.indices || from == targetIndex) return groups
    val mutable = groups.toMutableList()
    val item = mutable.removeAt(from)
    mutable.add(targetIndex, item)
    return mutable
}

/** Validates a candidate group name against hub length and uniqueness rules. */
fun validateConversationGroupName(
    raw: String,
    existingGroups: List<ConversationGroup>,
    editingTag: String? = null,
): ConversationGroupNameProblem? {
    val trimmed = raw.trim()
    if (trimmed.isEmpty()) return ConversationGroupNameProblem.Empty
    if (trimmed.codePointCount(0, trimmed.length) > CONVERSATION_GROUP_NAME_MAX_CODE_POINTS) {
        return ConversationGroupNameProblem.TooLong
    }
    if (editingTag != null && trimmed != editingTag && existingGroups.any { it.tag == trimmed }) {
        return ConversationGroupNameProblem.Taken
    }
    return null
}

/** Sorted distinct non-blank tags currently on conversations that are not yet sidebar groups. */
fun <T> ungroupedTagsInUse(
    conversations: List<T>,
    groups: List<ConversationGroup>,
    tagsOf: (T) -> List<String>?,
): List<String> {
    val groupTags = groups.mapTo(HashSet()) { it.tag }
    val seen = LinkedHashSet<String>()
    for (item in conversations) {
        for (raw in tagsOf(item).orEmpty()) {
            val tag = raw.trim()
            if (tag.isNotEmpty() && tag !in groupTags) seen += tag
        }
    }
    return seen.sorted()
}

/**
 * Counts other ungrouped conversations carrying [tag] that will automatically join the new group when created.
 * Chats already belonging to another group keep their existing group membership.
 */
fun <T> countOtherUngroupedChatsJoining(
    conversations: List<T>,
    targetId: String?,
    groups: List<ConversationGroup>,
    tag: String,
    idOf: (T) -> String,
    tagsOf: (T) -> List<String>?,
): Int {
    val trimmed = tag.trim()
    if (trimmed.isEmpty() || groups.any { it.tag == trimmed }) return 0
    return conversations.count { item ->
        idOf(item) != targetId &&
            tagsOf(item)?.contains(trimmed) == true &&
            conversationGroupOf(tagsOf(item), groups) == null
    }
}
