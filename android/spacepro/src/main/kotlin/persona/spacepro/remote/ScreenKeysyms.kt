package persona.spacepro.remote

import persona.core.contracts.api.ComputerOs

/**
 * X11 keysyms (RFC 6143 §7.5.4) the hub's `/screen` page sends to the computer for the headset's Type bar and chord
 * buttons. Printable Latin-1 is itself, anything else is X11's Unicode keysym (0x01000000 + its code point): the same rule
 * as the web page's `keysymsOf` (web/src/modules/screen-share/screen.ts) and the Apple client. A hardware keyboard does
 * not come through here: its key events go to the WebView, whose page maps them itself.
 */
object ScreenKeysyms {
    const val BACKSPACE = 0xff08
    const val RETURN = 0xff0d
    const val TAB = 0xff09
    const val ESCAPE = 0xff1b
    const val LEFT = 0xff51
    const val UP = 0xff52
    const val RIGHT = 0xff53
    const val DOWN = 0xff54

    /** ⌘ on a Mac, as the Apple client sends it. */
    const val SUPER_L = 0xffeb

    /** Ctrl: the copy / paste modifier on Linux and Windows, where Super opens the launcher instead. */
    const val CONTROL_L = 0xffe3

    /** Returns true for navigation/control keys that are pressed without Cmd/Ctrl modifiers. */
    fun isStandaloneKey(keysym: Int): Boolean = when (keysym) {
        BACKSPACE, RETURN, TAB, ESCAPE, LEFT, UP, RIGHT, DOWN -> true
        else -> false
    }

    /**
     * The modifier the copy / paste buttons hold on [os]: Ctrl on Linux and Windows, ⌘ on a Mac. An unknown system gets
     * ⌘, since Screen Sharing (the usual target) is a Mac's.
     */
    fun shortcutModifier(os: ComputerOs?): Int = when (os) {
        ComputerOs.Linux, ComputerOs.Windows -> CONTROL_L
        ComputerOs.Mac, null -> SUPER_L
    }

    private const val UNICODE_BASE = 0x0100_0000

    /** One code point as a keysym; line breaks are Return and a tab is Tab. */
    fun ofCodePoint(cp: Int): Int = when {
        cp == '\n'.code || cp == '\r'.code -> RETURN
        cp == '\t'.code -> TAB
        cp in 0x20..0x7e || cp in 0xa0..0xff -> cp
        else -> UNICODE_BASE + cp
    }

    /** Text as keysyms, one per code point (so emoji and other astral characters stay whole), then Return when [enter]. */
    fun ofText(text: String, enter: Boolean): IntArray {
        val out = ArrayList<Int>(text.length + 1)
        var i = 0
        while (i < text.length) {
            val cp = text.codePointAt(i)
            val _ = out.add(ofCodePoint(cp))
            i += Character.charCount(cp)
        }
        if (enter) {
            val _ = out.add(RETURN)
        }
        return out.toIntArray()
    }
}
