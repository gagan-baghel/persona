package persona.spatialcockpit.domain.text

/**
 * A user-visible sentence produced outside the UI layer.
 *
 * Domain and data code never builds display strings: it names a [TextKey] and its arguments, and the UI resolves them
 * from `strings_cockpit.xml` (English in `values/`, Simplified Chinese in `values-zh/`, Japanese in
 * `values-ja/`). Text that comes from the person or an Agent verbatim (a typed instruction, a command line) stays [Raw].
 */
sealed interface UiText {
    /** A localized string; [args] are `String`, `Number` or nested [UiText] values, in placeholder order. */
    data class Res(val key: TextKey, val args: List<Any> = emptyList()) : UiText

    /** Text shown exactly as given, never translated. */
    data class Raw(val value: String) : UiText

    companion object {
        fun of(key: TextKey, vararg args: Any): UiText = Res(key, args.toList())
        fun raw(value: String): UiText = Raw(value)
    }
}

/** Resource name of a key: `cockpit_` plus the lower-case enum name, e.g. [TextKey.STATUS_RUNNING] -> `cockpit_status_running`. */
val TextKey.resourceName: String
    get() = "cockpit_" + name.lowercase()

/**
 * Renders a [UiText] with a lookup for keys. The UI passes a lookup backed by Android resources; tests pass a fake, so
 * every layer below the UI stays plain JVM code.
 */
fun UiText.render(lookup: (TextKey, Array<Any>) -> String): String = when (this) {
    is UiText.Raw -> value
    is UiText.Res -> lookup(key, args.map { if (it is UiText) it.render(lookup) else it }.toTypedArray())
}

/** Every key of the non-UI layers. Each one must exist in all three `strings_cockpit.xml` files (unit-tested). */
enum class TextKey {
    // Agent status, risk, sender, decision source, input mode.
    STATUS_RUNNING,
    STATUS_WAITING,
    STATUS_COMPLETED,
    STATUS_FAILED,
    RISK_LOW,
    RISK_MEDIUM,
    RISK_HIGH,
    SENDER_USER,
    SENDER_AGENT,
    SENDER_TOOL,
    SENDER_SYSTEM,
    SOURCE_GAZE_PINCH,
    SOURCE_LEFT_PINCH,
    SOURCE_ROTATE,
    SOURCE_ORB_TAP,
    SOURCE_VOICE,
    SOURCE_PANEL,
    MODE_VOICE,
    MODE_TEXT,
    MODE_QUICK,

    // Directions around the person (argument: signed degrees, e.g. "+26").
    DIRECTION_AHEAD,
    DIRECTION_LEFT,
    DIRECTION_RIGHT,
    STEP_IDLE,

    // Gateway names and failures.
    GATEWAY_MOCK,
    GATEWAY_HTTP,
    ERROR_AGENT_NOT_FOUND,
    ERROR_NO_MATCHING_CONFIRMATION,
    ERROR_EMPTY_INSTRUCTION,
    ERROR_ALL_WAITING,
    ERROR_HUB_NOT_CONFIGURED,
    ERROR_DEMO_ONLY,
    ERROR_ACTION_FAILED,

    // Alerts and messages from the demo script.
    ALERT_CONFIRMATION_REQUESTED,
    ALERT_SCENARIO_RESET,
    ALERT_STILL_WAITING,
    ALERT_NEW_BLOCKER,
    ALERT_RETRY_REQUESTED,
    ALERT_TASK_COMPLETED,
    MSG_APPROVED,
    MSG_REJECTED,
    MSG_NOTE,
    MSG_COMMAND_RECEIVED,
    MSG_RESPONDING_TO,
    MSG_ALL_STEPS_PASSED,
    MSG_STEP_ADVANCED,
    MSG_NEXT_TASK,
    MSG_BLOCKED,

    // Coordinator banners.
    BANNER_READY,
    BANNER_GAZE_LOCKED,
    BANNER_COMMAND_SENT,
    BANNER_GATEWAY_HTTP,
    BANNER_GATEWAY_HTTP_NOT_CONNECTED,
    BANNER_GATEWAY_MOCK,
    BANNER_STAGE_UNAVAILABLE,
    BANNER_MIC_ALLOWED,
    BANNER_MIC_DENIED,
    BANNER_HIGH_RISK_NEEDS_CONFIRM,

    // Voice capture and tracking status.
    VOICE_IDLE,
    VOICE_NO_PERMISSION,
    VOICE_NO_RECOGNIZER,
    VOICE_LISTENING,
    VOICE_PROCESSING,
    VOICE_ERROR,
    VOICE_RECOGNIZED,
    VOICE_NOTHING_HEARD,
    VOICE_UNAVAILABLE,
    VOICE_INJECTED,
    VOICE_STOPPED,
    TRACKING_SIMULATOR,
    TRACKING_EYE_AND_HAND,
    TRACKING_HEAD_AND_HAND,
    TRACKING_FALLBACK,

    // Demo projects.
    PROJECT_CORE,
    PROJECT_CORE_SUBTITLE,
    PROJECT_SPATIAL,
    PROJECT_SPATIAL_SUBTITLE,
    PROJECT_QA,
    PROJECT_QA_SUBTITLE,
    PROJECT_FALLBACK_SUBTITLE,

    // Demo confirmation templates.
    TPL_INDEX_MIGRATION,
    TPL_INDEX_MIGRATION_IMPACT,
    TPL_CLEAN_NDK_CACHE,
    TPL_CLEAN_NDK_CACHE_IMPACT,
    TPL_MANIFEST_PERMISSIONS,
    TPL_MANIFEST_PERMISSIONS_IMPACT,
    TPL_SCHEMA_SNAPSHOT,
    TPL_SCHEMA_SNAPSHOT_IMPACT,

    // Demo Agents: roles, steps (title + detail), opening messages.
    ROLE_ATLAS,
    ROLE_CIPHER,
    ROLE_NOVA,
    ROLE_LYRIC,
    ROLE_SENTINEL,
    ATLAS_STEP_0,
    ATLAS_STEP_0_DETAIL,
    ATLAS_STEP_1,
    ATLAS_STEP_1_DETAIL,
    ATLAS_STEP_2,
    ATLAS_STEP_3,
    ATLAS_STEP_3_DETAIL,
    ATLAS_MSG_USER,
    ATLAS_MSG_AGENT,
    CIPHER_CONFIRM_TITLE,
    CIPHER_CONFIRM_IMPACT,
    CIPHER_STEP_0,
    CIPHER_STEP_0_DETAIL,
    CIPHER_STEP_1,
    CIPHER_STEP_1_DETAIL,
    CIPHER_STEP_2,
    CIPHER_STEP_2_DETAIL,
    CIPHER_STEP_3,
    CIPHER_STEP_3_DETAIL,
    CIPHER_MSG_USER,
    CIPHER_MSG_TOOL,
    NOVA_STEP_0,
    NOVA_STEP_0_DETAIL,
    NOVA_STEP_1,
    NOVA_STEP_1_DETAIL,
    NOVA_STEP_2,
    NOVA_STEP_2_DETAIL,
    NOVA_STEP_3,
    NOVA_MSG_USER,
    NOVA_MSG_AGENT,
    LYRIC_STEP_0,
    LYRIC_STEP_0_DETAIL,
    LYRIC_STEP_1,
    LYRIC_STEP_1_DETAIL,
    LYRIC_STEP_2,
    LYRIC_STEP_2_DETAIL,
    LYRIC_MSG_AGENT,
    SENTINEL_STEP_0,
    SENTINEL_STEP_0_DETAIL,
    SENTINEL_STEP_1,
    SENTINEL_STEP_1_DETAIL,
    SENTINEL_STEP_2,
    SENTINEL_STEP_2_DETAIL,
    SENTINEL_MSG_TOOL,
}

/** A failure whose message the UI can show in the person's language. */
class CockpitException(val text: UiText) : Exception(text.toString())
