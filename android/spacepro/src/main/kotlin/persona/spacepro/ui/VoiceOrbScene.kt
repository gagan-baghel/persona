package persona.spacepro.ui

import androidx.annotation.MainThread
import com.pico.spatial.core.ecs.Entity
import com.pico.spatial.core.ecs.ModelEntity
import com.pico.spatial.core.ecs.OpacityControllerComponent
import com.pico.spatial.core.ecs.PointLightComponent
import com.pico.spatial.core.ecs.TransformComponent
import com.pico.spatial.core.ecs.animation.AnimationBindTarget
import com.pico.spatial.core.ecs.animation.AnimationPlaybackController
import com.pico.spatial.core.ecs.animation.EaseType
import com.pico.spatial.core.ecs.animation.MaterialTarget
import com.pico.spatial.core.ecs.animation.RepeatMode
import com.pico.spatial.core.ecs.animation.SpatialAnimation
import com.pico.spatial.core.ecs.animation.TweenAnimation
import com.pico.spatial.core.ecs.resource.AnimationResource
import com.pico.spatial.core.ecs.resource.BlendingMode
import com.pico.spatial.core.ecs.resource.MaterialCullingMode
import com.pico.spatial.core.ecs.resource.MeshResource
import com.pico.spatial.core.ecs.resource.PhysicallyBasedMaterial
import com.pico.spatial.core.ecs.resource.PrimitiveSphereTopology
import com.pico.spatial.core.ecs.resource.ResourceLoadingException
import com.pico.spatial.core.ecs.resource.SphereOption
import com.pico.spatial.core.ecs.resource.UnlitMaterial
import com.pico.spatial.core.math.Color4
import com.pico.spatial.core.math.EulerAngles
import com.pico.spatial.core.math.Quat
import com.pico.spatial.core.math.Vector3
import persona.spacepro.voice.OrbColor
import persona.spacepro.voice.OrbPart
import persona.spacepro.voice.OrbRepeat
import persona.spacepro.voice.OrbTargetKind
import persona.spacepro.voice.OrbTrack
import persona.spacepro.voice.OrbTween
import persona.spacepro.voice.OrbVisual
import persona.spacepro.voice.VoiceOrbVisuals

/**
 * Engine side of the volumetric voice orb: a root entity holding an unlit core sphere, a translucent PBR shell and a
 * point light, driven by [OrbVisual]s from `VoiceOrbVisuals`. Every call touches PICO ECS objects, which check that
 * they run on the main thread, so only call it from `SpatialView`'s `initial` / `update` lambdas or `onDispose`.
 * The engine binding classes come from PICO OS at runtime, so this class runs on the headset only; the look itself
 * is pinned by the JVM tests of `VoiceOrbVisuals`.
 */
class VoiceOrbScene {
    private var root: Entity? = null
    private var core: ModelEntity? = null
    private var shell: ModelEntity? = null
    private var coreMesh: MeshResource? = null
    private var shellMesh: MeshResource? = null
    private var coreMaterial: UnlitMaterial? = null
    private var shellMaterial: PhysicallyBasedMaterial? = null
    private var light: Entity? = null
    private var lightComponent: PointLightComponent? = null
    private var opacityComponent: OpacityControllerComponent? = null
    private val resources = mutableListOf<AnimationResource>()
    private val controllers = mutableListOf<AnimationPlaybackController>()
    private var applied: OrbVisual? = null

    /**
     * Builds root -> {core, shell, light} and applies [initial]. Throws [ResourceLoadingException] when the engine
     * refuses a mesh or material; whatever was built by then is released first.
     */
    @MainThread
    @Throws(ResourceLoadingException::class)
    fun create(initial: OrbVisual): Entity {
        try {
            val coreMesh = MeshResource.createSphere(sphere(initial.coreRadiusMeters)).also { coreMesh = it }
            val shellMesh = MeshResource.createSphere(sphere(initial.shellRadiusMeters)).also { shellMesh = it }
            val coreMaterial = UnlitMaterial.create(BlendingMode.TRANSPARENT).also { coreMaterial = it }
            coreMaterial.setApplyToneMapping(false)
            val shellMaterial = PhysicallyBasedMaterial.create(BlendingMode.TRANSPARENT).also { shellMaterial = it }
            shellMaterial.setRoughness(SHELL_ROUGHNESS)
            shellMaterial.setMetallic(0f)
            shellMaterial.setCullingMode(MaterialCullingMode.BACK)
            shellMaterial.setDepthWrite(false)

            val core = ModelEntity(coreMesh, coreMaterial).also { core = it }
            val shell = ModelEntity(shellMesh, shellMaterial).also { shell = it }
            val lightComponent = PointLightComponent(
                initial.lightColor.toColor4(),
                initial.lightIntensity,
                LIGHT_RADIUS_M,
            ).also { lightComponent = it }
            val light = Entity().also { light = it }
            // Outside the back-culled shell, or the light reaches none of its drawn faces.
            val lightOffset = VoiceOrbVisuals.lightOffsetMeters(initial.shellRadiusMeters)
            light.components.set(TransformComponent(Vector3(0f, lightOffset, lightOffset), Quat.identity(), unit()))
            light.components.set(lightComponent)

            val opacity = OpacityControllerComponent(initial.rootOpacity).also { opacityComponent = it }
            val root = Entity().also { root = it }
            root.components.set(TransformComponent(Vector3(0f, 0f, 0f), Quat.identity(), unit()))
            root.components.set(opacity)
            val _ = root.addChild(core)
            val _ = root.addChild(shell)
            val _ = root.addChild(light)

            apply(initial)
            return root
        } catch (e: ResourceLoadingException) {
            close()
            throw e
        }
    }

    /** Idempotent: a no-op for the visual already shown, otherwise updates colours and replaces the tweens. */
    @MainThread
    fun apply(visual: OrbVisual) {
        val root = root ?: return
        if (visual == applied) return
        // Stopping a tween leaves its last value in place: stop first, then set every base value the tweens touch
        // (the root's scale and rotation, the shell's colours), so equal visuals look the same whatever came before.
        stopTweens()
        root.components.set(TransformComponent(Vector3(0f, 0f, 0f), Quat.identity(), unit()))
        coreMaterial?.setBaseColor(visual.coreColor.toColor4())
        shellMaterial?.let {
            it.setBaseColor(visual.shellColor.toColor4())
            it.setEmissiveColor(visual.shellEmissive.toColor4())
            it.setOpacity(visual.shellOpacity)
        }
        opacityComponent?.let {
            it.opacity = visual.rootOpacity
            root.components.set(it)
        }
        lightComponent?.let { component ->
            component.color = visual.lightColor.toColor4()
            component.intensity = visual.lightIntensity
            light?.components?.set(component)
        }

        try {
            // One play per entity: transform tracks drive the root; material tweens must play on the entity that
            // owns the material. A second playAnimation on an entity would replace the first, so tracks are grouped.
            for ((part, tracks) in VoiceOrbVisuals.tracksByPart(visual)) {
                val target = when (part) {
                    OrbPart.Root -> root
                    OrbPart.Shell -> shell ?: continue
                }
                play(target, tracks.map { it.toAnimation() })
            }
        } catch (e: ResourceLoadingException) {
            // The engine refused an animation: keep the orb static in the right colours rather than failing.
            stopTweens()
        }
        applied = visual
    }

    /** Smoothly modulates point-light glow from live mic RMS without restarting GPU tweens. */
    @MainThread
    fun updateAudioLevel(rms: Float) {
        val visual = applied ?: return
        val clamped = rms.coerceIn(0f, 1f)
        lightComponent?.let { component ->
            component.intensity = visual.lightIntensity + clamped * 1.15f
            light?.components?.set(component)
        }
    }

    /** Stops every tween, destroys the entities and releases meshes and materials. Safe to call more than once. */
    @MainThread
    fun close() {
        stopTweens()
        root?.let { entity ->
            quietly { val _ = entity.removeFromParent() }
            quietly { val _ = entity.destroy(true) }
        }
        listOf(shellMaterial, coreMaterial, shellMesh, coreMesh).forEach { resource -> resource?.let { quietly { it.close() } } }
        root = null
        core = null
        shell = null
        light = null
        lightComponent = null
        opacityComponent = null
        shellMaterial = null
        coreMaterial = null
        shellMesh = null
        coreMesh = null
        applied = null
    }

    private fun play(target: Entity, animations: List<TweenAnimation>) {
        if (animations.isEmpty()) return
        val parts = animations.map { animation -> AnimationResource.generate(animation).also { val _ = resources.add(it) } }
        val resource = parts.singleOrNull() ?: AnimationResource.group(parts).also { val _ = resources.add(it) }
        val _ = controllers.add(target.playAnimation(resource))
    }

    private fun stopTweens() {
        root?.let { quietly { it.stopAllAnimations() } }
        shell?.let { quietly { it.stopAllAnimations() } }
        controllers.forEach { quietly { it.close() } }
        controllers.clear()
        resources.forEach { quietly { it.close() } }
        resources.clear()
    }

    private companion object {
        const val SHELL_ROUGHNESS = 0.15f
        const val LIGHT_RADIUS_M = 0.6f
        const val FULL_TURN_RADIANS = (2.0 * Math.PI).toFloat()
        const val DEGREES_PER_TURN = 360f

        fun sphere(radius: Float): SphereOption =
            SphereOption(radius).setTopology(PrimitiveSphereTopology.ICOSAHEDRON)

        fun unit() = Vector3(1f, 1f, 1f)

        fun OrbColor.toColor4() = Color4(r, g, b, a)

        fun uniform(scale: Float) = Vector3(scale, scale, scale)

        fun OrbTween.repeatMode(): RepeatMode = when (repeat) {
            OrbRepeat.None -> RepeatMode.NONE
            OrbRepeat.Restart -> RepeatMode.RESTART
            OrbRepeat.Reverse -> RepeatMode.REVERSE
        }

        fun OrbTween.count(): Int = when {
            repeat == OrbRepeat.None -> 0
            repeatCount == OrbTween.INFINITE -> SpatialAnimation.INFINITE
            else -> repeatCount
        }

        fun OrbTrack.toAnimation(): TweenAnimation = when (this) {
            is OrbTrack.Tween -> tween.toTween()
            is OrbTrack.Spin -> spin(degreesPerSecond)
        }

        fun OrbTween.ease(): EaseType = if (easeInOut) EaseType.EASE_INOUT else EaseType.LINEAR

        fun OrbTween.toTween(): TweenAnimation = when (kind) {
            OrbTargetKind.Scale -> TweenAnimation.createTweenAnimation(
                name = "orb_scale",
                bindTarget = AnimationBindTarget.bindScale(),
                from = uniform(fromScalar ?: 1f),
                to = uniform(toScalar ?: 1f),
                duration = durationSeconds,
                repeatMode = repeatMode(),
                repeatCount = count(),
                easeType = ease(),
            )
            OrbTargetKind.EmissiveColor -> TweenAnimation.createTweenAnimation(
                name = "orb_emissive",
                bindTarget = AnimationBindTarget.bindMaterial(0, MaterialTarget.EMISSIVE),
                from = (fromColor ?: OrbColor.Black).toColor4(),
                to = (toColor ?: OrbColor.Black).toColor4(),
                duration = durationSeconds,
                repeatMode = repeatMode(),
                repeatCount = count(),
                easeType = ease(),
            )
            OrbTargetKind.Opacity -> TweenAnimation.createTweenAnimation(
                name = "orb_opacity",
                bindTarget = AnimationBindTarget.bindMaterial(0, MaterialTarget.OPACITY),
                from = fromScalar ?: 1f,
                to = toScalar ?: 1f,
                duration = durationSeconds,
                repeatMode = repeatMode(),
                repeatCount = count(),
                easeType = ease(),
            )
        }

        /**
         * One full turn about the vertical axis per cycle. The EulerAngles overload (radians) is used rather than
         * Quat so the tween interpolates the angle instead of taking the shortest rotation, which would be none.
         */
        fun spin(degreesPerSecond: Float): TweenAnimation = TweenAnimation.createTweenAnimation(
            name = "orb_spin",
            bindTarget = AnimationBindTarget.bindEulerAngles(),
            from = EulerAngles(0f, 0f, 0f),
            to = EulerAngles(0f, FULL_TURN_RADIANS, 0f),
            duration = DEGREES_PER_TURN / degreesPerSecond,
            repeatMode = RepeatMode.RESTART,
            repeatCount = SpatialAnimation.INFINITE,
            easeType = EaseType.LINEAR,
        )

        /** Engine teardown can find entities the window already released; that must not crash the dispose path. */
        inline fun quietly(block: () -> Unit) {
            try {
                block()
            } catch (e: IllegalStateException) {
                // Already released by the engine.
            } catch (e: IllegalArgumentException) {
                // Invalid handle after the window closed.
            }
        }
    }
}
