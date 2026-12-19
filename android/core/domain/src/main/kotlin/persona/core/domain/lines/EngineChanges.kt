package persona.core.domain.lines

import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.domain.MessageContext
import persona.core.domain.parseContexts

/** One handoff recorded in the first message a new engine receives. */
data class EngineChange(
    val from: String,
    val to: String,
    val model: String?,
    val resumed: Boolean,
    val handoff: String,
    val compact: CompactHandoffReference? = null,
)

data class CompactHandoffReference(val id: String, val todoId: String, val fromTier: String?, val toTier: String?)

object EngineChanges {
    fun fromContext(context: MessageContext, collaborationRoles: Boolean = false): EngineChange? {
        if (context.kind != "engine-switch") return null
        val from = context.attributes["from"]?.trim().orEmpty()
        val to = context.attributes["to"]?.trim().orEmpty()
        val model = context.attributes["model"]?.trim()?.takeIf(String::isNotEmpty)
        val id = context.attributes["handoff_id"]?.takeIf(String::isNotBlank)
        val todo = context.attributes["todo_id"]?.takeIf(String::isNotBlank)
        if (collaborationRoles && id != null && todo != null && from.isNotEmpty() && to.isNotEmpty()) {
            val compact = CompactHandoffReference(id, todo, context.attributes["from_tier"], context.attributes["to_tier"])
            return EngineChange(from, to, model, resumed = false, context.body, compact)
        }
        if (from == to || from !in engines || to !in engines) return null
        return EngineChange(from, to, model, context.attributes["resumed"] == "1", context.body)
    }

    fun of(line: ChatLine, collaborationRoles: Boolean = false): EngineChange? {
        val row = (line as? ChatLine.Row)?.row?.takeIf { it.type == "user" } ?: return null
        val text = row.item?.text?.takeIf { "engine-switch" in it } ?: return null
        return parseContexts(text).first.firstNotNullOfOrNull { fromContext(it, collaborationRoles) }
    }

    /** Keep the divider with the exchange, including a photo row immediately before the text. */
    fun mark(lines: List<ChatLine>, collaborationRoles: Boolean = false, compactOnly: Boolean = false): List<ChatLine> {
        val marks = lines.mapIndexedNotNull { index, line ->
            of(line, collaborationRoles)?.takeIf { !compactOnly || it.compact != null }?.let { change ->
                val at = if (lines.getOrNull(index - 1) is ChatLine.UserImages) index - 1 else index
                at to ChatLine.EngineChanged("engine-" + line.id, change)
            }
        }.toMap()
        if (marks.isEmpty()) return lines
        return buildList(lines.size + marks.size) {
            lines.forEachIndexed { index, line ->
                marks[index]?.let(::add)
                add(line)
            }
        }
    }

    /** A listed session keeps its own link. Only a unique, active successor on its computer may replace it. */
    fun home(rows: List<Session>, previous: SessionKey): Session? {
        if (rows.any { it.key == previous && !it.archived }) return null
        return rows.filter { row ->
            row.machineId == previous.machineId && !row.assistant && !row.archived &&
                row.sessionId != previous.sessionId && row.engineHistory.any { it.sessionId == previous.sessionId }
        }.singleOrNull()
    }

    private val engines = setOf("claude", "codex")
}
