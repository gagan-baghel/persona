package persona.core.designsystem

import androidx.compose.runtime.Composable
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp

/**
 * Geometry of rich message text (code blocks, inline file chips, inline code, links, list markers, quotes, tables)
 * that the shared scale has no step for. A code block's string and number colours are palette roles
 * ([PersonaPalette.codeString], [PersonaPalette.codeNumber]).
 */
object RichTextTokens {
    /** The outline around a code block. */
    val codeBorder = Tokens.Size.line
    /** Subtle divider under a Brief code block's compact header. */
    val codeHeaderDivider = Tokens.Android.Size.codeHeaderDivider
    /** Corner radius of a Brief code block card. */
    val briefCodeRadius = Tokens.Android.Size.briefCodeRadius
    /** The copy icon in a code block's header. */
    val codeCopyIcon = Tokens.Size.markXS
    /** Inline file-chip corner radius (`persona-path:` references). */
    val fileChipRadius = Tokens.Android.Size.fileChipRadius
    /** Inline file-chip outline width. */
    val fileChipBorder = Tokens.Android.Size.fileChipBorder
    /** Inline file-chip horizontal padding. */
    val fileChipPadH = Tokens.Android.Size.fileChipPadH
    /** Inline file-chip vertical padding. */
    val fileChipPadV = Tokens.Android.Size.fileChipPadV
    /** Gap between an inline file chip's leading icon and filename. */
    val fileChipGap = Tokens.Android.Size.fileChipGap
    /** Minimum size of an inline file chip's leading icon before text-size scaling. */
    val fileChipIcon = Tokens.Android.Size.fileChipIcon
    /** Minimum max-width cap for an inline file chip on narrow viewports. */
    val fileChipMinWidth = Tokens.Android.Size.fileChipMinWidth
    /** Corner radius of a borderless inline-code background pill. */
    val inlineCodeRadius = Tokens.Android.Size.inlineCodeRadius
    /** Horizontal padding drawn behind borderless inline code. */
    val inlineCodePadH = Tokens.Android.Size.inlineCodePadH
    /** Vertical inset of a borderless inline-code background pill. */
    val inlineCodePadV = Tokens.Android.Size.inlineCodePadV
    /** Minimum size of an external web link's trailing micro-arrow. */
    val externalLinkIcon = Tokens.Android.Size.externalLinkIcon
    /** Gap between the final link character and the trailing external micro-arrow. */
    val externalLinkGap = Tokens.Android.Size.externalLinkGap
    /** Stroke thickness of a soft hyperlink underline. */
    val linkUnderlineStroke = Tokens.Android.Size.linkUnderlineStroke
    /** Downward offset of a soft hyperlink underline from the text baseline. */
    val linkUnderlineOffset = Tokens.Android.Size.linkUnderlineOffset
    /** The narrowest a list's number or bullet column gets, so items line up. */
    val listMarkerMinWidth = Tokens.Size.iconXS
    /** The bar down the leading edge of a quote. */
    val quoteBar = Tokens.Size.bar
    /** Brief blockquote leading rule width. */
    val briefQuoteBar = Tokens.Android.Size.briefQuoteBar
    /** Brief blockquote corner radius. */
    val briefQuoteRadius = Tokens.Android.Size.briefQuoteRadius
    /** Active style's blockquote corner radius. */
    val styleQuoteRadius: Dp
        @Composable get() = if (PersonaTheme.style == AppStyle.Brief) briefQuoteRadius.corner else Tokens.Radius.badge
    /** Active style's blockquote leading bar width. */
    val styleQuoteBar: Dp
        @Composable get() = if (PersonaTheme.style == AppStyle.Brief) briefQuoteBar else Tokens.Space.Standard.xs * 3 / 4
    /** A content-driven table column holds a few words before it wraps. Scaled with the message's font size. */
    val tableColumnMinimum = 160.dp
    /** A sentence wraps at a readable measure when its table scrolls. Scaled with the message's font size. */
    val tableColumnMaximum = 220.dp
}
