package persona.spatialcockpit.domain.model

import persona.spatialcockpit.domain.text.TextKey
import persona.spatialcockpit.domain.text.UiText
import kotlin.math.PI
import kotlin.math.abs
import kotlin.math.cos
import kotlin.math.roundToInt
import kotlin.math.sin

enum class AgentStatus(val label: TextKey) {
    RUNNING(TextKey.STATUS_RUNNING),
    WAITING_CONFIRMATION(TextKey.STATUS_WAITING),
    COMPLETED(TextKey.STATUS_COMPLETED),
    FAILED(TextKey.STATUS_FAILED)
}

enum class RiskLevel(val label: TextKey) {
    LOW(TextKey.RISK_LOW),
    MEDIUM(TextKey.RISK_MEDIUM),
    HIGH(TextKey.RISK_HIGH)
}

enum class StepState {
    COMPLETED,
    ACTIVE,
    BLOCKED,
    PENDING,
    FAILED
}

enum class MessageSender(val label: TextKey) {
    USER(TextKey.SENDER_USER),
    AGENT(TextKey.SENDER_AGENT),
    TOOL(TextKey.SENDER_TOOL),
    SYSTEM(TextKey.SENDER_SYSTEM)
}

enum class ConfirmationDecision {
    APPROVE,
    REJECT
}

enum class DecisionSource(val label: TextKey) {
    GAZE_PINCH(TextKey.SOURCE_GAZE_PINCH),
    LEFT_PINCH_REJECT(TextKey.SOURCE_LEFT_PINCH),
    SPATIAL_ROTATE(TextKey.SOURCE_ROTATE),
    SPATIAL_ORB_TAP(TextKey.SOURCE_ORB_TAP),
    VOICE_COMMAND(TextKey.SOURCE_VOICE),
    PANEL_BUTTON(TextKey.SOURCE_PANEL)
}

enum class CommandInputMode(val label: TextKey) {
    VOICE(TextKey.MODE_VOICE),
    TEXT(TextKey.MODE_TEXT),
    QUICK_PRESET(TextKey.MODE_QUICK)
}

enum class SpatialAlertType {
    CONFIRMATION_REQUIRED,
    APPROVED,
    REJECTED,
    TASK_COMPLETED,
    TASK_FAILED
}

/**
 * Where an Agent's orb sits around the person: [azimuthDeg] is 0 straight ahead, negative to the left, positive to
 * the right; the orb is [radiusMeters] away at [elevationMeters] above eye level.
 */
data class SpatialSlot(
    val slotIndex: Int,
    val azimuthDeg: Float,
    val elevationMeters: Float,
    val radiusMeters: Float
) {
    val xMeters: Float
        get() = radiusMeters * sin(azimuthDeg * (PI.toFloat() / 180f))

    val yMeters: Float
        get() = elevationMeters

    val zMeters: Float
        get() = -radiusMeters * cos(azimuthDeg * (PI.toFloat() / 180f))

    /** "Ahead 0°", "Left −26°", "Right +26°" in the person's language. */
    val direction: UiText
        get() = directionOf(azimuthDeg)

    companion object {
        /** Within this many degrees of 0 an orb counts as straight ahead. */
        const val AHEAD_TOLERANCE_DEG = 5f

        fun directionOf(azimuthDeg: Float): UiText {
            val degrees = azimuthDeg.roundToInt()
            return when {
                abs(azimuthDeg) < AHEAD_TOLERANCE_DEG -> UiText.of(TextKey.DIRECTION_AHEAD)
                azimuthDeg < 0 -> UiText.of(TextKey.DIRECTION_LEFT, degrees.toString())
                else -> UiText.of(TextKey.DIRECTION_RIGHT, "+$degrees")
            }
        }
    }
}

data class AgentStep(
    val index: Int,
    val title: UiText,
    val detail: UiText,
    val state: StepState
)

data class ChatMessage(
    val id: String,
    val sender: MessageSender,
    val content: UiText,
    val timestampLabel: String,
    val isVoiceOrigin: Boolean = false
)

data class PendingConfirmation(
    val id: String,
    val agentId: String,
    val agentName: String,
    val projectName: UiText,
    val title: UiText,
    /** The exact command the Agent wants to run; shown verbatim, never translated. */
    val commandPreview: String,
    val impactSummary: UiText,
    val riskLevel: RiskLevel,
    val createdAtEpochMs: Long,
    val waitingSeconds: Int,
    val azimuthDeg: Float
) {
    val direction: UiText
        get() = SpatialSlot.directionOf(azimuthDeg)
}

data class AgentSession(
    val id: String,
    /** A proper name such as "Cipher-DB"; not translated. */
    val name: String,
    val roleTag: UiText,
    val projectId: String,
    val projectName: UiText,
    val status: AgentStatus,
    val progress: Float,
    val currentStepIndex: Int,
    val steps: List<AgentStep>,
    val messages: List<ChatMessage>,
    val pendingConfirmation: PendingConfirmation?,
    val spatialSlot: SpatialSlot,
    val totalBlockedSeconds: Int = 0
) {
    val currentStepTitle: UiText
        get() = steps.getOrNull(currentStepIndex)?.title ?: UiText.of(TextKey.STEP_IDLE)
}

data class AgentProjectGroup(
    val id: String,
    val name: UiText,
    val subtitle: UiText,
    val agents: List<AgentSession>
) {
    val waitingCount: Int
        get() = agents.count { it.status == AgentStatus.WAITING_CONFIRMATION }

    val runningCount: Int
        get() = agents.count { it.status == AgentStatus.RUNNING }
}

data class SpatialAlertEvent(
    val eventId: String,
    val agentId: String,
    val agentName: String,
    val alertType: SpatialAlertType,
    val spatialSlot: SpatialSlot,
    val summary: UiText,
    val timestampMs: Long
)

data class CockpitMetrics(
    val totalAgents: Int,
    val runningCount: Int,
    val waitingCount: Int,
    val completedCount: Int,
    val failedCount: Int,
    val resolvedConfirmations: Int,
    val savedWaitMinutesEstimate: Int
) {
    companion object {
        val EMPTY = CockpitMetrics(0, 0, 0, 0, 0, 0, 0)
    }
}
