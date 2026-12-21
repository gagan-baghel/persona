package persona.core.domain

import kotlinx.serialization.Serializable
import persona.core.contracts.ProtocolCompatibility
import persona.core.contracts.api.SkillCatalogEntry
import persona.core.contracts.contextBody
import java.util.Locale

/**
 * Explicit skill (or scheduled file) selection carried as a leading `<persona-context>` block.
 * Aligns byte-for-byte with Web `web/src/lib/skill-mentions.ts` and `server/internal/assistantskills/references.go`.
 */
@Serializable
data class SkillContextRef(
    val id: String,
    val kind: String,
    val title: String,
    val url: String = "",
    val text: String = "",
    val attrs: Map<String, String> = emptyMap(),
) {
    val skillRef: String get() = attrs["ref"].orEmpty()

    /** Canonical `<persona-context kind="skill" title="…" url="…" ref="…">\nbody\n</persona-context>`. */
    fun toXml(): String {
        val extra = attrs.entries
            .filter { (k, _) -> attrNamePattern.matches(k) && k != "kind" && k != "title" && k != "url" }
            .joinToString("") { (k, v) -> " $k=\"${escapeXmlAttr(v)}\"" }
        return "<persona-context kind=\"${escapeXmlAttr(kind)}\" title=\"${escapeXmlAttr(title)}\" url=\"${escapeXmlAttr(url)}\"$extra>\n" +
            contextBody(text) + "\n</persona-context>"
    }

    companion object {
        const val KIND_SKILL = "skill"
        const val KIND_FILE = "file"
        const val KIND_SKILL_INSTRUCTIONS = "skill-instructions"

        private val attrNamePattern = Regex("^[a-z_]+$")
        private fun escapeXmlAttr(value: String): String = value
            .replace("&", "&amp;")
            .replace("\"", "&quot;")
            .replace("<", "&lt;")
            .replace(">", "&gt;")
    }
}

/** Result of splitting leading explicit skill selections from a composer draft or message. */
data class SplitSkillDraft(
    val text: String,
    val skills: List<SkillContextRef>,
)

/** Whether a `/` query (what follows `/`) should search the active skill catalog; bare `/` stays command-only. */
fun hasSlashSkillQuery(query: String?): Boolean = !query.isNullOrBlank()

/**
 * Rank matching skills for a non-empty `/` keyword query; bare `/` returns no skills.
 * Order matches Web `rankSlashSkills` / `rankCommands`:
 * 0 = exact name match, 1 = name prefix, 2 = name contains, 3 = description contains; ties keep input order.
 */
fun rankSlashSkills(skills: List<SkillCatalogEntry>, query: String): List<SkillCatalogEntry> {
    if (!hasSlashSkillQuery(query) || skills.isEmpty()) return emptyList()
    val q = query.trim().lowercase(Locale.ROOT)
    return skills.mapIndexedNotNull { index, skill ->
        val name = skill.name.removePrefix("/").lowercase(Locale.ROOT)
        val rank = when {
            name == q -> 0
            name.startsWith(q) -> 1
            name.contains(q) -> 2
            skill.description.orEmpty().lowercase(Locale.ROOT).contains(q) -> 3
            else -> -1
        }
        if (rank >= 0) Triple(rank, index, skill) else null
    }.sortedWith(compareBy<Triple<Int, Int, SkillCatalogEntry>>({ it.first }, { it.second }))
        .map { it.third }
}

/** Filter skills for the `@` mention panel by name or description (case-insensitive), keeping duplicate names with distinct IDs. */
fun matchingSkills(skills: List<SkillCatalogEntry>, query: String): List<SkillCatalogEntry> {
    if (skills.isEmpty()) return emptyList()
    val q = query.lowercase(Locale.ROOT)
    if (q.isEmpty()) return skills
    return skills.filter { skill ->
        "${skill.name}\n${skill.description.orEmpty()}".lowercase(Locale.ROOT).contains(q)
    }
}

/** Build the explicit `<persona-context kind="skill" ref="…">` selection for a picked catalog entry. */
fun skillContext(skill: SkillCatalogEntry): SkillContextRef {
    val body = listOfNotNull(
        skill.source.takeIf(String::isNotBlank),
        skill.description?.takeIf(String::isNotBlank),
    ).joinToString("\n")
    return SkillContextRef(
        id = "skill:${skill.id}",
        kind = SkillContextRef.KIND_SKILL,
        title = skill.name,
        url = "",
        text = body,
        attrs = mapOf("ref" to skill.id),
    )
}

/** Add a picked skill selection to [existing], deduplicating by opaque selection [SkillContextRef.id]. */
fun addSkillContext(existing: List<SkillContextRef>, selection: SkillContextRef): List<SkillContextRef> =
    if (existing.any { it.id == selection.id }) existing else existing + selection

/** Remove a picked skill selection by [id]. */
fun removeSkillContext(existing: List<SkillContextRef>, id: String): List<SkillContextRef> =
    existing.filterNot { it.id == id }

/**
 * Serialize explicit skill selections ahead of [text], matching Web `skillDraft`.
 * Never infers selections from ordinary `@` text.
 */
fun skillDraft(refs: List<SkillContextRef>, text: String): String {
    val skills = LinkedHashMap<String, SkillContextRef>()
    for (ref in refs) {
        if (ref.kind == SkillContextRef.KIND_SKILL && ref.skillRef.isNotEmpty() && ref.id !in skills) {
            skills[ref.id] = ref
        }
    }
    if (skills.isEmpty()) return text
    return "${skills.values.joinToString("\n") { it.toXml() }}\n\n$text"
}

/** Rebuild an editable message string preserving only explicit `kind="skill"` contexts ahead of [text]. */
fun skillEditText(contexts: List<MessageContext>, text: String): String {
    val refs = contexts.mapNotNull { ctx ->
        val ref = ctx.attributes["ref"]?.takeIf(String::isNotEmpty) ?: return@mapNotNull null
        if (ctx.kind != SkillContextRef.KIND_SKILL) return@mapNotNull null
        SkillContextRef(
            id = "skill:$ref",
            kind = SkillContextRef.KIND_SKILL,
            title = ctx.title,
            url = ctx.url.orEmpty(),
            text = ctx.body,
            attrs = ctx.attributes,
        )
    }
    return skillDraft(refs, text)
}

private val skillContextAttrPattern = Regex("([\\w-]+)\\s*=\\s*(?:\"([^\"]*)\"|'([^']*)')")
private val scheduledSeparator = Regex("^[ \\t\\r]*\\n[ \\t\\r]*\\n")
private val asciiSpaceOnly = Regex("^[ \\t\\r\\n\\u000c]*$")

/**
 * Pull only leading explicit skill selections (and scheduled file selections when [includeFiles] is true) back into
 * removable chips while preserving non-skill context blocks verbatim and never inferring skills from prose or `@text`.
 * Aligns with Web `splitSkillDraft` and server `promptcontent.Split`.
 */
fun splitSkillDraft(raw: String, includeFiles: Boolean = false): SplitSkillDraft {
    val skills = mutableListOf<SkillContextRef>()
    val kept = mutableListOf<String>()
    val (blocks, _) = ProtocolCompatibility.findLeadingContextBlocks(raw)
    var pos = 0
    for (block in blocks) {
        val gap = raw.substring(pos, block.start)
        if (includeFiles && !asciiSpaceOnly.matches(gap)) break
        if (includeFiles && pos > 0) {
            val separator = scheduledSeparator.find(gap)
            if (separator != null) {
                pos += separator.value.length
                break
            }
        }
        val attrs = skillContextAttrPattern.findAll(block.attributes).associate { match ->
            match.groupValues[1] to decodeXmlEntities(match.groupValues[2].ifEmpty { match.groupValues[3] })
        }
        val kind = attrs["kind"].orEmpty()
        val title = attrs["title"].orEmpty()
        val url = attrs["url"].orEmpty()
        val restAttrs = attrs - setOf("kind", "title", "url")
        val refValue = restAttrs["ref"].orEmpty()
        val pathValue = restAttrs["path"].orEmpty()
        when {
            (kind == SkillContextRef.KIND_SKILL && refValue.isNotEmpty()) ||
                (includeFiles && kind == SkillContextRef.KIND_FILE && pathValue.isNotEmpty()) -> {
                val id = "$kind:${if (kind == SkillContextRef.KIND_FILE) pathValue else refValue}"
                if (skills.none { it.id == id }) {
                    skills += SkillContextRef(
                        id = id,
                        kind = kind,
                        title = title,
                        url = url,
                        text = decodeXmlEntities(block.body).trim(),
                        attrs = restAttrs,
                    )
                }
            }
            kind != SkillContextRef.KIND_SKILL_INSTRUCTIONS -> {
                kept += raw.substring(block.start, block.end).trim()
            }
        }
        pos = block.end
    }
    var rest = raw.substring(pos)
    if (includeFiles && pos > 0) {
        scheduledSeparator.find(rest)?.let { rest = rest.substring(it.value.length) }
    }
    if (skills.isEmpty() && !raw.contains("kind=\"${SkillContextRef.KIND_SKILL_INSTRUCTIONS}\"")) {
        return SplitSkillDraft(text = raw, skills = emptyList())
    }
    val body = if (includeFiles) rest else rest.trimStart()
    val combined = (kept + body).filter { it.isNotEmpty() }.joinToString("\n\n")
    return SplitSkillDraft(text = combined, skills = skills)
}
