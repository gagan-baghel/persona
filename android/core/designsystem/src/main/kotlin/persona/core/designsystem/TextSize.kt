package persona.core.designsystem

import androidx.annotation.StringRes
import androidx.compose.runtime.Composable
import androidx.compose.runtime.compositionLocalOf
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.Density

/**
 * Settings › Appearance › Text size (#32656): Small, Standard (the default) or Large, on top of the system's font size, as
 * Apple's `TextSize` and HarmonyOS's `phoneTextScale` do it: one step down or up Android's font-size ladder from wherever the
 * system is, so every text style moves together and the system's own setting still applies underneath. Standard is
 * a factor of exactly 1 and leaves the system's density object untouched. Interface text still stops at
 * [InterfaceFontScaleCap]; reading words ([ReadingContent]) follow the stepped size past it.
 */
enum class TextSize(val key: String, @StringRes val labelRes: Int, private val step: Int) {
    Small("small", R.string.designsystem_text_size_small, -1),
    Standard("standard", R.string.designsystem_text_size_standard, 0),
    Large("large", R.string.designsystem_text_size_large, 1);

    val label: String @Composable get() = stringResource(labelRes)

    /**
     * The font scale for a system [scale]: the next step of [Ladder] below or above it (one more step past the ladder's
     * top grows by its last interval; below its foot stays at the foot), the system's own for [Standard].
     */
    fun applied(scale: Float): Float {
        val system = scale.takeIf { it.isFinite() && it > 0f } ?: 1f
        return when (step) {
            0 -> scale
            -1 -> Ladder.lastOrNull { it < system - Epsilon } ?: minOf(system, Ladder.first())
            else -> Ladder.firstOrNull { it > system + Epsilon } ?: (system + Ladder.last() - Ladder[Ladder.size - 2])
        }
    }

    companion object {
        val Default = Standard
        fun fromKey(key: String?): TextSize = entries.firstOrNull { it.key == key } ?: Default

        /** Android's Settings › Display › Font size steps (Android 14 and later; earlier releases offer a subset). */
        val Ladder = listOf(0.85f, 1f, 1.15f, 1.3f, 1.5f, 1.8f, 2f)
        private const val Epsilon = 0.001f
    }
}

/** A preview's or a test's text size over the app's ([AppAppearance.textSize]); null: the app's. */
val LocalTextSize = staticCompositionLocalOf<TextSize?> { null }

/** The system's own density, before the app's text size, kept through nested themes so the step is taken once. */
internal val LocalSystemTextDensity = compositionLocalOf<Density?> { null }

/** [this] with [size]'s step taken on its font scale; [TextSize.Standard] returns the same object. */
internal fun Density.withTextSize(size: TextSize): Density =
    if (size == TextSize.Standard) this else Density(density, size.applied(fontScale))
