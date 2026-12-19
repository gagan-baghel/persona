package persona.spacepro.state

/**
 * Hardware keyboard keys to the key names `POST …/keys` takes ("enter", "ctrl+c", "shift+tab"), the same names the
 * phone app's terminal and the web send (web/src/lib/terminal-keys.ts). Takes Android key codes as plain integers so it
 * runs in JVM tests; the constants below equal `android.view.KeyEvent.KEYCODE_*`.
 */
object TerminalKeyMapper {
    sealed interface Input {
        data class Named(val name: String) : Input
        data class Text(val text: String) : Input
    }

    const val KEYCODE_DPAD_UP = 19
    const val KEYCODE_DPAD_DOWN = 20
    const val KEYCODE_DPAD_LEFT = 21
    const val KEYCODE_DPAD_RIGHT = 22
    const val KEYCODE_ALT_LEFT = 57
    const val KEYCODE_ALT_RIGHT = 58
    const val KEYCODE_SHIFT_LEFT = 59
    const val KEYCODE_SHIFT_RIGHT = 60
    const val KEYCODE_TAB = 61
    const val KEYCODE_ENTER = 66
    const val KEYCODE_DEL = 67
    const val KEYCODE_PAGE_UP = 92
    const val KEYCODE_PAGE_DOWN = 93
    const val KEYCODE_ESCAPE = 111
    const val KEYCODE_FORWARD_DEL = 112
    const val KEYCODE_CTRL_LEFT = 113
    const val KEYCODE_CTRL_RIGHT = 114
    const val KEYCODE_MOVE_HOME = 122
    const val KEYCODE_MOVE_END = 123
    const val KEYCODE_INSERT = 124
    const val KEYCODE_F1 = 131
    const val KEYCODE_F12 = 142
    const val KEYCODE_NUMPAD_ENTER = 160

    private val modifierKeys = setOf(
        KEYCODE_CTRL_LEFT, KEYCODE_CTRL_RIGHT, KEYCODE_ALT_LEFT, KEYCODE_ALT_RIGHT, KEYCODE_SHIFT_LEFT, KEYCODE_SHIFT_RIGHT,
    )

    /** True for a bare modifier press, which is consumed without sending anything. */
    fun isModifierOnly(keyCode: Int): Boolean = keyCode in modifierKeys

    private fun baseName(keyCode: Int): String? = when (keyCode) {
        KEYCODE_ENTER, KEYCODE_NUMPAD_ENTER -> "enter"
        KEYCODE_DEL -> "backspace"
        KEYCODE_FORWARD_DEL -> "delete"
        KEYCODE_ESCAPE -> "esc"
        KEYCODE_TAB -> "tab"
        KEYCODE_DPAD_UP -> "up"
        KEYCODE_DPAD_DOWN -> "down"
        KEYCODE_DPAD_LEFT -> "left"
        KEYCODE_DPAD_RIGHT -> "right"
        KEYCODE_MOVE_HOME -> "home"
        KEYCODE_MOVE_END -> "end"
        KEYCODE_PAGE_UP -> "pageup"
        KEYCODE_PAGE_DOWN -> "pagedown"
        KEYCODE_INSERT -> "insert"
        in KEYCODE_F1..KEYCODE_F12 -> "f${keyCode - KEYCODE_F1 + 1}"
        else -> null
    }

    /**
     * [unicodeChar] is the character the key produces without ctrl / alt (`KeyEvent.getUnicodeChar` with those meta
     * bits cleared), 0 when it produces none. Returns null for keys the terminal has no name for.
     */
    fun map(keyCode: Int, unicodeChar: Int, ctrl: Boolean, alt: Boolean, shift: Boolean): Input? {
        if (isModifierOnly(keyCode)) return null
        val prefix = listOfNotNull(
            "ctrl".takeIf { ctrl },
            "alt".takeIf { alt },
            "shift".takeIf { shift },
        )
        baseName(keyCode)?.let { base -> return Input.Named((prefix + base).joinToString("+")) }
        if (unicodeChar <= 0 || !Character.isValidCodePoint(unicodeChar) || Character.isISOControl(unicodeChar)) return null
        val text = String(Character.toChars(unicodeChar))
        if (!ctrl && !alt) return Input.Text(text)
        // Ctrl+Shift+letter is the terminal copy / paste chord on most desktops: never send it as ctrl+letter
        // (Ctrl+Shift+C would interrupt the Agent). Left to the system instead.
        if (ctrl && shift && Character.isLetter(unicodeChar)) return null
        // With ctrl / alt the shifted character is already in the text, so shift is not repeated (ctrl+c, alt+b).
        val chord = listOfNotNull("ctrl".takeIf { ctrl }, "alt".takeIf { alt })
        val key = if (text == " ") "space" else text.lowercase()
        return Input.Named((chord + key).joinToString("+"))
    }
}
