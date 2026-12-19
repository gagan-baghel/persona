package persona.spatialcockpit.domain.interaction

import persona.spatialcockpit.domain.model.AgentSession
import persona.spatialcockpit.domain.model.AgentStatus
import persona.spatialcockpit.domain.model.ConfirmationDecision
import persona.spatialcockpit.domain.model.DecisionSource
import persona.spatialcockpit.domain.model.RiskLevel
import kotlin.math.PI
import kotlin.math.acos
import kotlin.math.atan2
import kotlin.math.cos
import kotlin.math.sin
import kotlin.math.sqrt

data class GazeRay(
    val originX: Float = 0f,
    val originY: Float = 0.18f,
    val originZ: Float = 0f,
    val dirX: Float = 0f,
    val dirY: Float = 0f,
    val dirZ: Float = -1f
) {
    companion object {
        fun fromYawPitchDeg(yawDeg: Float, pitchDeg: Float = 0f): GazeRay {
            val yawRad = yawDeg * (PI.toFloat() / 180f)
            val pitchRad = pitchDeg * (PI.toFloat() / 180f)
            val cosPitch = cos(pitchRad)
            return GazeRay(
                dirX = sin(yawRad) * cosPitch,
                dirY = sin(pitchRad),
                dirZ = -cos(yawRad) * cosPitch
            )
        }

        fun fromQuaternion(
            posX: Float,
            posY: Float,
            posZ: Float,
            qx: Float,
            qy: Float,
            qz: Float,
            qw: Float
        ): GazeRay {
            val fx = -2f * (qx * qz + qw * qy)
            val fy = -2f * (qy * qz - qw * qx)
            val fz = -(1f - 2f * (qx * qx + qy * qy))
            val len = sqrt(fx * fx + fy * fy + fz * fz).coerceAtLeast(1e-5f)
            return GazeRay(
                originX = posX,
                originY = posY,
                originZ = posZ,
                dirX = fx / len,
                dirY = fy / len,
                dirZ = fz / len
            )
        }
    }

    val estimatedYawDeg: Float
        get() = atan2(dirX, -dirZ) * (180f / PI.toFloat())
}

data class GazeTargetMatch(
    val agentId: String,
    val agentName: String,
    val angularOffsetDeg: Float,
    val confirmationId: String?
) {
    val isWaitingConfirmation get() = confirmationId != null
}

/** A decision belongs to the request visible on the button, never a replacement request. */
fun AgentSession.actionableId(): String? =
    pendingConfirmation?.id?.takeIf { status == AgentStatus.WAITING_CONFIRMATION }

data class ResolvedSpatialGesture(
    val agentId: String,
    val confirmationId: String,
    val decision: ConfirmationDecision,
    val source: DecisionSource
)

class GazeGestureArbiter(
    private val gazeConeDeg: Float = 17.5f,
    private val pinchThreshold: Float = 0.80f,
    private val pinchReleaseThreshold: Float = 0.45f,
    private val rotateRejectDeg: Float = 18.0f,
    private val cooldownMs: Long = 700L
) {
    private var rightPinchLatched = false
    private var leftPinchLatched = false
    private var lastDecisionAtMs = 0L

    fun findGazedAgent(ray: GazeRay, agents: List<AgentSession>): GazeTargetMatch? {
        val rLen = sqrt(ray.dirX * ray.dirX + ray.dirY * ray.dirY + ray.dirZ * ray.dirZ)
            .coerceAtLeast(1e-5f)
        val rx = ray.dirX / rLen
        val ry = ray.dirY / rLen
        val rz = ray.dirZ / rLen

        var bestMatch: GazeTargetMatch? = null
        for (agent in agents) {
            val vx = agent.spatialSlot.xMeters - ray.originX
            val vy = agent.spatialSlot.yMeters - ray.originY
            val vz = agent.spatialSlot.zMeters - ray.originZ
            val vLen = sqrt(vx * vx + vy * vy + vz * vz).coerceAtLeast(1e-5f)
            val dot = ((rx * vx + ry * vy + rz * vz) / vLen).coerceIn(-1f, 1f)
            val angleDeg = acos(dot) * (180f / PI.toFloat())
            if (angleDeg <= gazeConeDeg) {
                if (bestMatch == null || angleDeg < bestMatch.angularOffsetDeg) {
                    bestMatch = GazeTargetMatch(
                        agentId = agent.id,
                        agentName = agent.name,
                        angularOffsetDeg = angleDeg,
                        confirmationId = agent.actionableId()
                    )
                }
            }
        }
        return bestMatch
    }

    fun evaluateHandFrame(
        gazedAgent: AgentSession?,
        rightPinchStrength: Float,
        leftPinchStrength: Float,
        nowMs: Long
    ): ResolvedSpatialGesture? {
        if (rightPinchStrength <= pinchReleaseThreshold) {
            rightPinchLatched = false
        }
        if (leftPinchStrength <= pinchReleaseThreshold) {
            leftPinchLatched = false
        }

        // A pinch that started on a non-actionable target (including a movable
        // volume) cannot approve the next target when the person turns or closes it.
        if (gazedAgent?.actionableId() == null) {
            if (rightPinchStrength >= pinchThreshold) rightPinchLatched = true
            if (leftPinchStrength >= pinchThreshold) leftPinchLatched = true
            return null
        }
        val pending = gazedAgent.pendingConfirmation ?: return null
        if (nowMs - lastDecisionAtMs < cooldownMs) return null

        if (!rightPinchLatched && rightPinchStrength >= pinchThreshold) {
            rightPinchLatched = true
            lastDecisionAtMs = nowMs
            return ResolvedSpatialGesture(
                agentId = gazedAgent.id,
                confirmationId = pending.id,
                decision = ConfirmationDecision.APPROVE,
                source = DecisionSource.GAZE_PINCH
            )
        }

        if (!leftPinchLatched && leftPinchStrength >= pinchThreshold) {
            leftPinchLatched = true
            lastDecisionAtMs = nowMs
            return ResolvedSpatialGesture(
                agentId = gazedAgent.id,
                confirmationId = pending.id,
                decision = ConfirmationDecision.REJECT,
                source = DecisionSource.LEFT_PINCH_REJECT
            )
        }

        return null
    }

    fun evaluateSpatialRotation(
        targetAgent: AgentSession?,
        rotationDegrees: Float,
        nowMs: Long
    ): ResolvedSpatialGesture? {
        val pending = targetAgent?.pendingConfirmation ?: return null
        if (targetAgent.status != AgentStatus.WAITING_CONFIRMATION) return null
        if (nowMs - lastDecisionAtMs < cooldownMs) return null
        if (kotlin.math.abs(rotationDegrees) >= rotateRejectDeg) {
            lastDecisionAtMs = nowMs
            return ResolvedSpatialGesture(
                agentId = targetAgent.id,
                confirmationId = pending.id,
                decision = ConfirmationDecision.REJECT,
                source = DecisionSource.SPATIAL_ROTATE
            )
        }
        return null
    }
}

/**
 * A single tap on an orb is the easiest input to trigger by accident (a glance plus a stray pinch). It approves low and
 * medium risk confirmations directly; a high-risk one only gets focus and must be approved with a deliberate action
 * (the confirm button, a voice command, or a right-hand pinch while looking at it).
 */
fun orbTapMayApprove(risk: RiskLevel): Boolean = risk != RiskLevel.HIGH
