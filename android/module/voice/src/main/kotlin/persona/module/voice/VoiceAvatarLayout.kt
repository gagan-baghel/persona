package persona.module.voice

import kotlin.math.floor
import kotlin.math.max
import kotlin.math.min

// Presentation modes and geometry for the voice avatar (#30533, #30462, docs/assistant/voice.md §5.13).
// Aligned with iOS `VoiceAvatarLayout.swift` and Web `avatar-layout.ts`: pure maths, no Android/Compose
// dependencies so every sizing and aspect-fit invariant is unit tested directly.

/** How the call displays the talking-head avatar; persisted on device. */
internal enum class VoiceAvatarMode(val wireValue: String) {
    /** Avatar fills the call stage behind captions and controls. */
    Full("full"),

    /** Avatar sits beside captions (top banner on a narrow phone, side column on a wide screen). */
    Side("side"),

    /** No avatar stage and no video requested (`avatar_view: false`). */
    Voice("voice");

    val showsVideo: Boolean get() = this != Voice

    companion object {
        fun fromWire(raw: String?): VoiceAvatarMode? = entries.firstOrNull { it.wireValue == raw }

        /** Default mode when the user has not chosen one: Full on phones, Side on wide screens. */
        fun defaultFor(wide: Boolean): VoiceAvatarMode = if (wide) Side else Full
    }
}

/** A rectangle inside its parent stage area (in pixels or dp). */
internal data class AvatarRect(val left: Float, val top: Float, val width: Float, val height: Float)

internal object VoiceAvatarLayout {
    /** Where the avatar's frame draws on the voice page. */
    enum class Place {
        /** Full-screen backdrop behind the call overlay (Full screen mode). */
        Cover,

        /** Portrait/square box at the top of the page over captions (Side by side on narrow screens). */
        Banner,

        /** Portrait/square column beside captions (Side by side on wide screens). */
        Column,

        /** No avatar stage: falls back to the classic VoiceOrb (Voice only, or not negotiated). */
        None,
    }

    /** Page aspect ratio at or above which Side by side lays out as a side column instead of a banner. */
    const val COLUMN_FROM_ASPECT = 1.05f

    /** Maximum allowed crop share when filling an area; beyond this, aspect-fit whole picture. */
    const val FILL_CROP_MAX = 0.25f

    /** Banner height fraction of the page height on narrow screens. */
    const val BANNER_SHARE = 0.40f

    /** Column width bounds as a share of page width on wide screens. */
    const val COLUMN_MIN_SHARE = 0.30f
    const val COLUMN_MAX_SHARE = 0.40f

    /**
     * Aspect ratio (width / height) of the avatar's frame:
     * decoded frame size once a frame has been decoded, else `ready.avatar.video` / `avatar.video`,
     * else 1.0 (square) when neither is known.
     */
    fun aspect(decoded: VoiceAvatarVideoSize?, announced: VoiceAvatarVideoSize?): Float {
        if (decoded != null && decoded.width > 0 && decoded.height > 0) return decoded.aspect
        if (announced != null && announced.width > 0 && announced.height > 0) return announced.aspect
        return 1f
    }

    /** Whether a page of [pageWidth] × [pageHeight] is wide enough for a side column. */
    fun isWide(pageWidth: Float, pageHeight: Float): Boolean =
        pageHeight > 0f && pageWidth >= pageHeight * COLUMN_FROM_ASPECT

    /** Where [mode] draws on a page of [pageWidth] × [pageHeight]. */
    fun place(mode: VoiceAvatarMode, pageWidth: Float, pageHeight: Float, needsRoom: Boolean = false): Place {
        if (mode == VoiceAvatarMode.Voice) return Place.None
        val wide = isWide(pageWidth, pageHeight)
        return when {
            wide -> if (mode == VoiceAvatarMode.Full && !needsRoom) Place.Cover else Place.Column
            else -> if (mode == VoiceAvatarMode.Full && !needsRoom) Place.Cover else Place.Banner
        }
    }

    /**
     * Final stage placement: [Place.None] when avatar is not negotiated or in Voice only mode, or when
     * neither video nor poster can be shown (in which case the page falls back cleanly to `VoiceOrb`).
     */
    fun shownPlace(
        mode: VoiceAvatarMode,
        negotiated: Boolean,
        videoPossible: Boolean,
        posterCovers: Boolean,
        pageWidth: Float,
        pageHeight: Float,
        needsRoom: Boolean = false,
    ): Place {
        if (!negotiated || (!videoPossible && !posterCovers)) return Place.None
        return place(mode, pageWidth, pageHeight, needsRoom)
    }

    /** Fits a picture of [aspect] whole inside [areaWidth] × [areaHeight], centred (aspect-fit). */
    fun fit(areaWidth: Float, areaHeight: Float, aspect: Float): AvatarRect {
        if (areaWidth <= 0f || areaHeight <= 0f) return AvatarRect(0f, 0f, 0f, 0f)
        val a = safeAspect(aspect)
        val height = min(areaHeight, areaWidth / a)
        val width = height * a
        return centred(width, height, areaWidth, areaHeight)
    }

    /**
     * Fits a picture of [aspect] into [areaWidth] × [areaHeight]: fills when crop is at most [cropMax],
     * otherwise falls back to centred aspect-fit so no face is excessively clipped.
     */
    fun cover(areaWidth: Float, areaHeight: Float, aspect: Float, cropMax: Float = FILL_CROP_MAX): AvatarRect {
        if (areaWidth <= 0f || areaHeight <= 0f) return AvatarRect(0f, 0f, 0f, 0f)
        val a = safeAspect(aspect)
        val fillHeight = max(areaHeight, areaWidth / a)
        val fillWidth = fillHeight * a
        val cut = max(1f - areaWidth / fillWidth, 1f - areaHeight / fillHeight)
        return if (cut <= cropMax + 1e-6f) centred(fillWidth, fillHeight, areaWidth, areaHeight)
        else fit(areaWidth, areaHeight, a)
    }

    /** Side column width for a wide page: matches the picture's width at column height, clamped to 30%–40%. */
    fun columnWidth(pageWidth: Float, height: Float, aspect: Float): Float {
        if (pageWidth <= 0f || height <= 0f) return 0f
        val a = safeAspect(aspect)
        return floor(min(pageWidth * COLUMN_MAX_SHARE, max(pageWidth * COLUMN_MIN_SHARE, height * a)))
    }

    /** Side column height matching the picture's aspect ratio up to [room]. */
    fun columnHeight(width: Float, room: Float, aspect: Float): Float {
        if (width <= 0f || room <= 0f) return 0f
        val a = safeAspect(aspect)
        return min(room, floor(width / a))
    }

    private fun safeAspect(aspect: Float): Float = if (aspect.isFinite() && aspect > 0f) aspect else 1f

    private fun centred(width: Float, height: Float, areaWidth: Float, areaHeight: Float): AvatarRect =
        AvatarRect(
            left = (areaWidth - width) / 2f,
            top = (areaHeight - height) / 2f,
            width = width,
            height = height,
        )
}
