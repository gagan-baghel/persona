package persona.spacepro.remote

/**
 * The exact scripts the Remote Screen WebView evaluates on the hub's `/screen` page (`window.personaScreen`, set only on a
 * page opened with `embed=1`). They carry numbers and booleans only, never user text: typed text becomes keysyms in
 * Kotlin first ([ScreenKeysyms]), so nothing typed can become script.
 *
 * [sendKeys] and [pressKey] evaluate to `"ok"`; to `"missing"` on a page from a hub older than the methods, which the
 * window reports as "update the hub"; or to `"loading"` while the page has not set `window.personaScreen` yet (its
 * screen module loads after the document), which is no reason to blame the hub.
 */
object ScreenPageScripts {
    const val OK = "ok"
    const val MISSING = "missing"
    const val LOADING = "loading"

    fun setControl(on: Boolean): String = "window.personaScreen&&window.personaScreen.setControl($on);"

    fun focus(): String = "window.personaScreen&&window.personaScreen.focus&&window.personaScreen.focus();"

    /** The answer to the page's `{ credentials: "wanted" }`: the headset keeps no sign-in, so the page shows its form. */
    fun signInWithForm(): String = "window.personaScreen&&window.personaScreen.signIn&&window.personaScreen.signIn(null);"

    fun sendKeys(keysyms: IntArray): String = probed("sendKeys", list(keysyms))

    fun pressKey(keysym: Int, modifiers: IntArray): String = probed("pressKey", "$keysym,${list(modifiers)}")

    /** Whether an `evaluateJavascript` result (a JSON value) says the page lacks the method. */
    fun isMissing(result: String?): Boolean = result?.trim()?.removeSurrounding("\"") == MISSING

    /** What a [sendKeys] or [pressKey] result means for the Type bar. */
    enum class KeysResult {
        /** The page took the keys: the typed text can go. */
        Sent,

        /** A hub older than the methods: say "update the hub", keep the text. */
        Missing,

        /** The page is still loading, or the evaluation gave no answer: nothing was sent, so keep the text. */
        NotReady,
    }

    fun keysResult(result: String?): KeysResult = when (result?.trim()?.removeSurrounding("\"")) {
        OK -> KeysResult.Sent
        MISSING -> KeysResult.Missing
        else -> KeysResult.NotReady
    }

    /** The note the Type bar shows after keys did not reach the page. */
    enum class KeysNote {
        /** "Update the hub": the page lacks the methods. */
        HubTooOld,

        /** Typed text did not go: it stays in the field to send again. */
        TextKept,

        /** A chord did not go: there is no text to keep, only something to try again. */
        TryAgain,
    }

    /** The note for a [sendKeys] ([typedText]) or [pressKey] result; none once the keys went. */
    fun keysNote(result: KeysResult, typedText: Boolean): KeysNote? = when (result) {
        KeysResult.Sent -> null
        KeysResult.Missing -> KeysNote.HubTooOld
        KeysResult.NotReady -> if (typedText) KeysNote.TextKept else KeysNote.TryAgain
    }

    /** A "still connecting" note is stale once the page says it is live; "update the hub" still holds. */
    fun keysNoteAfterPhase(note: KeysNote?, phase: ScreenPhase): KeysNote? =
        if (phase == ScreenPhase.Live && note != KeysNote.HubTooOld) null else note

    private fun probed(method: String, args: String): String =
        "window.personaScreen" +
            "?(window.personaScreen.$method?(window.personaScreen.$method($args),\"$OK\"):\"$MISSING\")" +
            ":\"$LOADING\""

    private fun list(values: IntArray): String = values.joinToString(prefix = "[", postfix = "]", separator = ",")
}
