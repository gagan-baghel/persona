package persona.spatialcockpit.spatial.ecs

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.runtime.key
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.foundation.layout.widthIn
import kotlinx.coroutines.delay
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.CustomAccessibilityAction
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import persona.spatialcockpit.R
import persona.spatialcockpit.domain.interaction.actionableId
import persona.spatialcockpit.domain.model.AgentSession
import persona.spatialcockpit.domain.model.AgentStatus
import persona.spatialcockpit.domain.model.ConfirmationDecision
import persona.spatialcockpit.ui.components.SpatialPalette
import persona.spatialcockpit.ui.components.StatusOrbDot
import persona.spatialcockpit.ui.components.resolve
import persona.spatialcockpit.ui.viewmodel.CockpitCoordinator
import com.pico.spatial.core.ecs.CollisionComponent
import com.pico.spatial.core.ecs.AnchorComponent
import com.pico.spatial.core.ecs.Entity
import com.pico.spatial.core.ecs.anchor.AnchorTarget
import com.pico.spatial.core.ecs.InteractableComponent
import com.pico.spatial.core.ecs.ModelEntity
import com.pico.spatial.core.ecs.PointLightComponent
import com.pico.spatial.core.ecs.TransformComponent
import com.pico.spatial.core.ecs.resource.BlendingMode
import com.pico.spatial.core.ecs.resource.MeshResource
import com.pico.spatial.core.ecs.resource.PhysicallyBasedMaterial
import com.pico.spatial.core.ecs.resource.PhysicsMaterialResource
import com.pico.spatial.core.ecs.resource.ShapeResource
import com.pico.spatial.core.ecs.resource.UnlitMaterial
import com.pico.spatial.core.math.Color4
import com.pico.spatial.core.math.EulerAngles
import com.pico.spatial.core.math.Vector3
import com.pico.spatial.ui.design.Text
import com.pico.spatial.ui.foundation.content.SpatialView
import com.pico.spatial.ui.foundation.content.setAccessibilityActions
import com.pico.spatial.ui.foundation.dsl.registerSystem
import com.pico.spatial.ui.foundation.dsl.unregisterSystem
import com.pico.spatial.ui.foundation.geometry.RotationAxis3D
import com.pico.spatial.ui.foundation.gesture.detectSpatialRotateGesture
import com.pico.spatial.ui.foundation.gesture.detectSpatialTapGesture

private class OrbNodeBundle(
    val marker: ModelEntity,
    val limbEntity: ModelEntity,
    val orbEntity: ModelEntity,
    val haloEntity: ModelEntity,
    val tagEntity: Entity?,
    val coreMaterial: PhysicallyBasedMaterial,
    val haloMaterial: UnlitMaterial,
    val sphereMesh: MeshResource,
    val torusMesh: MeshResource,
    val collisionShape: ShapeResource,
    val physicsMaterial: PhysicsMaterialResource
) {
    var accessibilityLabel: String? = null
    var requestId: String? = null

    fun destroy() {
        runCatching { if (marker.valid) marker.destroy() }
        runCatching { if (limbEntity.valid) limbEntity.destroy() }
        runCatching { orbEntity.removeFromParent() }
        runCatching { haloEntity.removeFromParent() }
        runCatching { tagEntity?.removeFromParent() }
        runCatching { if (orbEntity.valid) orbEntity.destroy() }
        runCatching { if (haloEntity.valid) haloEntity.destroy() }
        runCatching { collisionShape.close() }
        runCatching { physicsMaterial.close() }
        runCatching { coreMaterial.close() }
        runCatching { haloMaterial.close() }
        runCatching { sphereMesh.close() }
        runCatching { torusMesh.close() }
    }
}

private object OrbPulseSystemRegistry {
    private var count = 0

    fun acquire(registerBlock: () -> Unit) {
        if (count == 0) registerBlock()
        count += 1
    }

    fun release(unregisterBlock: () -> Unit) {
        if (count <= 0) return
        count -= 1
        if (count == 0) unregisterBlock()
    }
}

@Composable
fun AgentOrbConstellationView(
    isFullStage: Boolean,
    coordinator: CockpitCoordinator,
    focusedId: String?,
    onOrbTap: (String) -> Unit,
    modifier: Modifier = Modifier,
    /** False just before the container closes, so its attachment windows are detached first. */
    showAttachments: Boolean = true,
    /** Controls shown in the scene below the orbs; the MR stage has no window, so they travel with the constellation. */
    stagePanel: (@Composable () -> Unit)? = null
) {
    val agents by coordinator.agentsFlow.collectAsState()
    // The SDK's initial block owns suspending audio setup and attachment registration.
    // Replace that whole scope only for structural changes, never on progress or gaze frames.
    key(isFullStage, agents.associate { it.id to it.spatialSlot }) {
        OrbScene(agents, isFullStage, coordinator, focusedId, onOrbTap, modifier, showAttachments, stagePanel)
    }
}

@Composable
private fun OrbScene(
    agents: List<AgentSession>,
    isFullStage: Boolean,
    coordinator: CockpitCoordinator,
    focusedId: String?,
    onOrbTap: (String) -> Unit,
    modifier: Modifier,
    showAttachments: Boolean,
    stagePanel: (@Composable () -> Unit)?
) {
    val context = LocalContext.current
    var expandedId by remember { mutableStateOf<String?>(null) }
    LaunchedEffect(focusedId) {
        expandedId = null
        if (focusedId != null) {
            if (isFullStage) delay(300)
            expandedId = focusedId
        }
    }
    val rootEntity = remember { Entity() }
    val orbRadius = if (isFullStage) 0.072f else 0.043f
    val ambientEntity = remember { Entity() }
    val nodeMap = remember { mutableMapOf<String, OrbNodeBundle>() }
    val entityToAgentId = remember { mutableMapOf<Entity, String>() }

    // Accessibility text is resolved here: the scene-building lambda below is not composable.
    val orbA11yLabels = agents.associate { agent ->
        agent.id to stringResource(
            R.string.ui_orb_a11y,
            agent.name,
            agent.spatialSlot.direction.resolve(),
            agent.status.label.resolve()
        )
    }
    val approveActionLabel = stringResource(if (isFullStage) R.string.ui_orb_action_approve else R.string.ui_orb_select)
    val rejectActionLabel = stringResource(R.string.ui_orb_action_reject)

    // The volume and the MR stage can be open together; each releases only the sounds it bound.
    val audioOwner = if (isFullStage) "mr_stage" else "orb_volume"

    DisposableEffect(Unit) {
        OrbPulseSystemRegistry.acquire { registerSystem<OrbPulseSystem>() }
        onDispose {
            coordinator.audioEngine.unbindOwner(audioOwner)
            nodeMap.values.forEach { it.destroy() }
            nodeMap.clear()
            entityToAgentId.clear()
            runCatching { if (ambientEntity.valid) ambientEntity.destroy() }
            runCatching { if (rootEntity.valid) rootEntity.destroy() }
            OrbPulseSystemRegistry.release { unregisterSystem<OrbPulseSystem>() }
        }
    }

    SpatialView(
        modifier = modifier
            .pointerInput(Unit) {
                detectSpatialTapGesture(
                    context = context,
                    targetedToEntity = null,
                    onTap = { tapValue ->
                        val hitAgentId = entityToAgentId[tapValue.targetEntity]
                        if (hitAgentId != null) {
                            onOrbTap(hitAgentId)
                        }
                    }
                )
            }
            .pointerInput(Unit) {
                detectSpatialRotateGesture(
                    context = context,
                    targetedToEntity = null,
                    constraintsRotationAxis = RotationAxis3D(0f, 0f, 1f),
                    onRotateStart = {},
                    onRotateEnd = {},
                    onRotateCancel = {},
                    onRotate = { rotateValue ->
                        val hitAgentId = entityToAgentId[rotateValue.targetEntity]
                        if (hitAgentId != null) {
                            coordinator.onSpatialOrbRotated(
                                agentId = hitAgentId,
                                rotationDeg = rotateValue.rotation.degree
                            )
                        }
                    }
                )
            },
        initial = { content, attachments ->
            if (isFullStage) {
                // Stage coordinates start on the floor, but the slots are around the head ("above eye level"):
                // pin the constellation to where the head is when the stage opens, so the orbs surround the person.
                rootEntity.components.set(
                    AnchorComponent(AnchorTarget.createCameraTarget(), AnchorComponent.TrackingMode.ONCE)
                )
            }
            content.addEntity(rootEntity)
            attachments.entity(STAGE_PANEL_ID)?.apply {
                components[TransformComponent::class.java]?.position = Vector3(0f, STAGE_PANEL_Y, STAGE_PANEL_Z)
                rootEntity.addChild(this)
            }
            rootEntity.addChild(ambientEntity)
            coordinator.audioEngine.bindAmbientEntity(audioOwner, ambientEntity)

            val distanceScale = if (isFullStage) 1.0f else 0.35f
            // PICO expects outer and inner radii, not a centreline radius and tube thickness.
            val outerRadius = orbRadius * 1.42f
            val bandWidth = orbRadius * 0.072f

            agents.forEachIndexed { idx, agent ->
                val posX = agent.spatialSlot.xMeters * distanceScale
                val posY = if (isFullStage) agent.spatialSlot.yMeters else (0.047f)
                val posZ = if (isFullStage) agent.spatialSlot.zMeters else (agent.spatialSlot.zMeters * 0.22f + 0.26f)

                val statusColor = SpatialPalette.statusColor4(agent.status)
                val sphereMesh = MeshResource.createSphere(orbRadius)
                val coreMat = PhysicallyBasedMaterial.create(BlendingMode.OPAQUE).apply {
                    setBaseColor(statusColor)
                    setEmissiveColor(statusColor.times(0.10f))
                    setRoughness(0.18f)
                    setMetallic(0.36f)
                }
                val orbEntity = ModelEntity(sphereMesh, coreMat)
                orbEntity.components[TransformComponent::class.java]?.apply {
                    position = Vector3(posX, posY, posZ)
                }
                orbEntity.components.set(
                    AgentOrbBehaviorComponent(
                        agentId = agent.id,
                        statusOrdinal = agent.status.ordinal,
                        isHaloRing = false,
                        isGazeFocused = focusedId == agent.id,
                        phaseOffset = idx * 0.9f
                    )
                )
                orbEntity.components.set(
                    PointLightComponent(
                        statusColor,
                        if (agent.status == AgentStatus.WAITING_CONFIRMATION) 12f else 4f,
                        0.24f
                    )
                )

                val collider = ShapeResource.createSphere(orbRadius * 1.45f)
                val physMat = PhysicsMaterialResource()
                orbEntity.components.set(InteractableComponent())
                orbEntity.components.set(
                    CollisionComponent(
                        collisionShape = listOf(collider),
                        physicsMaterial = physMat
                    )
                )

                val torusMesh = MeshResource.createTorus(outerRadius, outerRadius - bandWidth)
                val haloMat = UnlitMaterial.create(BlendingMode.OPAQUE).apply {
                    setBaseColor(statusColor)
                }
                // A bright, almost face-on limb around the jewel. Share the orbit's
                // geometry and material instead of using translucent shells and overdraw.
                val limb = ModelEntity(torusMesh, haloMat)
                limb.components[TransformComponent::class.java]?.apply {
                    position = Vector3(posX, posY, posZ)
                    eulerAngles = EulerAngles(74f, if (isFullStage) -agent.spatialSlot.azimuthDeg else 0f, 0f)
                    scaleVector = Vector3(0.81f)
                }
                rootEntity.addChild(limb)
                val haloEntity = ModelEntity(torusMesh, haloMat)
                haloEntity.components[TransformComponent::class.java]?.apply {
                    position = Vector3(posX, posY, posZ)
                }
                haloEntity.components.set(
                    AgentOrbBehaviorComponent(
                        agentId = agent.id,
                        statusOrdinal = agent.status.ordinal,
                        isHaloRing = true,
                        isGazeFocused = focusedId == agent.id,
                        phaseOffset = idx * 0.9f
                    )
                )

                // A bead on the orbit shows progress. It follows the tilted orbit
                // without a second animation system or a new mesh.
                val marker = ModelEntity(sphereMesh, haloMat)
                marker.components[TransformComponent::class.java]?.scaleVector = Vector3(0.14f)
                haloEntity.addChild(marker)
                rootEntity.addChild(orbEntity)
                rootEntity.addChild(haloEntity)
                entityToAgentId[orbEntity] = agent.id
                entityToAgentId[haloEntity] = agent.id

                coordinator.audioEngine.bindAgentOrbEntity(audioOwner, agent.id, orbEntity)

                val tagOffset = if (isFullStage) 0.20f else 0.115f
                val tagEntity = attachments.entity("orb_tag_${agent.id}")?.apply {
                    components[TransformComponent::class.java]?.position =
                        Vector3(posX, posY + tagOffset, posZ)
                    rootEntity.addChild(this)
                }

                nodeMap[agent.id] = OrbNodeBundle(
                    marker = marker,
                    limbEntity = limb,
                    orbEntity = orbEntity,
                    haloEntity = haloEntity,
                    tagEntity = tagEntity,
                    coreMaterial = coreMat,
                    haloMaterial = haloMat,
                    sphereMesh = sphereMesh,
                    torusMesh = torusMesh,
                    collisionShape = collider,
                    physicsMaterial = physMat
                )
            }
        },
        update = { content, _ ->
            agents.forEach { agent ->
                val bundle = nodeMap[agent.id] ?: return@forEach
                val label = orbA11yLabels.getValue(agent.id)
                val requestId = agent.actionableId()
                if (bundle.accessibilityLabel != label || bundle.requestId != requestId) {
                    bundle.accessibilityLabel = label
                    bundle.requestId = requestId
                    content.setAccessibilityActions(bundle.orbEntity, label) {
                        onClick(approveActionLabel) {
                            onOrbTap(agent.id)
                            true
                        }
                        customActions = if (requestId == null) emptyList() else listOf(
                            CustomAccessibilityAction(rejectActionLabel) {
                                coordinator.resolveFromPanel(agent.id, requestId, ConfirmationDecision.REJECT)
                                true
                            }
                        )
                    }
                }
                val col = SpatialPalette.statusColor4(agent.status)
                val isGazed = focusedId == agent.id

                val angle = agent.progress.coerceIn(0f, 1f) * (2f * kotlin.math.PI.toFloat())
                val track = orbRadius * 1.384f
                bundle.marker.components[TransformComponent::class.java]?.position =
                    Vector3(track * kotlin.math.cos(angle), 0f, track * kotlin.math.sin(angle))
                bundle.coreMaterial.setBaseColor(col)
                bundle.coreMaterial.setEmissiveColor(
                    col.times(if (agent.status == AgentStatus.WAITING_CONFIRMATION) 0.48f else 0.16f)
                )
                bundle.haloMaterial.setBaseColor(
                    if (isGazed) Color4(0.78f, 0.88f, 1f, 1f) else col
                )
                bundle.orbEntity.components[PointLightComponent::class.java]?.apply {
                    color = col
                    intensity = if (agent.status == AgentStatus.WAITING_CONFIRMATION) 12f else 4f
                }
                bundle.orbEntity.components[AgentOrbBehaviorComponent::class.java]?.apply {
                    statusOrdinal = agent.status.ordinal
                    isGazeFocused = isGazed
                }
                bundle.haloEntity.components[AgentOrbBehaviorComponent::class.java]?.apply {
                    statusOrdinal = agent.status.ordinal
                    isGazeFocused = isGazed
                }
            }
        },
        attachments = {
            if (showAttachments) {
                stagePanel?.let { panel -> AttachmentPanel(id = STAGE_PANEL_ID) { panel() } }
                agents.forEach { agent ->
                    AttachmentPanel(id = "orb_tag_${agent.id}") {
                        OrbFloatingTag(
                            agent = agent,
                            isGazed = focusedId == agent.id,
                            expanded = expandedId == agent.id,
                            isFullStage = isFullStage
                        )
                    }
                }
            }
        }
    )
}

@Composable
private fun OrbFloatingTag(agent: AgentSession, isGazed: Boolean, expanded: Boolean, isFullStage: Boolean) {
    val accent = SpatialPalette.statusColor(agent.status)
    Column(
        horizontalAlignment = Alignment.CenterHorizontally,
        modifier = Modifier
            .widthIn(max = if (isFullStage) 360.dp else 176.dp)
            .clip(RoundedCornerShape(14.dp))
            .background(SpatialPalette.DeepSpaceBg)
            .border(
                if (isGazed) 2.dp else 1.dp,
                if (isGazed) SpatialPalette.GazeHighlight else accent,
                RoundedCornerShape(14.dp)
            )
            .padding(horizontal = 14.dp, vertical = 8.dp)
    ) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            StatusOrbDot(status = agent.status)
            Spacer(Modifier.width(6.dp))
            Text(
                text = agent.name,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                fontSize = if (isFullStage) 26.sp else 22.sp,
                fontWeight = FontWeight.Bold,
                color = SpatialPalette.TextPrimary
            )
        }
        Text(
            text = if (isFullStage) stringResource(
                R.string.ui_joined_pair, agent.spatialSlot.direction.resolve(), agent.status.label.resolve()
            ) else agent.status.label.resolve(),
            maxLines = 1,
            fontSize = if (isFullStage) 21.sp else 18.sp,
            color = accent
        )
        if (expanded) {
            val pending = agent.pendingConfirmation
            Text(
                text = (pending?.title ?: agent.currentStepTitle).resolve(),
                textAlign = TextAlign.Center,
                color = SpatialPalette.TextPrimary,
                fontSize = if (isFullStage) 21.sp else 18.sp,
                maxLines = 2,
                overflow = TextOverflow.Ellipsis
            )
            if (pending != null) {
                Text(
                    text = pending.riskLevel.label.resolve(),
                    color = SpatialPalette.riskColor(pending.riskLevel),
                    fontSize = if (isFullStage) 21.sp else 18.sp,
                    fontWeight = FontWeight.Bold
                )
            }
        }
    }
}

private const val STAGE_PANEL_ID = "stage_panel"

/** Below eye level and a little closer than the orbs (1.35-1.44 m), so it reads as a desk in front of the person. */
private const val STAGE_PANEL_Y = -0.30f
private const val STAGE_PANEL_Z = -0.95f
