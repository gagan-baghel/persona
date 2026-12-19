package persona.feature.settings

import androidx.compose.runtime.Immutable
import androidx.compose.ui.graphics.Color
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import persona.core.designsystem.EditorialV35
import persona.core.designsystem.PersonaPalette
import persona.core.designsystem.PersonaShapes
import persona.core.designsystem.hasCustomAccent
import kotlin.math.roundToInt

/**
 * Semantic `--p-*` CSS custom properties derived from [PersonaPalette] and [PersonaShapes]
 * across all Android interface styles (Glass / Brief / Board), Light / Dark appearances,
 * and active [persona.core.designsystem.ThemeColor] / role theme overrides.
 */
@Immutable
internal data class HtmlThemeTokens(
    val dark: Boolean,
    val colorScheme: String,
    val variables: Map<String, String>,
) {
    /** Inline `<style id="persona-theme">` injected into `<head>` before any user HTML. */
    fun toCssStyleBlock(): String = buildString {
        append("<style id=\"persona-theme\">:root{color-scheme:").append(colorScheme).append(';')
        for ((name, value) in variables) {
            append(name).append(':').append(value).append(';')
        }
        append("}html,body{margin:0;padding:0;background:var(--p-surface);color:var(--p-ink);")
        append("font-family:var(--p-font-sans);-webkit-font-smoothing:antialiased;}")
        append("a{color:var(--p-accent);}</style>")
    }

    /**
     * In-place `:root` theme update script run on an already-mounted WebView when the user
     * switches Light/Dark, interface style, or theme color without destroying card state.
     */
    fun toUpdateScript(): String = buildString {
        append("(function(){var r=document.documentElement;if(!r)return;r.style.colorScheme=")
        append(jsString(colorScheme)).append(';')
        for ((name, value) in variables) {
            append("r.style.setProperty(").append(jsString(name)).append(',').append(jsString(value)).append(");")
        }
        append("})();")
    }

    /** JSON representation used in SEP-1865 `ui/initialize` and `ui/notifications/host-context-changed`. */
    fun toJsonObject(): JsonObject = buildJsonObject {
        put("colorScheme", colorScheme)
        put("dark", dark)
        put("tokens", JsonObject(variables.mapValues { (_, v) -> JsonPrimitive(v) }))
    }

    companion object {
        const val FontSans = "system-ui, -apple-system, 'Roboto', 'Noto Sans CJK SC', sans-serif"
        const val FontMono = "ui-monospace, 'Roboto Mono', monospace"

        val RequiredVariables = listOf(
            "--p-page", "--p-canvas", "--p-surface", "--p-inset", "--p-hover",
            "--p-ink", "--p-ink-2", "--p-ink-3", "--p-border", "--p-border-strong",
            "--p-accent", "--p-accent-ink", "--p-accent-tint",
            "--p-green", "--p-green-tint",
            "--p-orange", "--p-orange-tint",
            "--p-red", "--p-red-tint",
            "--p-ai", "--p-ai-tint",
            "--p-font-sans", "--p-font-mono",
            "--p-radius-card", "--p-radius-control",
        )

        fun from(palette: PersonaPalette, @Suppress("UNUSED_PARAMETER") shapes: PersonaShapes): HtmlThemeTokens {
            val v35 = EditorialV35.of(palette.dark)
            val surface = v35.card
            val accent = if (palette.hasCustomAccent()) blendOver(palette.accent, surface) else v35.slateIndigo
            val tintAlpha = if (palette.dark) 0.14f else 0.10f
            val accentTintAlpha = if (palette.dark) 0.16f else 0.10f

            val vars = linkedMapOf(
                "--p-page" to cssHex(v35.page),
                "--p-canvas" to cssHex(if (palette.dark) v35.page else v35.card),
                "--p-surface" to cssHex(surface),
                "--p-inset" to cssHex(v35.inset),
                "--p-hover" to cssHex(v35.hover),
                "--p-ink" to cssHex(v35.ink),
                "--p-ink-2" to cssHex(v35.ink2),
                "--p-ink-3" to cssHex(v35.ink3),
                "--p-border" to cssHex(v35.border),
                "--p-border-strong" to cssHex(v35.borderStrong),
                "--p-accent" to cssHex(accent),
                "--p-accent-ink" to cssHex(v35.onInk),
                "--p-accent-tint" to cssHex(blendOver(accent.copy(alpha = accentTintAlpha), surface)),
                "--p-green" to cssHex(v35.tealSage),
                "--p-green-tint" to cssHex(blendOver(v35.tealResultWash, surface)),
                "--p-orange" to cssHex(v35.ochreSand),
                "--p-orange-tint" to cssHex(blendOver(v35.ochreSand.copy(alpha = tintAlpha), surface)),
                "--p-red" to cssHex(v35.terracotta),
                "--p-red-tint" to cssHex(blendOver(v35.terracotta.copy(alpha = tintAlpha), surface)),
                "--p-ai" to cssHex(v35.iris),
                "--p-ai-tint" to cssHex(blendOver(v35.iris.copy(alpha = tintAlpha), surface)),
                "--p-font-sans" to FontSans,
                "--p-font-mono" to FontMono,
                "--p-radius-card" to "20px",
                "--p-radius-control" to "12px",
            )
            return HtmlThemeTokens(
                dark = palette.dark,
                colorScheme = if (palette.dark) "dark" else "light",
                variables = vars,
            )
        }

        private fun blendOver(fg: Color, bg: Color): Color {
            if (fg.alpha >= 1f) return fg
            val a = fg.alpha.coerceIn(0f, 1f)
            return Color(
                red = fg.red * a + bg.red * (1f - a),
                green = fg.green * a + bg.green * (1f - a),
                blue = fg.blue * a + bg.blue * (1f - a),
                alpha = 1f,
            )
        }

        private fun cssHex(color: Color): String {
            val r = (color.red.coerceIn(0f, 1f) * 255f).roundToInt()
            val g = (color.green.coerceIn(0f, 1f) * 255f).roundToInt()
            val b = (color.blue.coerceIn(0f, 1f) * 255f).roundToInt()
            return String.format(java.util.Locale.US, "#%02x%02x%02x", r, g, b)
        }

        private fun jsString(raw: String): String = buildString(raw.length + 2) {
            append('\'')
            for (c in raw) {
                when (c) {
                    '\\' -> append("\\\\")
                    '\'' -> append("\\'")
                    '\n' -> append("\\n")
                    '\r' -> append("\\r")
                    '<' -> append("\\u003c")
                    '>' -> append("\\u003e")
                    else -> append(c)
                }
            }
            append('\'')
        }
    }
}
