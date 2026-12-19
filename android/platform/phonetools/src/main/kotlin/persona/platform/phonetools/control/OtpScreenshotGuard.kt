package persona.platform.phonetools.control

import kotlin.math.ceil
import kotlin.math.floor

/** A rectangle in screenshot pixels, right and bottom exclusive. */
data class PixelRect(val left: Int, val top: Int, val right: Int, val bottom: Int) {
    val isEmpty: Boolean get() = right <= left || bottom <= top
}

/** What `observe` may return as its screenshot while verification codes already handed out may be on screen. */
internal sealed interface ScreenshotGuardPlan {
    /** No handed-out code on screen (or no screenshot): return it as captured. */
    data object Unchanged : ScreenshotGuardPlan

    /** Every place the code shows was located: cover these rectangles before returning the image. */
    data class Cover(val rects: List<PixelRect>) : ScreenshotGuardPlan

    /** The code shows somewhere it cannot be located reliably: leave the screenshot out. */
    data class Omit(val reason: String) : ScreenshotGuardPlan
}

/**
 * Keeps a verification code that was already handed out to the hub (read or filled) out of the `observe` screenshot,
 * as `observe` already keeps it out of its text. A code is covered only where an accessibility element that shows it
 * has bounds; when it shows anywhere else (text without such an element, split across single-character boxes) the
 * screenshot is omitted instead, never partly covered.
 *
 * Codes the screen draws without exposing them to accessibility (a canvas or an image) cannot be seen here.
 */
internal object OtpScreenshotGuard {
    const val OMIT_REASON = "verification_code_on_screen"

    /** Extra screenshot pixels around an element, and the JPEG block grid the cover is widened to. */
    private const val PADDING_PX = 4
    private const val BLOCK_PX = 16

    /** Separators apps put inside a code ("123 456", "123-456"). */
    private val SEPARATORS = Regex("[\\s\\-·•]")

    fun plan(snapshot: ScreenSnapshot, codes: Set<String>): ScreenshotGuardPlan {
        val shot = snapshot.screenshot ?: return ScreenshotGuardPlan.Unchanged
        val wanted = codes.map(::normalize).filter { it.isNotEmpty() }.toSet()
        if (wanted.isEmpty()) return ScreenshotGuardPlan.Unchanged

        val covered = mutableListOf<UiElement>()
        for (code in wanted) {
            val hits = snapshot.elements.filter { e -> e.texts().any { code in normalize(it) } }
            val textsWithCode = snapshot.visibleTexts.filter { code in normalize(it) }
            // Every visible text that shows the code must belong to an element with bounds.
            val unplaced = textsWithCode.any { text -> hits.none { e -> e.texts().any { normalize(text) in normalize(it) } } }
            if (unplaced) return ScreenshotGuardPlan.Omit(OMIT_REASON)
            // Checked even when an element shows the whole code (a banner above the boxes): covering that element
            // would leave the code readable in the boxes.
            if (isSplitAcrossBoxes(snapshot, code)) return ScreenshotGuardPlan.Omit(OMIT_REASON)
            if (hits.any { !it.hasUsableBounds() }) return ScreenshotGuardPlan.Omit(OMIT_REASON)
            covered += hits
        }
        if (covered.isEmpty()) return ScreenshotGuardPlan.Unchanged

        val rects = covered.map { it.toScreenshotRect(shot) }.filterNot { it.isEmpty }
        // Elements entirely outside the frame leave nothing to cover.
        return if (rects.isEmpty()) ScreenshotGuardPlan.Unchanged else ScreenshotGuardPlan.Cover(rects.distinct())
    }

    /**
     * A code typed into one box per character: no single text holds it, but the short texts read in screen order do.
     */
    private fun isSplitAcrossBoxes(snapshot: ScreenSnapshot, code: String): Boolean {
        val pieces = snapshot.elements
            .filter { it.bounds.size >= 4 && normalize(it.name).length in 1..2 }
            .sortedWith(compareBy({ it.bounds[1] }, { it.bounds[0] }))
            .joinToString("") { normalize(it.name) }
        if (code in pieces) return true
        val shortTexts = snapshot.visibleTexts.map(::normalize).filter { it.length in 1..2 }.joinToString("")
        return code in shortTexts
    }

    private fun UiElement.texts(): List<String> = listOfNotNull(name, placeholder)

    private fun UiElement.hasUsableBounds(): Boolean =
        bounds.size >= 4 && bounds[2] > bounds[0] && bounds[3] > bounds[1]

    private fun UiElement.toScreenshotRect(shot: ScreenshotPayload): PixelRect {
        val sx = if (shot.scaleX > 0) shot.scaleX else 1.0
        val sy = if (shot.scaleY > 0) shot.scaleY else 1.0
        val left = floor(bounds[0] / sx).toInt() - PADDING_PX
        val top = floor(bounds[1] / sy).toInt() - PADDING_PX
        val right = ceil(bounds[2] / sx).toInt() + PADDING_PX
        val bottom = ceil(bounds[3] / sy).toInt() + PADDING_PX
        // Whole JPEG blocks, so no block mixes the code with the cover.
        return PixelRect(
            left = (Math.floorDiv(left, BLOCK_PX) * BLOCK_PX).coerceIn(0, shot.width),
            top = (Math.floorDiv(top, BLOCK_PX) * BLOCK_PX).coerceIn(0, shot.height),
            right = (Math.floorDiv(right + BLOCK_PX - 1, BLOCK_PX) * BLOCK_PX).coerceIn(0, shot.width),
            bottom = (Math.floorDiv(bottom + BLOCK_PX - 1, BLOCK_PX) * BLOCK_PX).coerceIn(0, shot.height),
        )
    }

    private fun normalize(text: String): String = text.replace(SEPARATORS, "").lowercase()
}

/** Covers rectangles of an encoded screenshot; null when the image cannot be decoded or encoded again. */
fun interface ScreenshotRedactor {
    fun cover(shot: ScreenshotPayload, rects: List<PixelRect>, quality: Int): ScreenshotPayload?
}
