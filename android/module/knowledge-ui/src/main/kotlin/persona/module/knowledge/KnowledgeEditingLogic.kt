package persona.module.knowledge

import androidx.annotation.StringRes
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.contentOrNull
import persona.core.contracts.api.*
import persona.core.designsystem.UiText
import java.util.Locale

// ── Confirmed facts ──────────────────────────────────────────────────────────

internal enum class ConfirmedFactsPhase { Edit, Saving, Refreshing, RefreshError }

internal data class ConfirmedFactsState(
    val editing: Boolean = false,
    val initial: String = "",
    val draft: String = "",
    val phase: ConfirmedFactsPhase = ConfirmedFactsPhase.Edit,
    val error: UiText? = null,
) {
    val canSave: Boolean get() = editing && phase == ConfirmedFactsPhase.Edit && draft != initial
    val busy: Boolean get() = phase == ConfirmedFactsPhase.Saving || phase == ConfirmedFactsPhase.Refreshing
}

internal val KnowledgeDetail.confirmedFactsValue: String
    get() = meta.string("pinned")

// ── Relationships ────────────────────────────────────────────────────────────

internal enum class RelationshipListField(val wire: String, @StringRes val labelRes: Int) {
    People("people", R.string.knowledge_ui_rel_list_people),
    Chats("chats", R.string.knowledge_ui_rel_list_chats),
    Projects("projects", R.string.knowledge_ui_rel_list_projects),
    Items("items", R.string.knowledge_ui_rel_list_items);

    companion object {
        fun forLinkGroup(detailKind: String, groupKind: KnowledgeKind): RelationshipListField? = when {
            detailKind == KnowledgeKind.Projects.wire && groupKind == KnowledgeKind.People -> People
            detailKind == KnowledgeKind.Projects.wire && groupKind == KnowledgeKind.Chats -> Chats
            detailKind == KnowledgeKind.Projects.wire && groupKind in RELATIONSHIP_ITEM_KINDS -> Items
            groupKind == KnowledgeKind.Projects && (detailKind == KnowledgeKind.People.wire ||
                detailKind == KnowledgeKind.Chats.wire || KnowledgeKind.fromWire(detailKind) in RELATIONSHIP_ITEM_KINDS) -> Projects
            detailKind == KnowledgeKind.People.wire && groupKind == KnowledgeKind.Chats -> Chats
            detailKind == KnowledgeKind.Chats.wire && groupKind == KnowledgeKind.People -> People
            else -> null
        }
    }
}

private val RELATIONSHIP_ITEM_KINDS = setOf(
    KnowledgeKind.Docs,
    KnowledgeKind.Meetings,
    KnowledgeKind.Events,
    KnowledgeKind.Recordings,
)

internal data class RelationshipEnd(
    val kind: KnowledgeKind,
    val id: String,
    val canonicalId: String,
    val name: String,
    val field: RelationshipListField,
    val member: String,
)

internal data class RelationshipRemoval(
    val first: RelationshipEnd,
    val second: RelationshipEnd,
    val targetKind: KnowledgeKind,
    val targetId: String,
    val baseUpdate: KnowledgeUpdate,
) {
    val ends: List<RelationshipEnd> get() = listOf(first, second)
}

internal data class RelationshipAllowance(
    val targetKind: KnowledgeKind,
    val targetId: String,
    val update: KnowledgeUpdate,
)

internal enum class RelationshipRemovalPhase { Confirm, Writing, Reading, RetryWrite, ReadError, Unconfirmed }

internal enum class RelationshipConfirmation { Excluded, Locked }

internal data class RelationshipRemovalState(
    val intent: RelationshipRemoval,
    val dialogOpen: Boolean = true,
    val phase: RelationshipRemovalPhase = RelationshipRemovalPhase.Confirm,
    val lockLists: Boolean = false,
    val writeAccepted: Boolean = false,
    val writeError: UiText? = null,
    val readError: UiText? = null,
) {
    val working: Boolean get() = phase == RelationshipRemovalPhase.Writing || phase == RelationshipRemovalPhase.Reading
}

internal data class RelationshipAllowFailure(val key: String, val message: UiText)

/** Matches Go `kb.SafeID` and Web `relationshipCanonicalId`. */
internal fun relationshipCanonicalId(kind: String, id: String): String {
    val lowered = if (kind == KnowledgeKind.Recordings.wire) id.lowercase(Locale.ROOT) else id
    val safe = lowered.replace(Regex("""[^\p{L}\p{N}._@+-]+"""), "_").trim('.', '_')
    val out = StringBuilder()
    var bytes = 0
    for (ch in safe) {
        val charBytes = ch.toString().toByteArray(Charsets.UTF_8).size
        if (bytes + charBytes > 120) break
        bytes += charBytes
        out.append(ch)
    }
    return out.toString()
}

private data class RelationshipPair(
    val aKind: KnowledgeKind,
    val bKind: KnowledgeKind,
    val aid: String,
    val af: RelationshipListField,
    val bf: RelationshipListField,
    val reverse: Boolean,
    val bid: String,
    val am: String,
    val bm: String,
)

private fun relationshipPair(detail: KnowledgeDetail, linked: KnowledgeEntry): RelationshipPair? {
    val aKind = KnowledgeKind.fromWire(detail.kind) ?: return null
    val bKind = KnowledgeKind.fromWire(linked.kind) ?: return null
    val aid = detail.meta.string("id").ifBlank { detail.id }
    val af: RelationshipListField
    val bf: RelationshipListField
    var reverse = false
    when {
        aKind == KnowledgeKind.Projects && bKind == KnowledgeKind.People -> {
            af = RelationshipListField.People; bf = RelationshipListField.Projects
        }
        aKind == KnowledgeKind.Projects && bKind == KnowledgeKind.Chats -> {
            af = RelationshipListField.Chats; bf = RelationshipListField.Projects
        }
        aKind == KnowledgeKind.Projects && bKind in RELATIONSHIP_ITEM_KINDS -> {
            af = RelationshipListField.Items; bf = RelationshipListField.Projects; reverse = true
        }
        bKind == KnowledgeKind.Projects && (aKind == KnowledgeKind.People || aKind == KnowledgeKind.Chats || aKind in RELATIONSHIP_ITEM_KINDS) -> {
            af = RelationshipListField.Projects
            bf = when (aKind) {
                KnowledgeKind.People -> RelationshipListField.People
                KnowledgeKind.Chats -> RelationshipListField.Chats
                else -> RelationshipListField.Items
            }
        }
        aKind == KnowledgeKind.People && bKind == KnowledgeKind.Chats -> {
            af = RelationshipListField.Chats; bf = RelationshipListField.People
        }
        aKind == KnowledgeKind.Chats && bKind == KnowledgeKind.People -> {
            af = RelationshipListField.People; bf = RelationshipListField.Chats
        }
        else -> return null
    }
    val bid = relationshipCanonicalId(linked.kind, linked.id)
    val am = if (af == RelationshipListField.Items) "${linked.kind}/$bid" else linked.id
    val bm = if (bf == RelationshipListField.Items) "${detail.kind}/${detail.id}" else aid
    return RelationshipPair(aKind, bKind, aid, af, bf, reverse, bid, am, bm)
}

/** Strict string-list extraction: returns null unless the JSON value is an array containing only string primitives. */
private fun JsonObject?.strictStringList(key: String): List<String>? {
    val arr = this?.get(key) as? JsonArray ?: return null
    val out = ArrayList<String>(arr.size)
    for (element in arr) {
        val primitive = element as? JsonPrimitive ?: return null
        if (!primitive.isString) return null
        out += primitive.contentOrNull ?: return null
    }
    return out
}

/** Detail.links also includes provenance. Only raw membership in a supported relationship list is editable. */
internal fun relationshipRemoval(detail: KnowledgeDetail, name: String, linked: KnowledgeEntry): RelationshipRemoval? {
    val p = relationshipPair(detail, linked) ?: return null
    val members = detail.meta.strictStringList(p.af.wire) ?: return null
    if (p.am !in members) return null
    val targetKind = if (p.reverse) p.bKind else p.aKind
    val targetId = if (p.reverse) linked.id else p.aid
    val removeId = if (p.reverse) p.aid else linked.id
    val update = when {
        p.reverse || p.af == RelationshipListField.Projects -> KnowledgeUpdate(removeProjects = listOf(removeId))
        p.af == RelationshipListField.People -> KnowledgeUpdate(removePeople = listOf(removeId))
        p.af == RelationshipListField.Chats -> KnowledgeUpdate(removeChats = listOf(removeId))
        else -> return null
    }
    return RelationshipRemoval(
        first = RelationshipEnd(p.aKind, p.aid, detail.id, name, p.af, p.am),
        second = RelationshipEnd(p.bKind, linked.id, p.bid, linked.name, p.bf, p.bm),
        targetKind = targetKind,
        targetId = targetId,
        baseUpdate = update,
    )
}

/** Adds explicit `lock_lists` to a relationship removal update. */
internal fun removalUpdate(removal: RelationshipRemoval, lockLists: Boolean): KnowledgeUpdate =
    removal.baseUpdate.copy(lockLists = lockLists)

/** A link in `detail.removed` that the detail's own `meta.excluded` keeps out, and the update that allows it again. */
internal fun relationshipAllowance(detail: KnowledgeDetail, removed: KnowledgeEntry): RelationshipAllowance? {
    val p = relationshipPair(detail, removed) ?: return null
    val excluded = (detail.meta?.get("excluded") as? JsonObject)?.strictStringList(p.af.wire) ?: return null
    if (p.am !in excluded) return null
    val targetKind = if (p.reverse) p.bKind else p.aKind
    val targetId = if (p.reverse) removed.id else p.aid
    val allowId = if (p.reverse) p.aid else removed.id
    val update = when {
        p.reverse || p.af == RelationshipListField.Projects -> KnowledgeUpdate(allowProjects = listOf(allowId))
        p.af == RelationshipListField.People -> KnowledgeUpdate(allowPeople = listOf(allowId))
        p.af == RelationshipListField.Chats -> KnowledgeUpdate(allowChats = listOf(allowId))
        else -> return null
    }
    return RelationshipAllowance(targetKind, targetId, update)
}

internal fun matchesRemovalEnd(removal: RelationshipRemoval, detail: KnowledgeDetail?, index: Int): Boolean {
    val end = removal.ends.getOrNull(index) ?: return false
    return detail != null && detail.kind == end.kind.wire && detail.id == end.canonicalId
}

/**
 * Both lists must be without the link, keep it out in `meta.excluded`, and be user-held (not held by an extension in
 * `meta.provenance`); with [lockLists], both lists must also appear in `meta.locked_fields`.
 */
internal fun removalConfirmed(removal: RelationshipRemoval, details: List<KnowledgeDetail?>, lockLists: Boolean): Boolean {
    if (details.size < 2) return false
    return removal.ends.indices.all { i ->
        val end = removal.ends[i]
        val d = details[i] ?: return@all false
        if (!matchesRemovalEnd(removal, d, i)) return@all false
        val meta = d.meta
        val rawMembers = meta?.get(end.field.wire)
        val membersAbsent = rawMembers == null || (meta.strictStringList(end.field.wire)?.let { end.member !in it } == true)
        val excluded = (meta?.get("excluded") as? JsonObject)?.strictStringList(end.field.wire)
        val excludedHas = excluded != null && end.member in excluded
        val locks = meta.strictStringList("locked_fields")
        val lockOk = !lockLists || (locks != null && end.field.wire in locks)
        val provenance = meta?.get("provenance")
        val userHeld = provenance == null || (provenance is JsonObject && end.field.wire !in provenance)
        membersAbsent && excludedHas && lockOk && userHeld
    }
}

/** Relationship list fields currently locked in `detail.meta.locked_fields`. */
internal fun lockedRelationshipFields(detail: KnowledgeDetail): Set<RelationshipListField> {
    val locks = detail.meta.strings("locked_fields").toSet()
    return RelationshipListField.entries.filterTo(LinkedHashSet()) { it.wire in locks }
}

// ── Project lessons ──────────────────────────────────────────────────────────

internal const val LESSON_TEXT_MAX = 200
internal const val LESSONS_SHOWN = 5

internal data class ProjectLessonsState(
    val supported: Boolean = true,
    val loaded: Boolean = false,
    val list: ProjectLessonsList? = null,
    val editing: ProjectLesson? = null,
    val editDraft: String = "",
    val editBusy: Boolean = false,
    val editError: UiText? = null,
    val deleting: ProjectLesson? = null,
    val deleteBusy: Boolean = false,
    val deleteError: UiText? = null,
    val notice: UiText? = null,
) {
    val editTrimmed: String get() = editDraft.trim()
    val editOverLimit: Boolean get() = lessonCodePointCount(editDraft) > LESSON_TEXT_MAX
    val canSaveEdit: Boolean
        get() = editing != null && !editBusy && editTrimmed.isNotEmpty() && !editOverLimit && editTrimmed != editing.text
}

internal fun lessonCodePointCount(text: String): Int = text.codePointCount(0, text.length)

// ── Project tree ─────────────────────────────────────────────────────────────

internal const val SUGGESTED_TREE_DEPTH = 3

internal data class TreeMoveVerdict(
    val ok: Boolean,
    val why: TreeMoveRefusal? = null,
    val warnDepth: Int? = null,
)

internal enum class TreeMoveRefusal { Self, Below, Here }

internal data class ProjectTreeMoveTarget(
    /** Null means top level (no parent). */
    val id: String?,
    val name: String,
    val depth: Int,
    val verdict: TreeMoveVerdict,
)

internal data class ProjectTreeUndoBanner(
    val message: UiText,
    val targetProjectId: String,
    val undoUpdate: KnowledgeUpdate,
)

internal data class ProjectTreeWorkState(
    val busy: Boolean = false,
    val loadingTargets: Boolean = false,
    val projects: List<KnowledgeEntry> = emptyList(),
    val error: UiText? = null,
    val undo: ProjectTreeUndoBanner? = null,
)

/** Live projects (not merged/ignored) and cycle-safe child -> parent map matching `web/src/lib/kb-tree.ts`. */
internal fun projectTreeParents(list: List<KnowledgeEntry>): Pair<List<KnowledgeEntry>, Map<String, String>> {
    val live = list.filter { it.isProject && it.projectStatus !in setOf("merged", "ignored") }
    val ids = live.mapTo(HashSet()) { it.id }
    val parents = LinkedHashMap<String, String>()
    for (entry in live) {
        val parent = entry.parent?.trim().orEmpty()
        if (parent.isNotEmpty() && parent in ids && parent != entry.id) {
            parents[entry.id] = parent
        }
    }
    for (entry in live) {
        val seen = HashSet<String>()
        var at: String? = entry.id
        while (at != null) {
            if (!seen.add(at)) {
                parents.remove(entry.id)
                break
            }
            at = parents[at]
        }
    }
    return live to parents
}

/** 1 at top level. */
internal fun projectTreeDepth(parents: Map<String, String>, id: String): Int {
    var depth = 1
    val seen = hashSetOf(id)
    var at = parents[id]
    while (at != null && seen.add(at)) {
        depth++
        at = parents[at]
    }
    return depth
}

/** All descendants of [id] at any depth. */
internal fun projectTreeBelow(parents: Map<String, String>, id: String): Set<String> {
    val out = HashSet<String>()
    var grew = true
    while (grew) {
        grew = false
        for ((child, parent) in parents) {
            if (child !in out && (parent == id || parent in out)) {
                out += child
                grew = true
            }
        }
    }
    return out
}

/** Validates whether [child] can move under [target] (null = top level), mirroring `canMove` in `web/src/lib/kb-tree.ts`. */
internal fun canMoveProject(parents: Map<String, String>, child: String, target: String?): TreeMoveVerdict {
    if (target == child) return TreeMoveVerdict(ok = false, why = TreeMoveRefusal.Self)
    val kids = projectTreeBelow(parents, child)
    if (target != null && target in kids) return TreeMoveVerdict(ok = false, why = TreeMoveRefusal.Below)
    if (parents[child] == target) return TreeMoveVerdict(ok = false, why = TreeMoveRefusal.Here)
    var height = 0
    val childDepth = projectTreeDepth(parents, child)
    for (k in kids) {
        height = maxOf(height, projectTreeDepth(parents, k) - childDepth)
    }
    val deepest = (if (target != null) projectTreeDepth(parents, target) + 1 else 1) + height
    return if (deepest > SUGGESTED_TREE_DEPTH) TreeMoveVerdict(ok = true, warnDepth = deepest)
    else TreeMoveVerdict(ok = true)
}

/** Ordered move destinations: Top level first, then every other live project in DFS alphabetical tree order. */
internal fun orderedMoveTargets(
    list: List<KnowledgeEntry>,
    projectId: String,
    topLevelLabel: String,
): List<ProjectTreeMoveTarget> {
    val (live, parents) = projectTreeParents(list)
    val kids = LinkedHashMap<String, MutableList<KnowledgeEntry>>()
    for (entry in live.sortedWith(compareBy(String.CASE_INSENSITIVE_ORDER) { it.name })) {
        val parent = parents[entry.id].orEmpty()
        kids.getOrPut(parent) { mutableListOf() } += entry
    }
    val ordered = mutableListOf<Pair<KnowledgeEntry, Int>>()
    fun walk(parent: String, depth: Int) {
        for (entry in kids[parent].orEmpty()) {
            ordered += entry to depth
            walk(entry.id, depth + 1)
        }
    }
    walk("", 0)
    val result = mutableListOf(
        ProjectTreeMoveTarget(null, topLevelLabel, 0, canMoveProject(parents, projectId, null)),
    )
    for ((entry, depth) in ordered) {
        if (entry.id == projectId) continue
        result += ProjectTreeMoveTarget(entry.id, entry.name, depth + 1, canMoveProject(parents, projectId, entry.id))
    }
    return result
}

// ── Detail ?q= search matches & Markdown highlight ───────────────────────────

internal const val MATCHES_SHOWN = 5

internal sealed interface KnowledgeMatchSource {
    data class ChatDay(val day: String) : KnowledgeMatchSource
    data object Profile : KnowledgeMatchSource
    data object Timeline : KnowledgeMatchSource
    data object Details : KnowledgeMatchSource
    data object Transcript : KnowledgeMatchSource
    data object Minutes : KnowledgeMatchSource
    data object Recap : KnowledgeMatchSource
    data class File(val name: String) : KnowledgeMatchSource
}

internal data class KnowledgeMatchView(
    val source: KnowledgeMatchSource,
    val text: String,
    val day: String?,
)

internal fun matchView(match: KnowledgeMatch): KnowledgeMatchView {
    val day = match.day?.takeIf { it.isNotBlank() }
    if (day != null) {
        val msg = parseMessageLine(match.line)
        return KnowledgeMatchView(
            source = KnowledgeMatchSource.ChatDay(day),
            text = if (msg.sender.isNotEmpty()) "${msg.sender}: ${msg.text}" else msg.text,
            day = day,
        )
    }
    val file = match.path.substringAfterLast('/')
    val source = when (file) {
        "summary.md" -> KnowledgeMatchSource.Profile
        "log.md" -> KnowledgeMatchSource.Timeline
        "transcript.md" -> KnowledgeMatchSource.Transcript
        "minutes.md" -> KnowledgeMatchSource.Minutes
        "recap.md" -> KnowledgeMatchSource.Recap
        else -> if (file.endsWith(".json")) KnowledgeMatchSource.Details else KnowledgeMatchSource.File(file)
    }
    return KnowledgeMatchView(source = source, text = cleanHitLine(match.line), day = null)
}

internal fun cleanHitLine(line: String): String {
    var text = line.trim()
    for (prefix in listOf("- ", "* ", "## ", "# ")) if (text.startsWith(prefix)) text = text.removePrefix(prefix)
    if (text.startsWith("\"")) text.indexOf("\": ").takeIf { it >= 0 }?.let { text = text.substring(it + 3) }
    return text.trim(' ', ',', '"')
}

/**
 * Safely wraps search-term occurrences in Markdown prose with `==...==` so `PersonaGfmFlavourDescriptor` renders them
 * with `palette.marker` / `palette.onMarker`. Leaves fenced code blocks, inline code spans, link destinations, and
 * existing `==` highlights untouched.
 */
internal fun highlightMarkdownForQuery(markdown: String, query: String?): String {
    val q = query?.trim().orEmpty()
    if (q.isEmpty() || markdown.isEmpty()) return markdown
    val lines = markdown.split("\n")
    val out = ArrayList<String>(lines.size)
    var inFence = false
    for (line in lines) {
        val trimmed = line.trimStart()
        if (trimmed.startsWith("```") || trimmed.startsWith("~~~")) {
            inFence = !inFence
            out += line
            continue
        }
        if (inFence) {
            out += line
            continue
        }
        out += highlightMarkdownLine(line, q)
    }
    return out.joinToString("\n")
}

private val PROTECTED_MARKDOWN_SPAN = Regex("""(`[^`]+`|\[[^\]]*]\([^)]*\)|https?://\S+|==[^=]+==)""")

private fun highlightMarkdownLine(line: String, query: String): String {
    val result = StringBuilder(line.length)
    var cursor = 0
    for (match in PROTECTED_MARKDOWN_SPAN.findAll(line)) {
        if (match.range.first > cursor) {
            result.append(wrapPlainSegmentWithHighlight(line.substring(cursor, match.range.first), query))
        }
        result.append(match.value)
        cursor = match.range.last + 1
    }
    if (cursor < line.length) {
        result.append(wrapPlainSegmentWithHighlight(line.substring(cursor), query))
    }
    return result.toString()
}

private fun wrapPlainSegmentWithHighlight(segment: String, query: String): String {
    val ranges = queryRanges(segment, query)
    if (ranges.isEmpty()) return segment
    val out = StringBuilder(segment.length + ranges.size * 4)
    var at = 0
    for (range in ranges) {
        out.append(segment, at, range.first)
        val hit = segment.substring(range.first, range.last + 1)
        if ('=' in hit) out.append(hit) else out.append("==").append(hit).append("==")
        at = range.last + 1
    }
    out.append(segment, at, segment.length)
    return out.toString()
}

// ── Chat In Inbox & recent message linkage ───────────────────────────────────

internal enum class ChatInboxDisplayTier { Action, Working, Fyi, Noise, None }

/** Effective display tier matching `inboxTier` in `web/src/views/knowledge/KBInbox.tsx`. */
internal fun effectiveInboxTier(item: KnowledgeChatInboxItem): ChatInboxDisplayTier {
    val open = item.doneAt.isNullOrBlank()
    val status = item.status
    if (open && status != null) {
        return when (status) {
            KnowledgeChatInboxStatus.Working -> ChatInboxDisplayTier.Working
            KnowledgeChatInboxStatus.Fyi -> ChatInboxDisplayTier.Fyi
            KnowledgeChatInboxStatus.Noise -> ChatInboxDisplayTier.Noise
            KnowledgeChatInboxStatus.Action, KnowledgeChatInboxStatus.Unknown -> ChatInboxDisplayTier.Action
        }
    }
    return when (item.tier) {
        null -> ChatInboxDisplayTier.None
        KnowledgeChatInboxTier.Working -> ChatInboxDisplayTier.Working
        KnowledgeChatInboxTier.Fyi -> ChatInboxDisplayTier.Fyi
        KnowledgeChatInboxTier.Noise -> ChatInboxDisplayTier.Noise
        KnowledgeChatInboxTier.Action, KnowledgeChatInboxTier.Unknown -> ChatInboxDisplayTier.Action
    }
}

internal data class KnowledgeMessageLine(
    val time: String,
    val sender: String,
    val text: String,
)

internal data class KnowledgeRecentDay(
    val day: String?,
    val messages: List<KnowledgeMessageLine>,
)

private val MESSAGE_TIME_PREFIX = Regex("""^(\d\d:\d\d) ([\s\S]*)$""")
private val RECENT_DAY_HEADING = Regex("""^## (\d{4}-\d{2}-\d{2})\s*$""")

/** Mirrors `parseMessageLine` in `web/src/lib/kb.ts`. */
internal fun parseMessageLine(raw: String): KnowledgeMessageLine {
    val t = if (raw.startsWith("- ")) raw.substring(2) else raw
    val m = MESSAGE_TIME_PREFIX.matchEntire(t)
    if (m != null) {
        val rest = m.groupValues[2]
        val colon = rest.indexOf(": ")
        if (colon >= 0) {
            return KnowledgeMessageLine(
                time = m.groupValues[1],
                sender = rest.substring(0, colon),
                text = tidyMessage(rest.substring(colon + 2)),
            )
        }
    }
    return KnowledgeMessageLine(time = "", sender = "", text = tidyMessage(t))
}

private fun tidyMessage(s: String): String = s.replace(Regex("""\n[ \t]+"""), "\n").trim()

/** Mirrors `parseRecent` in `web/src/lib/kb.ts`. */
internal fun parseRecent(text: String?): List<KnowledgeRecentDay> {
    if (text.isNullOrBlank()) return emptyList()
    val out = mutableListOf<Pair<String?, MutableList<KnowledgeMessageLine>>>()
    val raw = mutableListOf<String>()
    var cur: Pair<String?, MutableList<KnowledgeMessageLine>>? = null
    fun flush() {
        val current = cur ?: return
        if (raw.isNotEmpty()) {
            current.second += parseMessageLine(raw.joinToString("\n"))
            raw.clear()
        }
    }
    for (line in text.split("\n")) {
        val heading = RECENT_DAY_HEADING.matchEntire(line)
        when {
            heading != null -> {
                flush()
                cur = heading.groupValues[1] to mutableListOf()
                out += cur!!
            }
            line.startsWith("- ") -> {
                flush()
                if (cur == null) {
                    cur = null to mutableListOf()
                    out += cur!!
                }
                raw += line
            }
            line.firstOrNull()?.isWhitespace() == true && raw.isNotEmpty() -> {
                raw += line
            }
            line.trim().isNotEmpty() && line.trim() != "…" -> {
                flush()
                if (cur == null) {
                    cur = null to mutableListOf()
                    out += cur!!
                }
                raw += line
            }
        }
    }
    flush()
    return out.filter { it.second.isNotEmpty() }.map { KnowledgeRecentDay(it.first, it.second) }
}

internal fun messageRowKey(day: String?, message: KnowledgeMessageLine): String =
    listOf(day.orEmpty(), message.time, message.sender, message.text).joinToString("\u0000")

/** Maps each linked recent message row to the first (newest) Inbox item naming it, mirroring `inboxOfRows`. */
internal fun inboxOfRows(items: List<KnowledgeChatInboxItem>?): Map<String, KnowledgeChatInboxItem> {
    if (items.isNullOrEmpty()) return emptyMap()
    val out = LinkedHashMap<String, KnowledgeChatInboxItem>()
    for (item in items) {
        for (line in item.messages.orEmpty()) {
            val key = messageRowKey(line.day, parseMessageLine(line.line))
            out.putIfAbsent(key, item)
        }
    }
    return out
}
