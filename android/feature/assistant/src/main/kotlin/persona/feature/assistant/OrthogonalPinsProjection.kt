package persona.feature.assistant

import persona.core.contracts.Direction
import persona.core.contracts.ExternalDirection
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AssistantSnapshot
import persona.core.domain.ConversationGroupSection
import persona.core.domain.effectiveConversationGroups
import persona.core.domain.partitionConversationsByGroup

/** Direction tree node for a direction lead (pinned or unpinned) or an ordinary conversation home. */
internal fun ConversationGroups.sidebarTreeNode(session: Session): Direction? =
    if (!session.archived && session.sessionId in leaderIds) {
        tree?.direction(session.sessionId)?.takeUnless { it.secretary }
    } else {
        conversationHome(session)
    }

/**
 * Resolves pinned conversations in hub order when `conversation_pins_orthogonal` is active (`P ∩ {M, B} = ∅`,
 * allowing active direction leads to be pinned alongside ordinary chats, #32533). Falls back to legacy
 * [pinnedConversations] on older hubs.
 */
internal fun orthogonalPinnedConversations(snapshot: AssistantSnapshot): List<Session> {
    if (!snapshot.conversationPinsOrthogonal) return pinnedConversations(snapshot)
    if (snapshot.conversationPins.isEmpty()) return emptyList()
    val background = snapshot.backgroundSupervisor?.takeIf(String::isNotBlank)
    val eligible = snapshot.conversations.distinctBy { it.key }.filter {
        !it.deleted && !it.archived && it.key != snapshot.mainSession && it.sessionId != background
    }
    if (eligible.isEmpty()) return emptyList()
    val seenKeys = HashSet<SessionKey>()
    val seenConversations = HashSet<String>()
    return snapshot.conversationPins.mapNotNull { rawPin ->
        val pin = rawPin.normalized() ?: return@mapNotNull null
        if (pin.conversationId == background || !seenConversations.add(pin.conversationId)) return@mapNotNull null
        val matched = eligible.firstOrNull {
            it.sessionId == pin.conversationId && pin.machineId.isNotEmpty() && it.machineId == pin.machineId
        } ?: eligible.firstOrNull { it.sessionId == pin.conversationId }
        matched?.takeIf { seenKeys.add(it.key) }
    }
}

/**
 * Projects sidebar conversation groups for both legacy hubs (3 sections: Directions, Pinned, Recent) and orthogonal
 * hubs (2 sections: Pinned + Recent, with active directions allowed in Pinned or Recent and retaining [ConversationGroups.leaderIds]
 * for direction indicators and expandable trees, #32533).
 */
internal fun orthogonalConversationGroups(
    snapshot: AssistantSnapshot,
    query: String,
    words: ConversationWords,
    activeTag: String? = null,
    conversationTreeEnabled: Boolean = false,
): ConversationGroups {
    if (!snapshot.conversationPinsOrthogonal) {
        return conversationGroups(snapshot, query, words, activeTag = activeTag, conversationTreeEnabled = conversationTreeEnabled)
    }
    val filtered = if (activeTag.isNullOrEmpty()) snapshot
        else snapshot.copy(conversations = snapshot.conversations.withConversationTag(activeTag))
    val background = filtered.backgroundSupervisor?.takeIf(String::isNotBlank)
    val names = filtered.directionNames
    val leaderIds = filtered.leaders.filterTo(HashSet()) { it != background }
    val trimmedQuery = query.trim()
    val matches = filtered.conversations.distinctBy { it.key }.filter {
        !it.deleted && !it.archived && (trimmedQuery.isEmpty() ||
            it.conversationTitle(words).contains(trimmedQuery, ignoreCase = true) ||
            it.lastText.orEmpty().contains(trimmedQuery, ignoreCase = true) ||
            (it.sessionId == background && words.background.contains(trimmedQuery, ignoreCase = true)) ||
            (it.sessionId in leaderIds && names[it.sessionId].orEmpty().contains(trimmedQuery, ignoreCase = true)))
    }.map { it to it.updated }
        .sortedWith(compareByDescending<Pair<Session, java.time.Instant?>> { it.second }.thenBy { it.first.key.path })
        .map { it.first }
    val externalDirections = mutableMapOf<String, ExternalDirection>()
    val externalRows = filtered.leaders.filter { it != background }.mapNotNull { id ->
        if (filtered.conversations.any { it.sessionId == id }) return@mapNotNull null
        if (!activeTag.isNullOrEmpty()) return@mapNotNull null
        filtered.externalDirection(id)?.let { external ->
            externalDirections[id] = external
            Session(sessionId = id, title = names[id].orEmpty(), status = "idle", assistant = true)
        }
    }.filter {
        trimmedQuery.isEmpty() ||
            names[it.sessionId].orEmpty().contains(trimmedQuery, ignoreCase = true) ||
            it.conversationTitle(words).contains(trimmedQuery, ignoreCase = true)
    }
    val shownExternal = externalDirections.filterKeys { id -> externalRows.any { it.sessionId == id } }
    val allPinned = orthogonalPinnedConversations(filtered)
    val pinnedIds = allPinned.mapTo(HashSet()) { it.sessionId }
    val matchKeys = matches.mapTo(HashSet()) { it.key }
    val basePinned = if (trimmedQuery.isEmpty()) allPinned else allPinned.filter { it.key in matchKeys }
    val pinned = if (externalRows.isNotEmpty()) basePinned + externalRows else basePinned
    val listedKeys = pinned.mapTo(HashSet()) { it.key }
    val others = orderConversations(
        matches.filter { it.key != filtered.mainSession && it.key !in listedKeys },
        filtered.conversationOrder,
    )
    val effectiveGroups = effectiveConversationGroups(
        setting = filtered.conversationGroups,
        tagFilters = filtered.conversationTagFilters,
        conditional = filtered.conversationGroupsConditional,
    )
    val (sidebarGroups, recent) = if (trimmedQuery.isEmpty()) {
        val eligible = eligibleOrthogonalRecent(filtered, allPinned)
        if (effectiveGroups.isNotEmpty()) {
            val partitioned = partitionConversationsByGroup(eligible, effectiveGroups, Session::tags)
            partitioned.sections to sliceOrthogonalRecent(partitioned.ungrouped, filtered, RECENT_LIMIT, conversationTreeEnabled)
        } else {
            emptyList<ConversationGroupSection<Session>>() to sliceOrthogonalRecent(eligible, filtered, RECENT_LIMIT, conversationTreeEnabled)
        }
    } else {
        emptyList<ConversationGroupSection<Session>>() to emptyList()
    }
    return ConversationGroups(
        main = filtered.conversations.firstOrNull { it.key == filtered.mainSession && !it.archived },
        directions = emptyList(),
        others = others,
        names = names,
        counts = filtered.leaderCounts,
        tree = filtered.directionTree,
        recent = recent,
        background = background,
        externalDirections = shownExternal,
        leaderIds = leaderIds,
        conversationTreeEnabled = conversationTreeEnabled,
        mainSession = filtered.mainSession,
        pinned = pinned,
        pinnedIds = pinnedIds,
        conversationPinsSupported = filtered.conversationPinsSupported,
        unarchivedChatCount = filtered.sidebarUnarchivedChatCount,
        sidebarGroups = sidebarGroups,
        conversationGroupsEditable = filtered.conversationGroupsConditional,
    )
}

private fun eligibleOrthogonalRecent(snapshot: AssistantSnapshot, pinned: List<Session>): List<Session> {
    val pinnedKeys = pinned.mapTo(HashSet()) { it.key }
    return snapshot.conversations.distinctBy { it.key }
        .filter {
            !it.deleted && it.key != snapshot.mainSession && it.key !in pinnedKeys && !it.archived &&
                (snapshot.recentTaskChats == true || (it.sessionId != snapshot.backgroundSupervisor &&
                    automaticConversationOrigin(it.origin) != AssistantConversationOrigin.Task))
        }
        .map { it to it.updated }
        .sortedWith(compareByDescending<Pair<Session, java.time.Instant?>> { it.second }.thenBy { it.first.sessionId })
        .map { it.first }
        .let { orderConversations(it, snapshot.conversationOrder) }
}

private fun sliceOrthogonalRecent(
    ordered: List<Session>,
    snapshot: AssistantSnapshot,
    limit: Int,
    conversationTreeEnabled: Boolean,
): List<Session> {
    val tree = snapshot.directionTree?.takeIf { conversationTreeEnabled && it.conversationHomes }
    val runningHomes = tree?.conversations?.filter { it.running }?.mapTo(HashSet()) { it.id }.orEmpty()
    val activeLeaders = snapshot.leaderCounts.filterValues { it.running || it.needsYou > 0 }.keys
    return if (runningHomes.isEmpty() && activeLeaders.isEmpty()) ordered.take(limit)
    else ordered.filterIndexed { index, session ->
        index < limit || session.sessionId in runningHomes || session.sessionId in activeLeaders
    }
}
