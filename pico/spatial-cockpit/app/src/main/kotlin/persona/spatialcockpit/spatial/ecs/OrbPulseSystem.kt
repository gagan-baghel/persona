package persona.spatialcockpit.spatial.ecs

import persona.spatialcockpit.domain.model.AgentStatus
import com.pico.spatial.core.ecs.Component
import com.pico.spatial.core.ecs.EntityQueryCondition
import com.pico.spatial.core.ecs.SceneUpdateContext
import com.pico.spatial.core.ecs.System
import com.pico.spatial.core.ecs.TransformComponent
import com.pico.spatial.core.math.EulerAngles
import com.pico.spatial.core.math.Vector3

class AgentOrbBehaviorComponent(
    var agentId: String = "",
    var statusOrdinal: Int = AgentStatus.RUNNING.ordinal,
    var isHaloRing: Boolean = false,
    var isGazeFocused: Boolean = false,
    var phaseOffset: Float = 0f
) : Component() {
    var elapsedSec: Float = 0f

    override fun clone(): AgentOrbBehaviorComponent {
        val copy = AgentOrbBehaviorComponent(
            agentId = agentId,
            statusOrdinal = statusOrdinal,
            isHaloRing = isHaloRing,
            isGazeFocused = isGazeFocused,
            phaseOffset = phaseOffset
        )
        copy.elapsedSec = elapsedSec
        return copy
    }
}

class OrbPulseSystem : System() {
    override fun update(context: SceneUpdateContext) {
        val dt = context.deltaTime
        val query = EntityQueryCondition.hasComponent(AgentOrbBehaviorComponent::class.java)
            .and(EntityQueryCondition.hasComponent(TransformComponent::class.java))

        val animate = android.animation.ValueAnimator.areAnimatorsEnabled()
        context.scene.queryEntity(query).forEach { entity ->
            val orb = entity.components[AgentOrbBehaviorComponent::class.java] ?: return@forEach
            val transform = entity.components[TransformComponent::class.java] ?: return@forEach
            if (animate) orb.elapsedSec += dt
            val status = AgentStatus.entries[orb.statusOrdinal]
            val pose = orbitPose(status, orb.elapsedSec + orb.phaseOffset, animate)
            val focus = if (orb.isGazeFocused) 1.05f else 1f
            if (orb.isHaloRing) {
                transform.eulerAngles = EulerAngles(pose.pitch, 0f, pose.roll)
                transform.scaleVector = Vector3(focus * pose.orbitScale)
            } else {
                transform.scaleVector = Vector3(focus * pose.coreScale)
            }
        }
    }
}
