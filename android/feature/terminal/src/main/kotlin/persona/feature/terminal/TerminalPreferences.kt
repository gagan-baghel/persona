package persona.feature.terminal

import android.content.Context
import persona.core.designsystem.AppStyleStore
import java.util.Locale

/** Terminal color theme choice kept on this device (defaults to Dark for backward compatibility). */
enum class TerminalThemeMode(val key: String) {
    Dark("dark"),
    Light("light"),
    FollowApp("follow_app");

    /** Whether the terminal canvas draws its dark palette for a host app in [appDarkTheme]. */
    fun isDark(appDarkTheme: Boolean): Boolean = when (this) {
        Dark -> true
        Light -> false
        FollowApp -> appDarkTheme
    }

    companion object {
        val DEFAULT = Dark
        fun fromKey(key: String?): TerminalThemeMode = entries.firstOrNull { it.key == key } ?: DEFAULT
    }
}

/** Terminal cursor shape kept on this device (aligned with Web `CursorStyle`). */
enum class TerminalCursorStyle(val key: String) {
    Block("block"),
    Underline("underline"),
    Bar("bar");

    companion object {
        val DEFAULT = Block
        fun fromKey(key: String?): TerminalCursorStyle = entries.firstOrNull { it.key == key } ?: DEFAULT
    }
}

/**
 * What the phone remembers about its terminal: kept on this phone for every pairing, never sent to the hub, and kept
 * when the pairing changes.
 */
interface TerminalPreferences {
    /** "Take over" (the phone drives the pane at its own size) or "Read-only" (mirror it at the computer's size) when a terminal opens. */
    var drive: Boolean
    /** The terminal's font size in dp ([TerminalFontSize]): a new size is a new grid, so a driven pane lays itself out again. */
    var fontSize: Float
    /** Opt in to the experimental renderer on this device. Applied at a full-frame boundary. */
    val nativeVtEnabled: Boolean
    /** Device-local recency of home-space computers and last shown shells (IDs only, never uploaded). */
    var homeRecency: HomeTerminalRecency
        get() = HomeTerminalRecency.EMPTY
        set(_) = Unit
    /**
     * Device-local saved shell commands (never uploaded to the hub). Null means unedited so [SavedCommands.SHELL_DEFAULTS]
     * are shown; an empty list stays empty once edited.
     */
    var savedCommands: List<String>?
        get() = null
        set(_) = Unit
    /** Terminal canvas theme: dark (default), light, or follow the app's light/dark appearance. */
    var themeMode: TerminalThemeMode
        get() = TerminalThemeMode.DEFAULT
        set(_) = Unit
    /** Terminal cursor shape: block (default), underline, or vertical bar. */
    var cursorStyle: TerminalCursorStyle
        get() = TerminalCursorStyle.DEFAULT
        set(_) = Unit
    /** Whether the terminal cursor blinks while focused (disabled automatically under Reduce Motion). */
    var cursorBlink: Boolean
        get() = false
        set(_) = Unit
    /** Whether touch taps and scroll drags report mouse clicks/wheel to the driven program (off = local scroll only). */
    var mouseReporting: Boolean
        get() = true
        set(_) = Unit
}

/** The terminal's font size: 7–20 in steps of 0.5 as on iOS, 15 unless the user changed it (iOS changed it to 15 too). */
object TerminalFontSize {
    const val DEFAULT = 15f
    const val MIN = 7f
    const val MAX = 20f
    const val STEP = 0.5f

    fun next(now: Float, up: Boolean): Float = valid(now + if (up) STEP else -STEP)

    /** A stored or computed size inside the range, on a step. */
    fun valid(size: Float): Float =
        if (size.isNaN()) DEFAULT else (Math.round(size / STEP) * STEP).coerceIn(MIN, MAX)

    /** "15", "12.5". */
    fun label(size: Float): String =
        if (size % 1f == 0f) String.format(Locale.ROOT, "%.0f", size) else String.format(Locale.ROOT, "%.1f", size)
}

/** For tests and previews: nothing is written anywhere. */
class MemoryTerminalPreferences(
    override var drive: Boolean = true,
    fontSize: Float = TerminalFontSize.DEFAULT,
    @Volatile override var nativeVtEnabled: Boolean = false,
    override var homeRecency: HomeTerminalRecency = HomeTerminalRecency.EMPTY,
    override var savedCommands: List<String>? = null,
    override var themeMode: TerminalThemeMode = TerminalThemeMode.DEFAULT,
    override var cursorStyle: TerminalCursorStyle = TerminalCursorStyle.DEFAULT,
    override var cursorBlink: Boolean = false,
    override var mouseReporting: Boolean = true,
) : TerminalPreferences {
    override var fontSize: Float = TerminalFontSize.valid(fontSize)
        set(value) { field = TerminalFontSize.valid(value) }
}

/** On the phone (SharedPreferences `persona-terminal`), shared by every pairing. */
internal class SharedTerminalPreferences(context: Context, private val styleStore: AppStyleStore?) : TerminalPreferences {
    private val stored = context.applicationContext.getSharedPreferences("persona-terminal", Context.MODE_PRIVATE)
    override var drive: Boolean
        get() = stored.getBoolean("drive", true)
        set(value) = stored.edit().putBoolean("drive", value).apply()
    override var fontSize: Float
        get() = TerminalFontSize.valid(stored.getFloat("font_size", TerminalFontSize.DEFAULT))
        set(value) = stored.edit().putFloat("font_size", TerminalFontSize.valid(value)).apply()
    override val nativeVtEnabled: Boolean
        get() = styleStore?.terminalNativeVt?.value ?: false
    override var homeRecency: HomeTerminalRecency
        get() = HomeTerminalRecency.decode(stored.getString("home_recency", null))
        set(value) = stored.edit().putString("home_recency", HomeTerminalRecency.encode(value)).apply()
    override var savedCommands: List<String>?
        get() = SavedCommands.decode(stored.getString("saved_commands", null))
        set(value) {
            val editor = stored.edit()
            if (value == null) editor.remove("saved_commands")
            else editor.putString("saved_commands", SavedCommands.encode(value))
            editor.apply()
        }
    override var themeMode: TerminalThemeMode
        get() = try {
            TerminalThemeMode.fromKey(stored.getString("theme_mode", null))
        } catch (_: ClassCastException) {
            TerminalThemeMode.DEFAULT
        }
        set(value) = stored.edit().putString("theme_mode", value.key).apply()
    override var cursorStyle: TerminalCursorStyle
        get() = try {
            TerminalCursorStyle.fromKey(stored.getString("cursor_style", null))
        } catch (_: ClassCastException) {
            TerminalCursorStyle.DEFAULT
        }
        set(value) = stored.edit().putString("cursor_style", value.key).apply()
    override var cursorBlink: Boolean
        get() = try {
            stored.getBoolean("cursor_blink", false)
        } catch (_: ClassCastException) {
            false
        }
        set(value) = stored.edit().putBoolean("cursor_blink", value).apply()
    override var mouseReporting: Boolean
        get() = try {
            stored.getBoolean("mouse_reporting", true)
        } catch (_: ClassCastException) {
            true
        }
        set(value) = stored.edit().putBoolean("mouse_reporting", value).apply()
}
