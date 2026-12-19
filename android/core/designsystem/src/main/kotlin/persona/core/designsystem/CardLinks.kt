package persona.core.designsystem

import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.remember
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalViewConfiguration
import androidx.compose.ui.platform.ViewConfiguration
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.LinkAnnotation
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.TextLinkStyles
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.text.withLink
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.DpSize
import java.io.ByteArrayOutputStream
import java.net.URI
import java.nio.ByteBuffer
import java.nio.charset.CodingErrorAction

/**
 * One piece of a waiting card's plain text after splitting out inline backtick code spans and bare `http://` / `https://`
 * web addresses (aligned with Web `card-links.tsx` / `short-links.ts`, #31569).
 */
sealed interface CardLinkSegment {
    data class Plain(val text: String) : CardLinkSegment
    data class InlineCode(val raw: String, val code: String) : CardLinkSegment
    data class Link(val url: String, val label: String) : CardLinkSegment
}

/**
 * Finds and formats bare `http://` and `https://` addresses inside waiting card titles, bodies, option previews,
 * option labels/descriptions, permission prose, and MCP form field descriptions.
 *
 * Non-http(s) schemes (`javascript:`, `file:`, `data:`, etc.) and text inside inline backtick code spans are never
 * turned into links. Long addresses (> [LONG_URL_LENGTH] chars) show a concise host + last path segment label unless
 * [whole] is true (e.g. outward confirmation copy where every destination must remain visible verbatim).
 */
object CardLinks {
    /** Past this many characters an address shows its short label unless `whole` is true. */
    const val LONG_URL_LENGTH = 48
    private const val LAST_SEGMENT_MAX = 24

    private val inlineCodePattern = Regex("`[^`\\n]+`")
    private val bareUrlPattern = Regex("(^|[^\\x21-\\x7e]|[\\s(])(https?://[\\x21-\\x7e]+)", RegexOption.IGNORE_CASE)

    /** Fast pre-check: true only when [text] could contain a bare `http://` or `https://` address. */
    fun mayHoldLinks(text: String?): Boolean =
        !text.isNullOrEmpty() && (text.contains("http://", ignoreCase = true) || text.contains("https://", ignoreCase = true))

    /** Validates that [value] is a safe `http://` or `https://` web address with a host and no userinfo. */
    fun webUrl(value: String): String? {
        val trimmed = value.trim()
        if (trimmed.isEmpty()) return null
        val uri = runCatching { URI(trimmed) }.getOrNull() ?: return null
        val scheme = uri.scheme?.lowercase() ?: return null
        if (scheme != "http" && scheme != "https") return null
        if (uri.host.isNullOrEmpty() || uri.rawUserInfo != null) return null
        return trimmed
    }

    /**
     * Strips trailing sentence punctuation and unbalanced closing `)` / `]` from a bare URL match, matching Web
     * `trimURL` and Android `ChatLinks.matches`.
     */
    fun trimUrl(raw: String): String {
        var url = raw.substringBefore('<').substringBefore('>').substringBefore('"')
        do {
            val before = url
            url = url.trimEnd('.', ',', ';', ':', '!', '?', '\'', '*', '_', '~')
            for ((close, open) in listOf(')' to '(', ']' to '[')) {
                while (url.endsWith(close) && url.count { it == close } > url.count { it == open }) {
                    url = url.dropLast(1).trimEnd('.', ',', ';', ':', '!', '?', '\'', '*', '_', '~')
                }
            }
        } while (url != before)
        return url
    }

    /**
     * Concise display label for a long web address: host (keeping any non-default port, dropping leading `www.`) and
     * the last path segment (`example.com/…/report`, `example.test:18181/…/report`), matching Web `shortLinkLabel`.
     */
    fun shortLinkLabel(url: String): String {
        val uri = runCatching { URI(url) }.getOrNull() ?: return url
        val scheme = uri.scheme?.lowercase() ?: return url
        val rawHost = uri.host?.takeIf(String::isNotEmpty) ?: return url
        val hostBase = rawHost.removePrefix("www.")
        val defaultPort = if (scheme == "https") 443 else 80
        val host = if (uri.port != -1 && uri.port != defaultPort) "$hostBase:${uri.port}" else hostBase
        val parts = uri.rawPath.orEmpty().split('/').filter(String::isNotEmpty)
        var last = parts.lastOrNull()?.let(::decodePercentSegment).orEmpty()
        if (last.length > LAST_SEGMENT_MAX) last = last.take(LAST_SEGMENT_MAX - 1) + "…"
        if (last.isEmpty()) return host
        val hasQuery = !uri.rawQuery.isNullOrEmpty()
        return if (parts.size == 1 && !hasQuery) "$host/$last" else "$host/…/$last"
    }

    /**
     * Splits [text] in order into plain text, inline backtick code spans (when [protectInlineCode] is true), and bare
     * `http://` / `https://` links.
     */
    fun parse(
        text: String,
        whole: Boolean = false,
        protectInlineCode: Boolean = true,
    ): List<CardLinkSegment> {
        if (text.isEmpty()) return emptyList()
        val hasCode = protectInlineCode && '`' in text
        val hasLinks = mayHoldLinks(text)
        if (!hasCode && !hasLinks) return listOf(CardLinkSegment.Plain(text))

        val result = mutableListOf<CardLinkSegment>()
        if (!hasCode) {
            appendBareLinks(text, precededByCode = false, whole = whole, into = result)
            return result
        }
        var cursor = 0
        for (codeMatch in inlineCodePattern.findAll(text)) {
            val start = codeMatch.range.first
            val end = codeMatch.range.last + 1
            if (start > cursor) {
                appendBareLinks(
                    text = text.substring(cursor, start),
                    precededByCode = cursor > 0,
                    whole = whole,
                    into = result,
                )
            }
            val raw = codeMatch.value
            if (raw.length > 2) {
                result += CardLinkSegment.InlineCode(raw = raw, code = raw.substring(1, raw.length - 1))
            } else {
                result += CardLinkSegment.Plain(raw)
            }
            cursor = end
        }
        if (cursor < text.length) {
            appendBareLinks(
                text = text.substring(cursor),
                precededByCode = cursor > 0,
                whole = whole,
                into = result,
            )
        }
        return result
    }

    private fun appendBareLinks(
        text: String,
        precededByCode: Boolean,
        whole: Boolean,
        into: MutableList<CardLinkSegment>,
    ) {
        if (text.isEmpty()) return
        if (!mayHoldLinks(text)) {
            into += CardLinkSegment.Plain(text)
            return
        }
        var cursor = 0
        for (match in bareUrlPattern.findAll(text)) {
            val prefix = match.groupValues[1]
            val start = match.range.first + prefix.length
            // A closing backtick immediately before http(s):// is printable ASCII, not a valid bare-URL boundary.
            if (precededByCode && start == 0) continue
            val candidate = trimUrl(match.groupValues[2])
            val url = webUrl(candidate) ?: continue
            if (start > cursor) into += CardLinkSegment.Plain(text.substring(cursor, start))
            val label = if (!whole && url.length > LONG_URL_LENGTH) shortLinkLabel(url) else url
            into += CardLinkSegment.Link(url = url, label = label)
            cursor = start + url.length
        }
        if (cursor < text.length) into += CardLinkSegment.Plain(text.substring(cursor))
    }

    private fun decodePercentSegment(segment: String): String {
        if ('%' !in segment) return segment
        val bytes = ByteArrayOutputStream(segment.length)
        var i = 0
        while (i < segment.length) {
            val c = segment[i]
            if (c == '%') {
                if (i + 2 >= segment.length) return segment
                val hi = Character.digit(segment[i + 1], 16)
                val lo = Character.digit(segment[i + 2], 16)
                if (hi == -1 || lo == -1) return segment
                bytes.write((hi shl 4) or lo)
                i += 3
            } else {
                val utf8 = c.toString().toByteArray(Charsets.UTF_8)
                bytes.write(utf8)
                i++
            }
        }
        return runCatching {
            Charsets.UTF_8.newDecoder()
                .onMalformedInput(CodingErrorAction.REPORT)
                .onUnmappableCharacter(CodingErrorAction.REPORT)
                .decode(ByteBuffer.wrap(bytes.toByteArray()))
                .toString()
        }.getOrDefault(segment)
    }
}

/**
 * Appends [text] into an [AnnotatedString.Builder], turning bare `http://` / `https://` web addresses into clickable
 * [LinkAnnotation.Url] spans while leaving backtick inline code spans unlinked.
 */
fun AnnotatedString.Builder.appendCardLinks(
    text: String,
    linkStyles: TextLinkStyles,
    codeStyle: SpanStyle? = null,
    whole: Boolean = false,
    inlineCodeStyle: Boolean = false,
) {
    if (text.isEmpty()) return
    val segments = CardLinks.parse(text, whole = whole, protectInlineCode = true)
    for (segment in segments) {
        when (segment) {
            is CardLinkSegment.Plain -> append(segment.text)
            is CardLinkSegment.InlineCode -> if (inlineCodeStyle && codeStyle != null) {
                withStyle(codeStyle) { append(segment.code) }
            } else {
                append(segment.raw)
            }
            is CardLinkSegment.Link -> withLink(LinkAnnotation.Url(segment.url, linkStyles)) {
                append(segment.label)
            }
        }
    }
}

/**
 * Builds an [AnnotatedString] for waiting card text with clickable bare `http://` / `https://` web addresses and
 * inline backtick code protection.
 *
 * When [inverse] is true (text on an ink-filled or high-contrast surface), links inherit [inverseColor] instead of
 * [PersonaPalette.link] so contrast stays readable across all styles and themes.
 */
@Composable
fun cardLinkAnnotatedString(
    text: String,
    whole: Boolean = false,
    inverse: Boolean = false,
    inverseColor: Color = PersonaTheme.palette.onAction,
    inlineCodeStyle: Boolean = false,
): AnnotatedString {
    if (!CardLinks.mayHoldLinks(text) && (!inlineCodeStyle || '`' !in text)) {
        return AnnotatedString(text)
    }
    val palette = PersonaTheme.palette
    val linkColor = if (inverse) inverseColor else palette.link
    val codeFill = palette.inlineCodeFill
    return remember(text, whole, linkColor, codeFill, inlineCodeStyle) {
        val linkStyles = TextLinkStyles(
            style = SpanStyle(
                color = linkColor,
                fontWeight = FontWeight.Medium,
                textDecoration = TextDecoration.Underline,
            ),
        )
        val codeStyle = SpanStyle(
            fontFamily = FontFamily.Monospace,
            background = codeFill,
        )
        buildAnnotatedString {
            appendCardLinks(
                text = text,
                linkStyles = linkStyles,
                codeStyle = codeStyle,
                whole = whole,
                inlineCodeStyle = inlineCodeStyle,
            )
        }
    }
}

/**
 * Constrains Compose `TextLinkScope` hit testing to the link's own rendered glyph bounds when linkified text sits
 * inside a clickable parent (such as `DecisionOption` or a collapsible `DecisionDock` header). Without this, the
 * default 48dp minimum touch target expansion bleeds vertically onto adjacent plain-text lines and steals option taps.
 */
@Composable
fun ExactLinkTouchBounds(content: @Composable () -> Unit) {
    val base = LocalViewConfiguration.current
    val exact = remember(base) {
        object : ViewConfiguration by base {
            override val minimumTouchTargetSize: DpSize = DpSize.Zero
        }
    }
    CompositionLocalProvider(LocalViewConfiguration provides exact, content = content)
}
