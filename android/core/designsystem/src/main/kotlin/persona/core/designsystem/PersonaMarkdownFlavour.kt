package persona.core.designsystem

import org.intellij.markdown.MarkdownTokenTypes
import org.intellij.markdown.flavours.gfm.GFMElementTypes
import org.intellij.markdown.flavours.gfm.GFMFlavourDescriptor
import org.intellij.markdown.flavours.gfm.GFMTokenTypes
import org.intellij.markdown.flavours.gfm.HighlightDelimiterParser
import org.intellij.markdown.parser.sequentialparsers.DelimiterParser
import org.intellij.markdown.parser.sequentialparsers.EmphasisLikeParser
import org.intellij.markdown.parser.sequentialparsers.SequentialParser
import org.intellij.markdown.parser.sequentialparsers.SequentialParserManager
import org.intellij.markdown.parser.sequentialparsers.TokensCache
import org.intellij.markdown.parser.sequentialparsers.impl.AutolinkParser
import org.intellij.markdown.parser.sequentialparsers.impl.BacktickParser
import org.intellij.markdown.parser.sequentialparsers.impl.EmphStrongDelimiterParser
import org.intellij.markdown.parser.sequentialparsers.impl.ImageParser
import org.intellij.markdown.parser.sequentialparsers.impl.InlineLinkParser
import org.intellij.markdown.parser.sequentialparsers.impl.MathParser
import org.intellij.markdown.parser.sequentialparsers.impl.ReferenceLinkParser

/**
 * Persona's GFM flavour: matches [GFMFlavourDescriptor] except strikethrough requires `~~...~~`
 * instead of single tildes so numeric ranges and approximations (`~14~16 ms`) stay literal (#23667).
 */
open class PersonaGfmFlavourDescriptor(
    useSafeLinks: Boolean = true,
    absolutizeAnchorLinks: Boolean = false,
    makeHttpsAutoLinks: Boolean = false,
    useTagFilter: Boolean = false,
) : GFMFlavourDescriptor(useSafeLinks, absolutizeAnchorLinks, makeHttpsAutoLinks, useTagFilter) {

    override val sequentialParserManager: SequentialParserManager = object : SequentialParserManager() {
        override fun getParserSequence(): List<SequentialParser> = listOf(
            AutolinkParser(listOf(MarkdownTokenTypes.AUTOLINK, GFMTokenTypes.GFM_AUTOLINK)),
            BacktickParser(),
            MathParser(),
            ImageParser(),
            InlineLinkParser(),
            ReferenceLinkParser(),
            EmphasisLikeParser(
                EmphStrongDelimiterParser(),
                DoubleTildeStrikeThroughDelimiterParser(),
                HighlightDelimiterParser(),
            ),
        )
    }
}

/**
 * Only `~~` runs of exact length 2 open or close strikethrough; single `~` and runs of `~~~+`
 * are consumed and skipped without pushing delimiters.
 */
internal class DoubleTildeStrikeThroughDelimiterParser : DelimiterParser() {
    override fun scan(
        tokens: TokensCache,
        iterator: TokensCache.Iterator,
        delimiters: MutableList<Info>,
    ): Int {
        if (iterator.type != GFMTokenTypes.TILDE) return 0

        var stepsToAdvance = 1
        var endIterator = iterator
        while (endIterator.rawLookup(1) == GFMTokenTypes.TILDE) {
            endIterator = endIterator.advance()
            stepsToAdvance++
        }
        if (stepsToAdvance != 2) return stepsToAdvance

        val (canOpen, canClose) = canOpenClose(tokens, iterator, endIterator, canSplitText = true)
        for (i in 0 until stepsToAdvance) {
            delimiters.add(
                Info(
                    tokenType = GFMTokenTypes.TILDE,
                    position = iterator.index + i,
                    length = 0,
                    canOpen = canOpen,
                    canClose = canClose,
                    marker = '~',
                ),
            )
        }
        return stepsToAdvance
    }

    override fun process(
        tokens: TokensCache,
        iterator: TokensCache.Iterator,
        delimiters: MutableList<Info>,
        result: SequentialParser.ParsingResultBuilder,
    ) {
        var i = delimiters.lastIndex
        while (i > 0) {
            val info = delimiters[i]
            if (info.tokenType != GFMTokenTypes.TILDE || info.closerIndex == -1) {
                i--
                continue
            }

            var opener = i
            var closer = info.closerIndex
            var count = 1
            while (EmphStrongDelimiterParser.areAdjacentSameMarkers(delimiters, opener, closer)) {
                opener--
                closer++
                count++
            }
            if (count == 2) {
                val openerInfo = delimiters[opener]
                val closerInfo = delimiters[closer]
                result.withNode(
                    SequentialParser.Node(
                        openerInfo.position..closerInfo.position + 1,
                        GFMElementTypes.STRIKETHROUGH,
                    ),
                )
            }
            i = opener - 1
        }
    }
}
