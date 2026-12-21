package persona.module.knowledge.recording

import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.input.OffsetMapping
import androidx.compose.ui.text.input.TransformedText
import androidx.compose.ui.text.input.VisualTransformation
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.RecordingNowWire
import persona.core.contracts.api.hubCodedFailure
import persona.core.contracts.generated.LarkMeetingJoinAction
import persona.core.contracts.generated.LarkMeetingJoinError
import persona.core.contracts.generated.LarkMeetingJoinErrorCode
import persona.core.contracts.generated.LarkMeetingJoinReason
import persona.core.contracts.generated.LarkMeetingJoinRequest
import persona.core.contracts.generated.LarkJoinRecordingID
import persona.core.contracts.generated.LarkUpcomingMeeting
import java.net.URI
import java.time.Instant
import java.time.OffsetDateTime
import java.util.Locale

/** Maximum meeting password length accepted by the hub (`LarkMeetingJoinRequest`). */
internal const val LARK_PASSWORD_MAX = 64

/** How often a waiting join is polled while visible (`docs/protocol/protocol.md` "Polling"). */
internal const val LARK_WAITING_POLL_MILLIS = 15_000L

/** How often `upcoming` is polled while waiting for calendar authorization. */
internal const val LARK_GRANT_POLL_MILLIS = 5_000L

/** Upper bound for polling `upcoming` after starting calendar authorization. */
internal const val LARK_GRANT_WAIT_MILLIS = 10 * 60_000L

/** How often `GET /api/v1/recordings?now=1` is polled while the Meetings tab is visible. */
internal const val RECORDINGS_ELSEWHERE_POLL_MILLIS = 30_000L

private val ALLOWED_LARK_MEETING_HOSTS = listOf("feishu.cn", "larksuite.com", "larkoffice.com")
private val DIGITS_SEPARATORS_REGEX = Regex("""^[0-9\s\u00A0-]*$""")
private val IN_TEXT_NUMBER_REGEX = Regex("""(?<![0-9])([0-9]{3})[ -]?([0-9]{3})[ -]?([0-9]{3})(?![0-9])""")
private val WHITESPACE_SPLIT_REGEX = Regex("""\s+""")
private val URL_TRIM_CHARS = charArrayOf('<', '>', '(', ')', '[', ']', ',', ';', '"', '\'')

/** Reports whether [host] is a Feishu or Lark domain accepted by the hub (`larkmeetingwire.larkMeetingHost`). */
internal fun isAllowedLarkMeetingHost(host: String?): Boolean {
    val normalized = host?.trim()?.lowercase(Locale.ROOT)?.trimEnd('.') ?: return false
    if (normalized.isEmpty()) return false
    return ALLOWED_LARK_MEETING_HOSTS.any { root ->
        normalized == root || normalized.endsWith(".$root")
    }
}

/**
 * Extracts the 9-digit meeting number from a single Feishu/Lark meeting URL ending in `/j/<9 digits>`
 * on an allowed host (`feishu.cn`, `larksuite.com`, `larkoffice.com`), matching server `MeetingNoFromURL`
 * and iOS `LarkMeetingJoinRules.extractDigits`. Returns null for untrusted hosts or invalid paths.
 */
internal fun meetingDigitsFromUrl(raw: String): String? {
    val trimmed = raw.trim()
    if (!trimmed.contains("/j/")) return null
    val candidate = if (trimmed.contains("://")) trimmed else "https://$trimmed"
    val uri = try {
        URI(candidate)
    } catch (_: Exception) {
        return null
    }
    val scheme = uri.scheme?.lowercase(Locale.ROOT)
    if (scheme != "http" && scheme != "https") return null
    if (uri.userInfo != null) return null
    if (!isAllowedLarkMeetingHost(uri.host)) return null
    val path = uri.path?.trimEnd('/') ?: return null
    val marker = path.lastIndexOf("/j/")
    if (marker < 0) return null
    val digits = path.substring(marker + 3)
    if (digits.length != 9 || !digits.all { it in '0'..'9' }) return null
    return digits
}

/**
 * Extracts the 9-digit meeting number from typed digits (with optional spaces/dashes/NBSP) or a pasted
 * Feishu/Lark meeting link ending in `/j/<9 digits>`. Returns null if [text] is not a valid 9-digit
 * number or trusted Feishu/Lark meeting link.
 */
internal fun meetingDigits(text: String): String? {
    val trimmed = text.trim()
    if (trimmed.isEmpty()) return null
    if (trimmed.contains("://") || trimmed.contains("/j/")) {
        return meetingDigitsFromUrl(trimmed)
    }
    if (!DIGITS_SEPARATORS_REGEX.matches(trimmed)) return null
    val digits = trimmed.filter { it in '0'..'9' }
    return digits.takeIf { it.length == 9 }
}

/**
 * Normalizes a valid typed meeting number or pasted Feishu/Lark meeting link for `LarkMeetingJoinRequest.meetingNo`.
 * Preserves valid links containing `://` or `/j/` so the hub runs its authoritative host check too, matching iOS.
 */
internal fun meetingNoForRequest(text: String): String? {
    val trimmed = text.trim()
    val digits = meetingDigits(trimmed) ?: return null
    return if (trimmed.contains("://") || trimmed.contains("/j/")) trimmed else digits
}

/** Formats ASCII digits in groups of three (`123456789` → `123 456 789`). */
internal fun groupMeetingDigits(digits: String): String =
    digits.chunked(3).joinToString(" ")

/**
 * Normalizes what the owner typed or pasted into the meeting number field without injecting grouping spaces
 * into the underlying text (display grouping is handled by [MeetingNumberVisualTransformation] so cursor
 * position never jumps while typing one digit at a time):
 * - Typed digits (with optional spaces/dashes) become pure digits (`1234` → `"1234"`).
 * - A valid Feishu/Lark meeting link (bare or inside pasted invite text) becomes the trimmed link verbatim.
 * - An untrusted URL or invalid link is kept verbatim so the field displays an error instead of silently
 *   extracting digits from an arbitrary host.
 * - A single 9-digit number inside plain pasted invite text (with no URL) becomes its 9 pure digits.
 */
internal fun normalizeMeetingNumberInput(text: String): String {
    if (text.isEmpty()) return ""
    if (DIGITS_SEPARATORS_REGEX.matches(text)) {
        return text.filter { it in '0'..'9' }
    }
    val trimmed = text.trim()
    if (trimmed.contains("://") || trimmed.contains("/j/")) {
        if (meetingDigitsFromUrl(trimmed) != null) return trimmed
        val tokens = trimmed.split(WHITESPACE_SPLIT_REGEX)
            .map { it.trim(*URL_TRIM_CHARS) }
            .filter { it.contains("://") || it.contains("/j/") }
        if (tokens.isNotEmpty()) {
            val validLinks = tokens.filter { meetingDigitsFromUrl(it) != null }
            return if (tokens.size == 1 && validLinks.size == 1) validLinks[0] else text
        }
        return text
    }
    val matches = IN_TEXT_NUMBER_REGEX.findAll(text).toList()
    if (matches.size == 1) {
        val m = matches[0]
        return m.groupValues[1] + m.groupValues[2] + m.groupValues[3]
    }
    return text
}

/**
 * Visually formats up to 9 pure ASCII digits in groups of three (`123456789` → `123 456 789`) with an exact
 * [OffsetMapping] while leaving links, non-digit text, and >9-digit inputs untouched.
 */
internal object MeetingNumberVisualTransformation : VisualTransformation {
    override fun filter(text: AnnotatedString): TransformedText {
        val raw = text.text
        if (raw.isEmpty() || raw.length > 9 || !raw.all { it in '0'..'9' }) {
            return TransformedText(text, OffsetMapping.Identity)
        }
        val grouped = groupMeetingDigits(raw)
        val mapping = object : OffsetMapping {
            override fun originalToTransformed(offset: Int): Int {
                val clamped = offset.coerceIn(0, raw.length)
                val spaces = if (clamped == 0) 0 else (clamped - 1) / 3
                return (clamped + spaces).coerceAtMost(grouped.length)
            }

            override fun transformedToOriginal(offset: Int): Int {
                val clamped = offset.coerceIn(0, grouped.length)
                val spacesBefore = clamped / 4
                return (clamped - spacesBefore).coerceIn(0, raw.length)
            }
        }
        return TransformedText(AnnotatedString(grouped), mapping)
    }
}

/** Validates an external Feishu / developer console URL before opening it in-app. */
internal fun safeExternalWebUrl(raw: String?): String? {
    val trimmed = raw?.trim().orEmpty()
    if (trimmed.isEmpty()) return null
    val parsed = try {
        URI(trimmed)
    } catch (_: Exception) {
        return null
    }
    val scheme = parsed.scheme?.lowercase()
    if (scheme != "http" && scheme != "https") return null
    if (parsed.host.isNullOrBlank() || parsed.userInfo != null) return null
    return trimmed
}

/** Parses an RFC 3339 timestamp safely without throwing. */
internal fun parseLarkInstant(raw: String?): Instant? {
    val trimmed = raw?.trim().orEmpty()
    if (trimmed.isEmpty()) return null
    return try {
        OffsetDateTime.parse(trimmed).toInstant()
    } catch (_: Exception) {
        null
    }
}

/** Decodes a hub refusal on any of the four Feishu meeting routes into a typed [LarkMeetingJoinError]. */
internal fun parseLarkMeetingJoinError(error: Throwable): LarkMeetingJoinError? {
    val coded = hubCodedFailure(error) ?: return null
    val rawBody = coded.rawBody?.trim().orEmpty()
    if (rawBody.isNotEmpty()) {
        val decoded = try {
            JsonCodec.decodeFromString(LarkMeetingJoinError.serializer(), rawBody)
        } catch (_: Exception) {
            null
        }
        if (decoded != null && (decoded.code !is LarkMeetingJoinErrorCode.Unknown || decoded.code.raw.isNotEmpty() || decoded.error.isNotBlank())) {
            val normalizedCode = when {
                decoded.code !is LarkMeetingJoinErrorCode.Unknown || decoded.code.raw.isNotEmpty() -> decoded.code
                coded.status == 403 -> LarkMeetingJoinErrorCode.Forbidden
                else -> decoded.code
            }
            return decoded.copy(code = normalizedCode)
        }
    }
    val code = when {
        !coded.code.isNullOrBlank() -> LarkMeetingJoinErrorCode.of(coded.code!!)
        coded.status == 403 -> LarkMeetingJoinErrorCode.Forbidden
        else -> return null
    }
    val rawMessage = (coded as? Throwable)?.message?.trim().orEmpty()
    val errorText = if (rawMessage.startsWith("HTTP ")) "" else rawMessage
    return LarkMeetingJoinError(error = errorText, code = code)
}

/** True when a refusal means this hub or device cannot offer the Feishu meeting option. */
internal fun LarkMeetingJoinErrorCode.hidesLarkOption(): Boolean =
    this == LarkMeetingJoinErrorCode.Forbidden || this == LarkMeetingJoinErrorCode.LarkMeetingJoinOff

/**
 * Resolves the next action offered on a failed join:
 * obeys the hub's explicit [action] when present, and falls back to [reason] only when [action] is omitted on wire.
 */
internal fun resolveJoinFailureAction(
    action: LarkMeetingJoinAction?,
    reason: LarkMeetingJoinReason?,
): LarkMeetingJoinAction = when (action) {
    LarkMeetingJoinAction.Password -> LarkMeetingJoinAction.Password
    LarkMeetingJoinAction.EnablePermissions -> LarkMeetingJoinAction.EnablePermissions
    LarkMeetingJoinAction.None,
    is LarkMeetingJoinAction.Unknown,
    -> LarkMeetingJoinAction.None
    null -> when (reason) {
        LarkMeetingJoinReason.PasswordRequired,
        LarkMeetingJoinReason.PasswordWrong,
        -> LarkMeetingJoinAction.Password
        LarkMeetingJoinReason.NoPermission -> LarkMeetingJoinAction.EnablePermissions
        else -> LarkMeetingJoinAction.None
    }
}

/** Where a meeting recording's audio comes from on the Meetings screen. */
internal enum class MeetingSourceChoice {
    ThisDevice,
    FeishuMeeting,
}

/** State of the owner's upcoming Feishu calendar list in the picker. */
internal sealed interface LarkCalendarState {
    data object Loading : LarkCalendarState
    data object Failed : LarkCalendarState
    data object Unavailable : LarkCalendarState
    data class NeedsGrant(
        val grantPending: Boolean = false,
        val grantLink: String? = null,
        val askingGrant: Boolean = false,
        val openedGrant: Boolean = false,
        val grantError: Boolean = false,
    ) : LarkCalendarState

    data class Ready(
        val events: List<LarkUpcomingMeeting> = emptyList(),
    ) : LarkCalendarState
}

/**
 * The owner's current choice in the Feishu meeting picker.
 * [password] is strictly in-memory and never persisted to disk or saved instance state.
 */
internal data class LarkMeetingPick(
    val number: String = "",
    val event: LarkUpcomingMeeting? = null,
    val password: String = "",
    val passwordExpanded: Boolean = false,
    val numberRefused: Boolean = false,
    val numberErrorMessage: String? = null,
) {
    val isReady: Boolean get() = event != null || meetingDigits(number) != null
}

internal enum class LarkJoinPhase {
    Joining,
    Waiting,
    Joined,
    Failed,
}

internal enum class LarkJoinFailureNote {
    Off,
    Forbidden,
    Request,
}

internal data class LarkPermissionsOutcome(
    val ok: Boolean,
    val words: String = "",
    val link: String? = null,
    val isApplyLink: Boolean = false,
)

/**
 * Active Feishu meeting join card state shown in place of the idle entry card.
 * [request] never stores the meeting password.
 */
internal data class LarkJoinCardState(
    val phase: LarkJoinPhase,
    val request: LarkMeetingJoinRequest,
    val title: String = "",
    val recordingId: LarkJoinRecordingID? = null,
    val message: String = "",
    val retryable: Boolean = false,
    val action: LarkMeetingJoinAction = LarkMeetingJoinAction.None,
    val giveUpAt: String? = null,
    val cancelling: Boolean = false,
    val cancelError: Boolean = false,
    val note: LarkJoinFailureNote? = null,
    val enablingPermissions: Boolean = false,
    val permissionsOutcome: LarkPermissionsOutcome? = null,
    val permissionsError: Boolean = false,
)

internal data class LarkMeetingUiState(
    val sourceChoice: MeetingSourceChoice = MeetingSourceChoice.ThisDevice,
    val hiddenByHub: Boolean = false,
    val calendar: LarkCalendarState = LarkCalendarState.Loading,
    val calendarLoadedOnce: Boolean = false,
    val pick: LarkMeetingPick = LarkMeetingPick(),
    val join: LarkJoinCardState? = null,
    val elsewhere: List<RecordingNowWire> = emptyList(),
    val stoppingElsewhereIds: Set<String> = emptySet(),
    val elsewhereStopError: Boolean = false,
) {
    fun isLarkAvailable(featureEnabled: Boolean): Boolean = featureEnabled && !hiddenByHub
    fun isLarkSelected(featureEnabled: Boolean): Boolean =
        isLarkAvailable(featureEnabled) && sourceChoice == MeetingSourceChoice.FeishuMeeting
}
