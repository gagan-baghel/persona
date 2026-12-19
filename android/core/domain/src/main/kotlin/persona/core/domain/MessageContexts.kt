package persona.core.domain

import persona.core.contracts.ProtocolCompatibility

import persona.core.contracts.CoreText.Key
import persona.core.contracts.CoreText

/**
 * One `<persona-context kind="…" title="…" url="…">body</persona-context>` block of a message: a piece of a page picked on
 * the phone, or part of what a Feishu `/agent` request hands its agent (instructions, where it was asked, the chat
 * before it, a document). [kind] is `context`, `edit`, `instructions`, `doc`…; [url] is null when missing or blank;
 * [body] may be empty, and the hub may have cut it (it then ends with the Chinese "…(truncated, N bytes total)" mark).
 */
data class MessageContext(
    val kind: String, val title: String, val url: String?, val body: String,
    /** Its other attributes as written (a forward's `msg`, `role`, `author`, `chat`, `machine`, `time`…), decoded. */
    val attributes: Map<String, String> = emptyMap(),
) {
    /** What a row calls it: the title, else the link, else "Quote". */
    val label: CoreText get() = (title.takeIf(String::isNotBlank) ?: url)?.let(CoreText::plain) ?: CoreText.of(Key.ContextQuote)
}

/** The hub's mid-turn interject note title (server/internal/prompts/assistant/interject.md, pinned by
 *  assistant_interject_test.go): model instructions inside a context block, never a quote the owner picked (#6595). */
const val INTERJECT_CONTEXT_TITLE = "插话" // i18n-ignore: canonical hub prompt title

/** Whether [context] is the hub's interject note rather than user-picked context: drop it from the owner bubble. */
fun MessageContext.isInterjectContext(): Boolean =
    (kind.ifBlank { "context" }) == "context" && title == INTERJECT_CONTEXT_TITLE

private val contextAttribute = Regex("([\\w-]+)\\s*=\\s*(?:\"([^\"]*)\"|'([^']*)')")

/** Whether [text] has a context block's opening tag. */
fun hasContextTag(text: String): Boolean = ProtocolCompatibility.hasContextTag(text)

/**
 * Restores literal context tags the hub escaped with `&lt;` in block-outer text (the same lossless pass as web's
 * `unescapeContextBody`). A guest question moved outside the folded protocol block can contain such an escaped tag;
 * without this, copy/share/export keep `&lt;persona-context` instead of the words the visitor typed.
 */
fun unescapeContextBody(value: String): String =
    ProtocolCompatibility.escapedContextTagPrefix.replace(value, "<$1")

/**
 * The context blocks of [text] in order, and the text outside all of them (trimmed): what the user actually wrote,
 * the only part a bubble or a preview shows. Attributes may come in any order or be missing; they and the body are
 * read with the XML entities decoded, as iOS reads them. Block-outer escaped context tags are restored too.
 */
fun parseContexts(text: String): Pair<List<MessageContext>, String> {
    if (!hasContextTag(text)) return emptyList<MessageContext>() to unescapeContextBody(text).trim()
    val blocks = ProtocolCompatibility.findContextBlocks(text)
    if (blocks.isEmpty()) return emptyList<MessageContext>() to unescapeContextBody(text).trim()
    val contexts = blocks.mapNotNull { block ->
        val attributes = contextAttribute.findAll(block.attributes).associate {
            it.groupValues[1] to decodeXmlEntities(it.groupValues[2].ifEmpty { it.groupValues[3] })
        }
        val kind = attributes["kind"].orEmpty().ifBlank { "context" }
        if (kind == "message-source") return@mapNotNull null
        MessageContext(
            kind = kind,
            title = attributes["title"].orEmpty().trim(),
            url = attributes["url"]?.trim()?.takeIf { it.isNotEmpty() },
            body = decodeXmlEntities(block.body).trim('\n', '\r').takeIf { it.isNotBlank() }.orEmpty(),
            attributes = attributes - setOf("kind", "title", "url"),
        )
    }
    val outer = unescapeContextBody(
        ProtocolCompatibility.stripContextBlocks(text, "", trimTrailingWhitespace = true),
    )
    return contexts to outer.trim()
}

/** The five XML entities a context's attributes are written with; `&amp;` last, so `&amp;lt;` stays `&lt;`. */
fun decodeXmlEntities(value: String): String = value
    .replace("&quot;", "\"").replace("&apos;", "'")
    .replace("&lt;", "<").replace("&gt;", ">").replace("&amp;", "&")

/**
 * What a folded context row says: "Context · N items" for several, "Context · title" for one ("To change · title" when it
 * is a selection to edit).
 */
fun contextSummary(contexts: List<MessageContext>): CoreText = when (contexts.size) {
    0 -> CoreText.plain("")
    1 -> CoreText.of(if (contexts[0].kind == "edit") Key.ContextEditOne else Key.ContextOne, contexts[0].label)
    else -> CoreText.of(Key.ContextMany, contexts.size)
}
