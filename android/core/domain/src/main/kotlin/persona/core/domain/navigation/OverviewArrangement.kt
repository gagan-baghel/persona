package persona.core.domain.navigation

import persona.core.contracts.api.OVERVIEW_ENTRIES_MAX
import persona.core.contracts.api.OverviewCardSpan
import persona.core.contracts.api.OverviewEntry
import persona.core.contracts.api.isDashboardOverviewCard

/**
 * Built-in Overview sections on Android, using canonical protocol section ids (`docs/protocol/protocol.md`
 * "Navigation", `web/src/lib/overview-cards.ts`). Any other valid section ids saved by Web (`computers`,
 * `tokens`, `knowledge`, `persona`, etc.) are preserved untouched at their anchors when Android saves edits.
 */
enum class OverviewSectionId(val wire: String, val shownByDefault: Boolean = false) {
    NeedsYou("needs_you", shownByDefault = true),
    Unread("unread", shownByDefault = true),
    Active("working", shownByDefault = true);

    val key: String get() = OverviewEntry.sectionKey(wire)

    companion object {
        val defaultOrder: List<OverviewSectionId> = listOf(NeedsYou, Unread, Active)
        val alwaysShown: Set<OverviewSectionId> = setOf(NeedsYou)
        private val byWire = entries.associateBy { it.wire }

        fun fromWire(wire: String): OverviewSectionId? = byWire[wire]
    }
}

/** One item in the arranged Overview list: either a built-in [Section] or an extension `overview_card` [Card]. */
sealed interface ArrangedOverviewItem<out T> {
    val key: String
    val hidden: Boolean

    data class Section(
        val section: OverviewSectionId,
        override val key: String = section.key,
        override val hidden: Boolean = false,
    ) : ArrangedOverviewItem<Nothing>

    data class Card<T>(
        val card: T,
        val extension: String,
        val id: String,
        override val key: String = OverviewEntry.cardKey(extension, id),
        override val hidden: Boolean = false,
        val span: OverviewCardSpan = OverviewCardSpan.Half,
    ) : ArrangedOverviewItem<T>
}

/** Contiguous run of cards or a single built-in section, matching `overviewRuns` in `web/src/lib/overview-cards.ts`. */
sealed interface OverviewRun<out T> {
    val key: String

    data class Section(
        val section: OverviewSectionId,
        override val key: String,
        val hidden: Boolean,
    ) : OverviewRun<Nothing>

    data class Cards<T>(
        override val key: String,
        val cards: List<ArrangedOverviewItem.Card<T>>,
    ) : OverviewRun<T>
}

/**
 * Orders and annotates Android Overview sections and extension [cards] according to synced [prefs]
 * (`arrangeOverview` in `web/src/lib/overview-cards.ts`):
 * - Known entries from [prefs] keep their order, hidden flag (except [OverviewSectionId.alwaysShown]), and span.
 * - Unknown sections (such as Web's right-column system sections) and absent cards are skipped when drawing.
 * - Unmentioned built-in sections are inserted right after their default predecessor (first section at index 0).
 * - Unmentioned extension cards are inserted right after the last placed card (or at the end when none were placed),
 *   half-row by default. Only legacy extension slots with no arrangement and explicitly added dashboards
 *   start visible. New Core candidates remain available in the editor.
 */
fun <T> arrangeOverview(
    cards: List<T>,
    prefs: List<OverviewEntry>,
    extensionOf: (T) -> String,
    idOf: (T) -> String,
    defaultSections: List<OverviewSectionId> = OverviewSectionId.defaultOrder,
    alwaysShown: Set<OverviewSectionId> = OverviewSectionId.alwaysShown,
    isExtensionSlot: (T) -> Boolean = { false },
): List<ArrangedOverviewItem<T>> {
    val byKey = LinkedHashMap<String, Triple<T, String, String>>()
    for (card in cards) {
        val ext = extensionOf(card)
        val id = idOf(card)
        val key = OverviewEntry.cardKey(ext, id)
        if (key !in byKey) byKey[key] = Triple(card, ext, id)
    }
    val out = ArrayList<ArrangedOverviewItem<T>>(defaultSections.size + byKey.size)
    val placed = LinkedHashSet<String>()
    val allowedSections = defaultSections.toSet()

    for (entry in prefs) {
        if (entry.key in placed) continue
        when (entry) {
            is OverviewEntry.Section -> {
                val section = OverviewSectionId.fromWire(entry.section) ?: continue
                if (section !in allowedSections) continue
                out.add(
                    ArrangedOverviewItem.Section(
                        section = section,
                        key = entry.key,
                        hidden = entry.hidden && section !in alwaysShown,
                    ),
                )
            }
            is OverviewEntry.Card -> {
                val match = byKey[entry.key] ?: continue
                out.add(
                    ArrangedOverviewItem.Card(
                        card = match.first,
                        extension = match.second,
                        id = match.third,
                        key = entry.key,
                        hidden = entry.hidden,
                        span = entry.span,
                    ),
                )
            }
        }
        placed.add(entry.key)
    }

    // A cards-only hub cannot express section placement. Only local sections establish one here.
    val hasSections = out.any { it is ArrangedOverviewItem.Section }
    defaultSections.forEachIndexed { index, section ->
        if (section.key !in placed) {
            val insertAt = if (index == 0) 0 else {
                val prevIndex = out.indexOfFirst { it.key == defaultSections[index - 1].key }
                if (prevIndex >= 0) prevIndex + 1 else out.size
            }
            val hidden = section !in alwaysShown && (hasSections || !section.shownByDefault)
            out.add(insertAt, ArrangedOverviewItem.Section(section = section, hidden = hidden))
            placed.add(section.key)
        }
    }

    val lastCardIndex = out.indexOfLast { it is ArrangedOverviewItem.Card<*> }
    var insertCardAt = if (lastCardIndex < 0) out.size else lastCardIndex + 1
    for ((key, triple) in byKey) {
        if (key !in placed) {
            val shown = isDashboardOverviewCard(triple.second, triple.third) ||
                (prefs.isEmpty() && isExtensionSlot(triple.first) && !triple.second.startsWith("-"))
            out.add(
                insertCardAt++,
                ArrangedOverviewItem.Card(
                    card = triple.first,
                    extension = triple.second,
                    id = triple.third,
                    key = key,
                    hidden = !shown,
                    span = OverviewCardSpan.Half,
                ),
            )
            placed.add(key)
        }
    }
    return out
}

/** Groups contiguous extension cards into grid runs while keeping each built-in section standalone. */
fun <T> overviewRuns(items: List<ArrangedOverviewItem<T>>): List<OverviewRun<T>> {
    val out = ArrayList<OverviewRun<T>>()
    var currentCards: MutableList<ArrangedOverviewItem.Card<T>>? = null
    var runIndex = 0
    for (item in items) {
        when (item) {
            is ArrangedOverviewItem.Section -> {
                out.add(OverviewRun.Section(section = item.section, key = item.key, hidden = item.hidden))
                currentCards = null
            }
            is ArrangedOverviewItem.Card -> {
                val existing = currentCards
                if (existing != null) {
                    existing.add(item)
                } else {
                    val created = mutableListOf(item)
                    currentCards = created
                    out.add(OverviewRun.Cards(key = "cards:${runIndex++}", cards = created))
                }
            }
        }
    }
    return out
}

/**
 * Whether half-row cards pair two per row on wide/tablet layouts (`halvesPaired` in `web/src/lib/overview-cards.ts`):
 * true when at least two drawn half-width cards exist; a lone half card expands cleanly to full width.
 */
fun <T> halvesPaired(cards: List<ArrangedOverviewItem.Card<T>>, includeHidden: Boolean = false): Boolean =
    cards.count { (includeHidden || !it.hidden) && it.span == OverviewCardSpan.Half } > 1

/** Converts visible arranged items into clean wire entries (`entriesOf` in `web/src/lib/overview-edit.ts`). */
fun <T> entriesOf(items: List<ArrangedOverviewItem<T>>): List<OverviewEntry> =
    items.take(OVERVIEW_ENTRIES_MAX).map { item ->
        when (item) {
            is ArrangedOverviewItem.Section -> OverviewEntry.Section(section = item.section.wire, hidden = item.hidden)
            is ArrangedOverviewItem.Card -> OverviewEntry.Card(
                extension = item.extension,
                id = item.id,
                hidden = item.hidden,
                span = item.span,
            )
        }
    }

/**
 * Merges [editedList] back with entries from [previousPrefs] that this client did not project (Web-only sections,
 * another assistant's cards, temporarily absent cards), keeping each unprojected entry anchored after the entry
 * it previously followed (`written` in `web/src/lib/overview-edit.ts`).
 *
 * When [previousPrefs] contained no sections and the sections stay shown in their default order, writes cards only
 * so pre-sections hubs still accept the arrangement.
 */
fun <T> writtenOverviewPrefs(
    items: List<ArrangedOverviewItem<T>>,
    editedList: List<OverviewEntry>,
    previousPrefs: List<OverviewEntry>,
    defaultSections: List<OverviewSectionId> = OverviewSectionId.defaultOrder,
    alwaysShown: Set<OverviewSectionId> = OverviewSectionId.alwaysShown,
): List<OverviewEntry> {
    val known = editedList.mapTo(HashSet()) { it.key }
    val localSectionWires = defaultSections.mapTo(HashSet()) { it.wire }
    val kept = HashSet<String>()
    val after = LinkedHashMap<String, MutableList<OverviewEntry>>()

    val hadSections = previousPrefs.any { it is OverviewEntry.Section }
    val lastSectionKey = if (!hadSections) {
        editedList.lastOrNull { it is OverviewEntry.Section }?.key.orEmpty()
    } else ""
    var anchor = lastSectionKey

    for (entry in previousPrefs) {
        if (entry.key in known) {
            anchor = entry.key
        } else {
            val isUnprojectedLocalSection = entry is OverviewEntry.Section && entry.section in localSectionWires
            if (!isUnprojectedLocalSection && kept.add(entry.key)) {
                after.getOrPut(anchor) { mutableListOf() }.add(entry)
            }
        }
    }

    val out = ArrayList<OverviewEntry>(editedList.size + kept.size)
    after[""]?.let { out.addAll(it) }
    for (entry in editedList) {
        out.add(entry)
        after[entry.key]?.let { out.addAll(it) }
    }

    if (!hadSections) {
        val cardEntries = items.filterIsInstance<ArrangedOverviewItem.Card<T>>()
        fun drawnSignature(list: List<OverviewEntry>): String =
            arrangeOverview(
                cards = cardEntries,
                prefs = list,
                extensionOf = { it.extension },
                idOf = { it.id },
                defaultSections = defaultSections,
                alwaysShown = alwaysShown,
            ).joinToString(",") { "${it.key}:${it.hidden}" }

        val bare = out.filterNot { it is OverviewEntry.Section }
        if (drawnSignature(bare) == drawnSignature(out)) {
            return bare.take(OVERVIEW_ENTRIES_MAX)
        }
    }
    return out.take(OVERVIEW_ENTRIES_MAX)
}

/**
 * Re-applies local section placement over a cards-only list received from a pre-sections hub
 * (`keepSections` in `server/internal/assistant/navigation.go` and `web/src/lib/overview-cards.ts`).
 */
fun keepOverviewSections(stored: List<OverviewEntry>, incoming: List<OverviewEntry>): List<OverviewEntry> {
    if (incoming.isEmpty() ||
        incoming.any { it is OverviewEntry.Section } ||
        stored.none { it is OverviewEntry.Section }
    ) {
        return incoming
    }
    val out = ArrayList<OverviewEntry>(stored.size + incoming.size)
    var next = 0
    var after = -1
    for (entry in stored) {
        if (entry is OverviewEntry.Section) {
            out.add(entry)
        } else if (next < incoming.size) {
            out.add(incoming[next++])
            after = out.size
        }
    }
    val insertAt = if (after < 0) out.size else after
    if (next < incoming.size) {
        out.addAll(insertAt, incoming.subList(next, incoming.size))
    }
    return if (out.size > OVERVIEW_ENTRIES_MAX) incoming else out
}

/** Moves the entry with [key] earlier ([delta] = -1) or later ([delta] = +1). */
fun moveOverviewEntry(list: List<OverviewEntry>, key: String, delta: Int): List<OverviewEntry> {
    val i = list.indexOfFirst { it.key == key }
    val j = i + delta
    if (i < 0 || j !in list.indices) return list
    val next = list.toMutableList()
    next[i] = next[j].also { next[j] = next[i] }
    return next
}

/** Moves [fromKey] onto [targetKey], shifting intermediate entries by one. */
fun dropOverviewEntry(list: List<OverviewEntry>, fromKey: String, targetKey: String): List<OverviewEntry> {
    val from = list.indexOfFirst { it.key == fromKey }
    val to = list.indexOfFirst { it.key == targetKey }
    if (from < 0 || to < 0 || from == to) return list
    val next = list.toMutableList()
    val moved = next.removeAt(from)
    next.add(to, moved)
    return next
}

/** Updates visibility and/or card span for [key], respecting [alwaysShown] for built-in sections. */
fun changeOverviewEntry(
    list: List<OverviewEntry>,
    key: String,
    hidden: Boolean? = null,
    span: OverviewCardSpan? = null,
    alwaysShown: Set<OverviewSectionId> = OverviewSectionId.alwaysShown,
): List<OverviewEntry> = list.map { entry ->
    if (entry.key != key) entry
    else when (entry) {
        is OverviewEntry.Section -> {
            val section = OverviewSectionId.fromWire(entry.section)
            val resolvedHidden = (hidden ?: entry.hidden) && (section == null || section !in alwaysShown)
            entry.copy(hidden = resolvedHidden)
        }
        is OverviewEntry.Card -> entry.copy(
            hidden = hidden ?: entry.hidden,
            span = span ?: entry.span,
        )
    }
}
