package persona.core.domain.translate

import persona.core.contracts.api.ReplyTranslationBlock

/** Streaming translation state for a single reply block. */
data class ReplyTranslationBlockState(
    val text: String = "",
    val ended: Boolean = false,
    val kept: Boolean = false,
)

/** Structured render segments for Bilingual ("Original and translation") display. */
sealed interface ReplyBilingualPart {
    /** A non-cell block (including any preceding verbatim prefix such as fenced code) paired with its translation slot. */
    data class Block(
        val id: String,
        val kind: String,
        val markdown: String,
    ) : ReplyBilingualPart

    /** A contiguous run of table-cell blocks kept together so GFM table syntax stays intact. */
    data class Table(
        val blocks: List<ReplyTranslationBlock>,
        val trailingLine: String = "",
    ) : ReplyBilingualPart

    /** Trailing verbatim suffix (e.g. a trailing fenced code block). */
    data class Suffix(val markdown: String) : ReplyBilingualPart
}

/**
 * Pure block assembly for streaming reply translations, mirroring Web `reply-translation-stream.ts`
 * and iOS `ReplyTranslationText`.
 */
object ReplyTranslationAssembler {
    /** Verifies the hub's invariant that `prefix + source` of all blocks plus `suffix` equals the original reply. */
    fun layoutMatches(text: String, blocks: List<ReplyTranslationBlock>?, suffix: String): Boolean {
        if (blocks == null) return false
        val rebuilt = buildString(text.length) {
            for (b in blocks) {
                append(b.prefix)
                append(b.source)
            }
            append(suffix)
        }
        return rebuilt == text
    }

    /** Formats a block's translated text for in-place substitution, continuing list/quote prefixes across lines. */
    fun inPlace(block: ReplyTranslationBlock, translated: String): String {
        val cont = block.cont
        if (cont.isNullOrEmpty()) return translated
        return translated.replace("\n", "\n$cont")
    }

    /**
     * Translation Only Markdown: replaces each block's source with its translation.
     * While [running], grows sequentially up to the first untranslated block (including partial deltas);
     * once settled (`!running`), untranslated or kept blocks fall back to their source text.
     */
    fun translatedMarkdown(
        blocks: List<ReplyTranslationBlock>?,
        suffix: String,
        states: Map<String, ReplyTranslationBlockState>,
        running: Boolean,
        whole: String? = null,
    ): String {
        if (whole != null) return whole
        if (blocks == null) return ""
        val settled = !running
        val out = StringBuilder()
        for (b in blocks) {
            val st = states[b.id]
            if (st?.ended == true) {
                out.append(b.prefix)
                out.append(if (st.kept || st.text.isEmpty()) b.source else inPlace(b, st.text))
                continue
            }
            if (settled) {
                out.append(b.prefix)
                out.append(b.source)
                continue
            }
            if (!st?.text.isNullOrEmpty()) {
                out.append(b.prefix)
                out.append(inPlace(b, st!!.text))
            }
            return out.toString()
        }
        out.append(suffix)
        return out.toString()
    }

    /**
     * What Copy produces in Bilingual mode: original reply with each finished translation inserted after its block
     * (after `<br>` inside table cells so rows stay single-line).
     */
    fun copiedBilingual(
        blocks: List<ReplyTranslationBlock>?,
        suffix: String,
        states: Map<String, ReplyTranslationBlockState>,
        fallbackText: String,
    ): String {
        if (blocks == null) return fallbackText
        val out = StringBuilder()
        for (b in blocks) {
            out.append(b.prefix)
            out.append(b.source)
            val st = states[b.id]
            if (st == null || !st.ended || st.kept || st.text.isEmpty()) continue
            if (b.kind == "cell") {
                out.append("<br>")
                out.append(st.text)
            } else {
                out.append('\n')
                out.append(b.cont.orEmpty())
                out.append(inPlace(b, st.text))
            }
        }
        out.append(suffix)
        return out.toString()
    }

    /**
     * Splits a segmented reply into bilingual display parts: individual non-cell blocks paired with their slot ID,
     * contiguous table-cell runs kept intact as tables, and any non-blank trailing suffix.
     */
    fun bilingualParts(blocks: List<ReplyTranslationBlock>, suffix: String): List<ReplyBilingualPart> {
        val out = mutableListOf<ReplyBilingualPart>()
        var i = 0
        var carryPrefix = ""
        while (i < blocks.size) {
            val b = blocks[i]
            if (b.kind == "cell") {
                val cells = mutableListOf<ReplyTranslationBlock>()
                val first = if (carryPrefix.isNotEmpty()) b.copy(prefix = carryPrefix + b.prefix) else b
                carryPrefix = ""
                cells += first
                i++
                while (i < blocks.size && blocks[i].kind == "cell") {
                    cells += blocks[i]
                    i++
                }
                val after = if (i < blocks.size) blocks[i].prefix else suffix
                val nl = after.indexOf('\n')
                val trailingLine = if (nl >= 0) after.substring(0, nl + 1) else after
                val remainder = if (nl >= 0) after.substring(nl + 1) else ""
                out += ReplyBilingualPart.Table(cells, trailingLine)
                if (i < blocks.size) {
                    // Replace next block's prefix with the remainder after the table's closing delimiter.
                    val nextBlock = blocks[i]
                    carryPrefix = ""
                    out += ReplyBilingualPart.Block(
                        id = nextBlock.id,
                        kind = nextBlock.kind,
                        markdown = (remainder + nextBlock.source).trimStart('\n'),
                    )
                    i++
                } else if (remainder.isNotBlank()) {
                    out += ReplyBilingualPart.Suffix(remainder.trimStart('\n'))
                }
            } else {
                val md = (carryPrefix + b.prefix + b.source).trimStart('\n')
                carryPrefix = ""
                out += ReplyBilingualPart.Block(id = b.id, kind = b.kind, markdown = md)
                i++
            }
        }
        if (blocks.lastOrNull()?.kind != "cell" && suffix.isNotBlank()) {
            out += ReplyBilingualPart.Suffix(suffix.trimStart('\n'))
        }
        return out
    }

    /** Renders a [ReplyBilingualPart.Table] as Markdown with translated cells appended after `<br>` when ready. */
    fun bilingualTableMarkdown(
        table: ReplyBilingualPart.Table,
        states: Map<String, ReplyTranslationBlockState>,
    ): String = buildString {
        for (cell in table.blocks) {
            append(cell.prefix)
            append(cell.source)
            val st = states[cell.id]
            if (st != null && !st.kept && st.text.isNotEmpty()) {
                append("<br>")
                append(st.text)
            }
        }
        append(table.trailingLine)
    }.trimStart('\n')
}
