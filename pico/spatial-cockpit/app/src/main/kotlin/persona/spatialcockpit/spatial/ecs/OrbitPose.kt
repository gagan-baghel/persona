package persona.spatialcockpit.spatial.ecs

import persona.spatialcockpit.domain.model.AgentStatus
import kotlin.math.PI
import kotlin.math.cos
import kotlin.math.sin

internal data class OrbitPose(
    val pitch: Float,
    val roll: Float,
    val orbitScale: Float = 1f,
    val coreScale: Float = 1f
)

private val resting = OrbitPose(12f, 0f, 0.92f)
private val working = OrbitPose(32f, -24f)
private val waiting = OrbitPose(44f, 16f)
private val failed = OrbitPose(12f, 58f)

/** Motion never changes the target centre. Static tilt still encodes state without colour or animation. */
internal fun orbitPose(status: AgentStatus, seconds: Float, animate: Boolean): OrbitPose = when (status) {
    AgentStatus.COMPLETED -> resting
    AgentStatus.FAILED -> failed
    AgentStatus.RUNNING -> if (!animate) working else working.copy(
        pitch = working.pitch + 10f * sin(seconds * 0.9f),
        roll = working.roll + 16f * sin(seconds * 0.65f)
    )
    AgentStatus.WAITING_CONFIRMATION -> if (!animate) waiting else {
        val breath = 0.5f - 0.5f * cos(seconds * PI.toFloat())
        waiting.copy(orbitScale = 1f + 0.14f * breath, coreScale = 1f + 0.04f * breath)
    }
}
