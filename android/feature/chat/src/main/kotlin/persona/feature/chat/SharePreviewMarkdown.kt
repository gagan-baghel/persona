package persona.feature.chat

import androidx.compose.runtime.Immutable
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontStyle
import androidx.compose.ui.text.style.TextDecoration
import org.intellij.markdown.MarkdownElementTypes
import org.intellij.markdown.MarkdownTokenTypes
import org.intellij.markdown.ast.ASTNode
import org.intellij.markdown.flavours.gfm.GFMElementTypes
import org.intellij.markdown.flavours.gfm.GFMTokenTypes
import org.intellij.markdown.parser.MarkdownParser
import persona.core.designsystem.PersonaGfmFlavourDescriptor
import persona.core.designsystem.PersonaPalette
import persona.core.designsystem.PersonaType

/**
 * Lossless Markdown formatter for Share sheet message snippets and picker rows (DESIGN_SYSTEM.md §4.9).
 *
 * Uses [MarkdownParser] with [PersonaGfmFlavourDescriptor] rather than regex stripping, so literal
 * characters in identifiers and paths (`render_markdown`, `~/dir`, `a * b`) are never dropped.
 */
internal object SharePreviewMarkdown {
    enum class Mark { Strong, Emphasis, Strike, Code }

    @Immutable
    data class Span(val mark: Mark, val start: Int, val end: Int)

    @Immutable
    data class Formatted(val text: String, val spans: List<Span>)

    private val flavour = PersonaGfmFlavourDescriptor()
    private val headings = setOf(
        MarkdownElementTypes.ATX_1,
        MarkdownElementTypes.ATX_2,
        MarkdownElementTypes.ATX_3,
        MarkdownElementTypes.ATX_4,
        MarkdownElementTypes.ATX_5,
        MarkdownElementTypes.ATX_6,
        MarkdownElementTypes.SETEXT_1,
        MarkdownElementTypes.SETEXT_2,
    )

    fun format(source: String): Formatted {
        if (source.isEmpty()) return Formatted("", emptyList())
        val tree = MarkdownParser(flavour).buildMarkdownTreeFromString(source)
        val out = StringBuilder(source.length)
        val spans = mutableListOf<Span>()
        renderChildren(tree, source, out, spans)
        return trimFormatted(out.toString(), spans)
    }

    fun toAnnotatedString(formatted: Formatted, palette: PersonaPalette, type: PersonaType): AnnotatedString =
        buildAnnotatedString {
            append(formatted.text)
            for (span in formatted.spans) {
                if (span.start < 0 || span.end <= span.start || span.end > formatted.text.length) continue
                when (span.mark) {
                    Mark.Strong -> addStyle(SpanStyle(fontWeight = type.bodyStrong.fontWeight), span.start, span.end)
                    Mark.Emphasis -> addStyle(SpanStyle(fontStyle = FontStyle.Italic), span.start, span.end)
                    Mark.Strike -> addStyle(SpanStyle(textDecoration = TextDecoration.LineThrough), span.start, span.end)
                    Mark.Code -> addStyle(
                        SpanStyle(fontFamily = type.code.fontFamily, background = palette.sunken),
                        span.start,
                        span.end,
                    )
                }
            }
        }

    private fun renderNode(node: ASTNode, source: String, out: StringBuilder, spans: MutableList<Span>) {
        when (node.type) {
            MarkdownElementTypes.MARKDOWN_FILE,
            MarkdownElementTypes.UNORDERED_LIST,
            MarkdownElementTypes.ORDERED_LIST,
            MarkdownElementTypes.BLOCK_QUOTE,
            -> renderChildren(node, source, out, spans)

            MarkdownElementTypes.PARAGRAPH -> {
                ensureLineBreak(out)
                renderChildren(node, source, out, spans)
            }

            in headings -> {
                ensureLineBreak(out)
                val start = out.length
                val content = node.children.firstOrNull {
                    it.type == MarkdownTokenTypes.ATX_CONTENT || it.type == MarkdownTokenTypes.SETEXT_CONTENT
                }
                if (content != null) {
                    renderTrimmedInline(content, source, out, spans)
                } else {
                    renderChildren(node, source, out, spans)
                }
                if (out.length > start) spans += Span(Mark.Strong, start, out.length)
            }

            MarkdownElementTypes.LIST_ITEM -> {
                ensureLineBreak(out)
                var markerEmitted = false
                for (child in node.children) {
                    when (child.type) {
                        MarkdownTokenTypes.LIST_BULLET -> {
                            out.append("• ")
                            markerEmitted = true
                        }
                        MarkdownTokenTypes.LIST_NUMBER -> {
                            out.append(source.substring(child.startOffset, child.endOffset).trim()).append(' ')
                            markerEmitted = true
                        }
                        GFMTokenTypes.CHECK_BOX -> {
                            val raw = source.substring(child.startOffset, child.endOffset)
                            val checked = raw.contains('x', ignoreCase = true)
                            out.append(if (checked) "☑ " else "☐ ")
                        }
                        MarkdownElementTypes.PARAGRAPH -> {
                            if (!markerEmitted) ensureLineBreak(out)
                            renderChildren(child, source, out, spans)
                            markerEmitted = false
                        }
                        MarkdownTokenTypes.WHITE_SPACE -> {
                            if (!markerEmitted) continue
                        }
                        else -> renderNode(child, source, out, spans)
                    }
                }
            }

            MarkdownElementTypes.STRONG -> {
                val start = out.length
                renderDelimited(node, MarkdownTokenTypes.EMPH, 2, source, out, spans)
                if (out.length > start) spans += Span(Mark.Strong, start, out.length)
            }

            MarkdownElementTypes.EMPH -> {
                val start = out.length
                renderDelimited(node, MarkdownTokenTypes.EMPH, 1, source, out, spans)
                if (out.length > start) spans += Span(Mark.Emphasis, start, out.length)
            }

            GFMElementTypes.STRIKETHROUGH -> {
                val start = out.length
                renderDelimited(node, GFMTokenTypes.TILDE, 2, source, out, spans)
                if (out.length > start) spans += Span(Mark.Strike, start, out.length)
            }

            MarkdownElementTypes.CODE_SPAN -> {
                val children = node.children
                val firstContent = children.indexOfFirst { it.type != MarkdownTokenTypes.BACKTICK }
                val lastContent = children.indexOfLast { it.type != MarkdownTokenTypes.BACKTICK }
                if (firstContent in 0..lastContent) {
                    val raw = source.substring(children[firstContent].startOffset, children[lastContent].endOffset)
                    val cleaned = if (raw.length >= 2 && raw.startsWith(' ') && raw.endsWith(' ') && raw.any { it != ' ' }) {
                        raw.substring(1, raw.length - 1)
                    } else {
                        raw
                    }
                    if (cleaned.isNotEmpty()) {
                        val start = out.length
                        out.append(cleaned)
                        spans += Span(Mark.Code, start, out.length)
                    }
                }
            }

            MarkdownElementTypes.CODE_FENCE -> {
                val lines = node.children
                    .filter { it.type == MarkdownTokenTypes.CODE_FENCE_CONTENT }
                    .map { source.substring(it.startOffset, it.endOffset).trimEnd() }
                    .filter { it.isNotBlank() }
                for (line in lines) {
                    ensureLineBreak(out)
                    val start = out.length
                    out.append(line)
                    spans += Span(Mark.Code, start, out.length)
                }
            }

            MarkdownElementTypes.CODE_BLOCK -> {
                val lines = node.children
                    .filter { it.type == MarkdownTokenTypes.CODE_LINE }
                    .map { source.substring(it.startOffset, it.endOffset).trimEnd() }
                    .filter { it.isNotBlank() }
                for (line in lines) {
                    ensureLineBreak(out)
                    val start = out.length
                    out.append(line.trimStart())
                    spans += Span(Mark.Code, start, out.length)
                }
            }

            GFMElementTypes.TABLE -> {
                for (row in node.children) {
                    if (row.type != GFMElementTypes.HEADER && row.type != GFMElementTypes.ROW) continue
                    val cells = row.children.filter { it.type == GFMTokenTypes.CELL }
                    if (cells.isEmpty()) continue
                    ensureLineBreak(out)
                    val rowStart = out.length
                    cells.forEachIndexed { index, cell ->
                        if (index > 0) out.append(" · ")
                        renderTrimmedInline(cell, source, out, spans)
                    }
                    if (row.type == GFMElementTypes.HEADER && out.length > rowStart) {
                        spans += Span(Mark.Strong, rowStart, out.length)
                    }
                }
            }

            MarkdownElementTypes.INLINE_LINK,
            MarkdownElementTypes.FULL_REFERENCE_LINK,
            MarkdownElementTypes.SHORT_REFERENCE_LINK,
            -> {
                val linkText = node.children.firstOrNull { it.type == MarkdownElementTypes.LINK_TEXT }
                if (linkText != null) {
                    renderBracketed(linkText, source, out, spans)
                } else {
                    renderChildren(node, source, out, spans)
                }
            }

            MarkdownElementTypes.IMAGE -> {
                val link = node.children.firstOrNull {
                    it.type == MarkdownElementTypes.INLINE_LINK ||
                        it.type == MarkdownElementTypes.FULL_REFERENCE_LINK ||
                        it.type == MarkdownElementTypes.SHORT_REFERENCE_LINK
                }
                val alt = link?.children?.firstOrNull { it.type == MarkdownElementTypes.LINK_TEXT }
                if (alt != null) renderBracketed(alt, source, out, spans)
            }

            MarkdownElementTypes.LINK_DEFINITION,
            MarkdownTokenTypes.HORIZONTAL_RULE,
            MarkdownTokenTypes.BLOCK_QUOTE,
            MarkdownTokenTypes.ATX_HEADER,
            MarkdownTokenTypes.SETEXT_1,
            MarkdownTokenTypes.SETEXT_2,
            -> Unit

            MarkdownTokenTypes.EOL -> {
                if (out.isNotEmpty() && out.last() != '\n' && out.last() != ' ') out.append(' ')
            }

            MarkdownTokenTypes.HARD_LINE_BREAK -> ensureLineBreak(out)

            MarkdownTokenTypes.WHITE_SPACE -> {
                if (out.isNotEmpty() && out.last() != '\n' && out.last() != ' ') out.append(' ')
            }

            else -> {
                if (node.children.isEmpty()) {
                    val token = source.substring(node.startOffset, node.endOffset)
                    // Unescape CommonMark backslash-escaped punctuation (e.g., `\_` -> `_`), keeping other characters verbatim.
                    if (node.type == MarkdownTokenTypes.ESCAPED_BACKTICKS || (token.length == 2 && token[0] == '\\')) {
                        out.append(token.substring(1))
                    } else {
                        out.append(token)
                    }
                } else {
                    renderChildren(node, source, out, spans)
                }
            }
        }
    }

    private fun renderChildren(node: ASTNode, source: String, out: StringBuilder, spans: MutableList<Span>) {
        for (child in node.children) renderNode(child, source, out, spans)
    }

    private fun renderDelimited(
        node: ASTNode,
        delimiter: org.intellij.markdown.IElementType,
        count: Int,
        source: String,
        out: StringBuilder,
        spans: MutableList<Span>,
    ) {
        val children = node.children
        val startIdx = if (children.size >= count && children.take(count).all { it.type == delimiter }) count else 0
        val endIdx = if (children.size - startIdx >= count && children.takeLast(count).all { it.type == delimiter }) {
            children.size - count
        } else {
            children.size
        }
        for (i in startIdx until endIdx) renderNode(children[i], source, out, spans)
    }

    private fun renderBracketed(node: ASTNode, source: String, out: StringBuilder, spans: MutableList<Span>) {
        val children = node.children
        val startIdx = if (children.firstOrNull()?.type == MarkdownTokenTypes.LBRACKET) 1 else 0
        val endIdx = if (children.size > startIdx && children.lastOrNull()?.type == MarkdownTokenTypes.RBRACKET) {
            children.size - 1
        } else {
            children.size
        }
        for (i in startIdx until endIdx) renderNode(children[i], source, out, spans)
    }

    private fun renderTrimmedInline(node: ASTNode, source: String, out: StringBuilder, spans: MutableList<Span>) {
        val tempOut = StringBuilder()
        val tempSpans = mutableListOf<Span>()
        if (node.children.isEmpty()) {
            tempOut.append(source.substring(node.startOffset, node.endOffset))
        } else {
            renderChildren(node, source, tempOut, tempSpans)
        }
        val trimmed = trimFormatted(tempOut.toString(), tempSpans)
        val base = out.length
        out.append(trimmed.text)
        trimmed.spans.forEach { spans += Span(it.mark, base + it.start, base + it.end) }
    }

    private fun ensureLineBreak(out: StringBuilder) {
        while (out.isNotEmpty() && out.last() == ' ') out.deleteCharAt(out.lastIndex)
        if (out.isNotEmpty() && out.last() != '\n') out.append('\n')
    }

    private fun trimFormatted(raw: String, spans: List<Span>): Formatted {
        var leading = 0
        while (leading < raw.length && raw[leading].isWhitespace()) leading++
        var trailing = raw.length
        while (trailing > leading && raw[trailing - 1].isWhitespace()) trailing--
        val text = raw.substring(leading, trailing)
        val adjusted = spans.mapNotNull { span ->
            val start = (span.start - leading).coerceIn(0, text.length)
            val end = (span.end - leading).coerceIn(0, text.length)
            if (end > start) Span(span.mark, start, end) else null
        }
        return Formatted(text, adjusted)
    }
}
