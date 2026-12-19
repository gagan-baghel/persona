package persona.spacepro.remote

import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.contentOrNull

/** Where the hub's `/screen` page stands (its `Phase.kind`, web/src/modules/screen-share/ScreenView.tsx). */
enum class ScreenPhase {
    Checking,
    Blocked,
    Connecting,
    SignIn,
    Live,
    Closed,
    Unknown,
    ;

    /**
     * Reconnect is offered where the page has stopped (refused, or disconnected), and where it never said anything: the
     * TLS pin check failed before it loaded, or a hub older than the phase messages serves it.
     */
    val offersReconnect: Boolean get() = this == Closed || this == Blocked || this == Unknown

    /**
     * Whether typed keys can reach the computer: the page is live, or it has said nothing yet (a hub older than the
     * phase messages, or a page still loading, which [ScreenPageScripts.keysResult] reports). While it connects or asks
     * for a sign-in, keys would be dropped.
     */
    val takesKeys: Boolean get() = this == Live || this == Unknown
}

/** One message the page sends the app through `toApp` (posted to `personaScreenAndroid` as a JSON string). */
sealed interface ScreenPageEvent {
    data class Phase(val kind: ScreenPhase) : ScreenPageEvent

    /** The Mac asks for a sign-in; the headset keeps none, so it answers `personaScreen.signIn(null)` for the form. */
    data object CredentialsWanted : ScreenPageEvent

    /** One-tap unlock asks for the kept password; the headset keeps none and says nothing. */
    data object Unlock : ScreenPageEvent

    /** A sign-in worked and the user ticked "Remember"; the headset stores nothing in this phase. */
    data class CredentialsWorked(val account: String, val password: String) : ScreenPageEvent {
        override fun toString(): String = "CredentialsWorked(account=$account, password=<redacted>)"
    }

    data object Forget : ScreenPageEvent
}

/** Parses the page's messages with a strict shape; anything else is null, and nothing here throws. */
object ScreenPageEvents {
    private val json = Json { ignoreUnknownKeys = true }

    fun parse(raw: String?): ScreenPageEvent? {
        if (raw.isNullOrBlank()) return null
        val obj = try {
            json.parseToJsonElement(raw) as? JsonObject
        } catch (_: Exception) {
            null
        } ?: return null
        obj.string("phase")?.let { return ScreenPageEvent.Phase(phaseOf(it)) }
        return when (obj.string("credentials")) {
            "wanted" -> ScreenPageEvent.CredentialsWanted
            "unlock" -> ScreenPageEvent.Unlock
            "forget" -> ScreenPageEvent.Forget
            "worked" -> {
                val account = obj.string("account") ?: return null
                val password = obj.string("password") ?: return null
                ScreenPageEvent.CredentialsWorked(account, password)
            }
            else -> null
        }
    }

    fun phaseOf(kind: String): ScreenPhase = when (kind) {
        "checking" -> ScreenPhase.Checking
        "blocked" -> ScreenPhase.Blocked
        "connecting" -> ScreenPhase.Connecting
        "signin" -> ScreenPhase.SignIn
        "live" -> ScreenPhase.Live
        "closed" -> ScreenPhase.Closed
        else -> ScreenPhase.Unknown
    }

    private fun JsonObject.string(key: String): String? =
        (this[key] as? JsonPrimitive)?.takeIf { it.isString }?.contentOrNull
}
