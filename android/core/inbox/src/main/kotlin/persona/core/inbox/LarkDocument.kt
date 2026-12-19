package persona.core.inbox

import kotlinx.serialization.json.*
import persona.core.contracts.LarkFeatures
import java.net.URI

fun larkWebUrl(value: String): String? = runCatching {
    val uri = URI(value.trim())
    value.trim().takeIf { uri.scheme?.lowercase() in setOf("http", "https") && !uri.host.isNullOrBlank() && uri.rawUserInfo == null }
}.getOrNull()

private val larkDomains = listOf("feishu.cn", "larksuite.com", "larkoffice.com")

private fun larkDomain(value: String): String? = runCatching {
    val host = URI(larkWebUrl(value) ?: return null).host.lowercase()
    larkDomains.firstOrNull { host == it || host.endsWith(".$it") }
}.getOrNull()

/** An http(s) link on a Feishu / Lark domain (feishu.cn, larksuite.com, larkoffice.com or a subdomain). */
fun isLarkUrl(value: String): Boolean = larkDomain(value) != null

fun isLarkDocumentUrl(value: String): Boolean = runCatching {
    isLarkUrl(value) && Regex("^/(docx|docs|doc|wiki|sheets|base|mindnotes|slides)/[^/]+").containsMatchIn(URI(value.trim()).path)
}.getOrDefault(false)

/** The Feishu app (mainland) and the Lark app (international), by their Android package names. */
object LarkApps {
    const val FEISHU = "com.ss.android.lark"
    const val LARK = "com.larksuite.suite"
}

/** One way to open a link in the Feishu / Lark app: [uri] viewed by the app [packageName]. */
data class LarkAppLink(val packageName: String, val uri: String)

/**
 * The ways [url] may open in the Feishu / Lark app, in the order to try them; empty for a link that is not Feishu's.
 * The app of the link's own brand comes first (larksuite.com: Lark; feishu.cn, larkoffice.com: Feishu), then the other.
 * Each app gets the link itself, then the same link through its AppLink `client/web_url/open`, which the app opens in its
 * own signed-in browser should it not claim the link's address.
 */
fun larkAppLinks(url: String): List<LarkAppLink> {
    val domain = larkDomain(url) ?: return emptyList()
    val link = url.trim()
    val apps = if (domain == "larksuite.com") listOf(LarkApps.LARK, LarkApps.FEISHU) else listOf(LarkApps.FEISHU, LarkApps.LARK)
    return apps.flatMap { app ->
        val applinkHost = if (app == LarkApps.LARK) "applink.larksuite.com" else "applink.feishu.cn"
        val wrapped = "https://$applinkHost/client/web_url/open?url=" + java.net.URLEncoder.encode(link, "UTF-8")
        val applink = runCatching { URI(link).host.equals(applinkHost, ignoreCase = true) }.getOrDefault(false)
        listOfNotNull(LarkAppLink(app, link), LarkAppLink(app, wrapped).takeUnless { applink })
    }
}

/** A Feishu link that opens in a native view rather than as a web page. */
sealed interface LarkNativeLink {
    /** A Feishu document: the native reader (`/api/v1/lark/raw/documents/…`). */
    data class Document(val url: String) : LarkNativeLink
    /** A company-feed (Moments) share link: the post and its comments (`/api/v1/lark/moments/…`). */
    data class MomentsPost(val postId: String) : LarkNativeLink
}

/**
 * The native view [url] opens in while the hub has what it reads ([lark], the Lark extension's features, #1530; a document
 * also with the hub's own lark-cli, `lark_docs`, #22873); null: an ordinary web page.
 */
fun larkNativeLink(url: String, lark: LarkFeatures): LarkNativeLink? = when {
    lark.docs && isLarkDocumentUrl(url) -> LarkNativeLink.Document(url)
    lark.moments -> LarkMoments.postId(url)?.let(LarkNativeLink::MomentsPost)
    else -> null
}

data class LarkDocument(
    val title: String, val blocks: List<LarkDocumentBlock>, val partial: Boolean, val copyAllowed: Boolean,
)

/**
 * One run of a block's text and its look (the gateway's marks and mentions, as iOS FeishuDocsInline reads them): [marks]
 * among bold, italic, underline, strike and code; [href] the http(s) link it opens; [mention] the mention's kind ("user": a
 * person, shown as a pill; "doc": another document), empty for plain text.
 */
data class LarkDocumentSpan(
    val text: String, val marks: Set<String> = emptySet(), val href: String = "", val mention: String = "",
)

/**
 * [id]: the block's id in the document (`attrs.id`), which a comment on it names; empty when the tree has none. [spans]:
 * its text with marks, links and mentions ([text] is the same text plain). A quote, a callout and a table keep their
 * blocks in [children] (a table its rows, a row its cells, a cell its blocks); a callout has its [emoji] and [background].
 */
data class LarkDocumentBlock(
    val kind: String, val text: String = "", val level: Int = 0, val marker: String = "",
    val image: String = "", val language: String = "", val id: String = "",
    val spans: List<LarkDocumentSpan> = emptyList(), val children: List<LarkDocumentBlock> = emptyList(),
    val emoji: String = "", val background: String = "",
)

private val larkDocumentMarks = setOf("bold", "italic", "underline", "strike", "code")

fun parseLarkDocument(data: JsonObject): LarkDocument {
    require(data["object"] !is JsonObject && data["base"] !is JsonObject) { "Unsupported document" }
    val root = requireNotNull(data["content"] as? JsonObject) { "Missing document content" }
    var remaining = 10000
    fun children(n: JsonObject) = (n["content"] as? JsonArray).orEmpty().mapNotNull { it as? JsonObject }
    fun plain(n: JsonObject, depth: Int = 0): String {
        require(depth <= 40) { "Document tree too deep" }
        if (n.text("type") == "hardBreak") return "\n"
        val attrs = n["attrs"] as? JsonObject
        return n.cursor("text") ?: attrs?.cursor("label") ?: children(n).joinToString("") { plain(it, depth + 1) }
    }
    fun spans(n: JsonObject, depth: Int = 0): List<LarkDocumentSpan> {
        require(depth <= 40) { "Document tree too deep" }
        val attrs = n["attrs"] as? JsonObject ?: JsonObject(emptyMap())
        val marks = (n["marks"] as? JsonArray).orEmpty().mapNotNull { it as? JsonObject }
        val styles = marks.map { it.text("type") }.filter { it in larkDocumentMarks }.toSet()
        val link = marks.firstOrNull { it.text("type") == "link" }?.let { (it["attrs"] as? JsonObject)?.text("href") }
        return when (n.text("type")) {
            "text" -> listOf(LarkDocumentSpan(n.text("text"), styles, larkWebUrl(link.orEmpty()).orEmpty()))
            "hardBreak" -> listOf(LarkDocumentSpan("\n"))
            "mention" -> {
                val kind = attrs.text("kind")
                val label = attrs.text("label")
                val text = when (kind) { "user" -> "@" + label.removePrefix("@"); "doc" -> "📄 $label"; else -> label }
                listOf(LarkDocumentSpan(text, styles, larkWebUrl(attrs.text("href")).orEmpty(), kind))
            }
            else -> children(n).flatMap { spans(it, depth + 1) }.ifEmpty { plain(n, depth).takeIf { it.isNotEmpty() }?.let { listOf(LarkDocumentSpan(it, styles)) }.orEmpty() }
        }
    }
    fun visit(n: JsonObject, out: MutableList<LarkDocumentBlock>, level: Int = 0, marker: String = "", depth: Int = 0) {
        require(depth <= 40 && --remaining >= 0) { "Document tree too large" }
        val attrs = n["attrs"] as? JsonObject ?: JsonObject(emptyMap())
        fun inner(of: JsonObject) = mutableListOf<LarkDocumentBlock>().also { blocks -> children(of).forEach { visit(it, blocks, 0, "", depth + 1) } }
        when (val type = n.text("type")) {
            "paragraph", "heading" -> {
                val runs = spans(n)
                out += LarkDocumentBlock(type, runs.joinToString("") { it.text },
                    if (type == "heading") attrs.number("level")?.toInt()?.coerceIn(1, 6) ?: 1 else level,
                    marker, id = attrs.text("id"), spans = runs)
            }
            "codeBlock" -> out += LarkDocumentBlock(type, plain(n), level, marker, language = attrs.text("language"), id = attrs.text("id"))
            "image" -> {
                val src = attrs.text("src")
                val uri = runCatching { URI(src) }.getOrNull()
                val path = uri?.rawPath.orEmpty()
                val ref = when {
                    path.startsWith("/api/documents/") -> "/api/v1/lark/raw/" + path.removePrefix("/api/") + (uri?.rawQuery?.let { "?$it" } ?: "")
                    src.startsWith("/api/v1/lark/") -> src
                    else -> ""
                }
                out += LarkDocumentBlock("image", attrs.text("caption").ifBlank { attrs.text("alt") }, image = ref)
            }
            "bulletList", "orderedList", "taskList" -> children(n).forEachIndexed { index, item ->
                val start = attrs.number("start") ?: 1
                visit(item, out, level + 1, when (type) { "orderedList" -> "${start + index}."; "taskList" -> "☐"; else -> "•" }, depth + 1)
            }
            "blockquote" -> out += LarkDocumentBlock(type, children = inner(n))
            "callout" -> out += LarkDocumentBlock(type, children = inner(n), emoji = attrs.text("emoji"), background = attrs.text("backgroundColor"))
            "table" -> out += LarkDocumentBlock(type, children = children(n).filter { it.text("type") == "tableRow" }.map { row ->
                require(--remaining >= 0) { "Document tree too large" }
                LarkDocumentBlock("tableRow", children = children(row).map { cell ->
                    require(--remaining >= 0) { "Document tree too large" }
                    LarkDocumentBlock(if (cell.text("type") == "tableHeader") "tableHeader" else "tableCell", children = inner(cell))
                })
            })
            "doc", "listItem", "taskItem", "column", "columns", "tableRow", "tableCell", "tableHeader" -> children(n).forEachIndexed { index, child ->
                visit(child, out, level + 1, if (index == 0) marker else "", depth + 1)
            }
            "horizontalRule" -> out += LarkDocumentBlock("divider")
            else -> out += LarkDocumentBlock("unsupported", plain(n))
        }
    }
    val out = mutableListOf<LarkDocumentBlock>()
    visit(root, out)
    val authority = data["authority"] as? JsonObject
    return LarkDocument(data.text("title"), out, data.flag("partial"),
        (authority?.get("copy") as? JsonPrimitive)?.booleanOrNull != false)
}

/** The document's headings, for "Contents": each with its index in [LarkDocument.blocks]. */
fun LarkDocument.outline(): List<Pair<Int, LarkDocumentBlock>> =
    blocks.withIndex().filter { it.value.kind == "heading" && it.value.text.isNotBlank() }.map { it.index to it.value }

/**
 * What the reader shows around the text (iOS FeishuDocReader's title block, "AI summary"): who owns it, who edited it last
 * and when, how often it was read, and Feishu's cached summary. Every part may be missing; none holds up the text.
 */
data class LarkDocumentDetails(
    val owner: String = "", val editor: String = "", val updatedAt: java.time.Instant? = null,
    val views: Long = 0, val visitors: Long = 0, val likes: Long = 0, val comments: Long = 0,
    val summary: String = "",
) {
    val isEmpty: Boolean get() = this == LarkDocumentDetails()
}

/**
 * [info] is `documents/reader/info`, [header] `documents/header`, [summary] `documents/ai-summary` (null: not read).
 * The edit time is the header's, else the info's; a summary counts only once Feishu has it ready.
 */
fun parseLarkDocumentDetails(info: JsonObject?, header: JsonObject?, summary: JsonObject?): LarkDocumentDetails {
    fun JsonObject.count(key: String) = (get(key) as? JsonPrimitive)?.longOrNull?.coerceAtLeast(0) ?: 0
    val owner = (info?.get("owner") as? JsonObject)?.text("name").orEmpty().trim()
    return LarkDocumentDetails(
        owner = owner,
        editor = header?.text("editorName").orEmpty().trim().takeIf { it != owner }.orEmpty(),
        updatedAt = listOfNotNull(header?.get("editedAt"), info?.get("updatedAt")).firstNotNullOfOrNull { larkInstant(it) },
        views = info?.count("views") ?: 0, visitors = info?.count("visitors") ?: 0,
        likes = info?.count("likes") ?: 0, comments = info?.count("comments") ?: 0,
        summary = summary?.takeIf { it.text("state") == "ready" }?.text("summary").orEmpty().trim(),
    )
}

/** An ISO time, or epoch seconds / milliseconds (the Lark gateway writes either). */
fun larkInstant(value: JsonElement): java.time.Instant? {
    val p = value as? JsonPrimitive ?: return null
    p.longOrNull?.let { return if (it > 100_000_000_000) java.time.Instant.ofEpochMilli(it) else java.time.Instant.ofEpochSecond(it) }
    return p.contentOrNull?.takeIf { p.isString && it.isNotBlank() }?.let { s ->
        runCatching { java.time.OffsetDateTime.parse(s).toInstant() }.getOrNull() ?: runCatching { java.time.Instant.parse(s) }.getOrNull()
    }
}
