package persona.spacepro.photo

import persona.core.contracts.ImageLimits
import kotlin.math.roundToInt

/**
 * How a headset photo is sized before it goes to the computer: the same JPEG ladder as the phone's composer
 * (quality 75 at the hub's `max_side`, then 60, then 60 with the long side at most 1280), driven by the hub's
 * hello `image_limits` for the session's agent (`forAgent`, as the phone does). Plain Kotlin so it is tested on the JVM; [PhotoStager] does the decoding.
 */
object PhotoSizingPolicy {
    data class Step(val maxSide: Int, val quality: Int)

    /** One photo per message in this phase; the composer row has room for one tile. */
    const val MAX_PHOTOS_PER_MESSAGE = 1

    private const val FIRST_QUALITY = 75
    private const val FALLBACK_QUALITY = 60
    private const val FALLBACK_MAX_SIDE = 1280

    /** [width]×[height] scaled so the long side is at most [maxSide]; never enlarges, never below 1 px. */
    fun targetSize(width: Int, height: Int, maxSide: Int): Pair<Int, Int> {
        if (width <= 0 || height <= 0 || maxSide <= 0) return maxOf(1, width) to maxOf(1, height)
        val scale = minOf(1.0, maxSide.toDouble() / maxOf(width, height))
        return maxOf(1, (width * scale).roundToInt()) to maxOf(1, (height * scale).roundToInt())
    }

    /** The encodings tried in order until one [fits]. */
    fun ladder(limits: ImageLimits): List<Step> = listOf(
        Step(limits.maxSide, FIRST_QUALITY),
        Step(limits.maxSide, FALLBACK_QUALITY),
        Step(minOf(limits.maxSide, FALLBACK_MAX_SIDE), FALLBACK_QUALITY),
    )

    fun fits(bytes: Long, limits: ImageLimits): Boolean = bytes <= limits.imageBytes

    /** How many more photos this message can take beside the [held] ones. */
    fun roomFor(held: Int, limits: ImageLimits): Int =
        minOf(limits.roomLeft(held), MAX_PHOTOS_PER_MESSAGE - held).coerceAtLeast(0)
}
