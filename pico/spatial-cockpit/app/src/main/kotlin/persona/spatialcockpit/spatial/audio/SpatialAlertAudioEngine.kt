package persona.spatialcockpit.spatial.audio

import android.media.AudioAttributes
import android.media.AudioFormat
import android.media.AudioTrack
import android.util.Log
import persona.spatialcockpit.domain.model.SpatialAlertEvent
import persona.spatialcockpit.domain.model.SpatialAlertType
import com.pico.spatial.core.ecs.AmbientAudioComponent
import com.pico.spatial.core.ecs.Entity
import com.pico.spatial.core.ecs.LoadType
import com.pico.spatial.core.ecs.ObjectAudioComponent
import com.pico.spatial.core.ecs.audio.AudioPlayerController
import com.pico.spatial.core.ecs.audio.Directivity
import com.pico.spatial.core.ecs.audio.DistanceAttenuationMode
import com.pico.spatial.core.ecs.resource.AudioResource
import java.util.concurrent.ConcurrentHashMap
import kotlin.math.PI
import kotlin.math.exp
import kotlin.math.sin
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

class SpatialAlertAudioEngine {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    private val resourceCache = ConcurrentHashMap<String, AudioResource>()
    /**
     * Controllers per 3D view ([owner]: the volume or the MR stage) and Agent. Both views can be open at once, so closing
     * one releases only its own sound sources.
     */
    private val agentAudioControllers =
        ConcurrentHashMap<String, ConcurrentHashMap<String, Map<String, AudioPlayerController>>>()
    private val ambientControllers = ConcurrentHashMap<String, AudioPlayerController>()

    @Volatile
    var isSpatialAudioEnabled: Boolean = true

    @Volatile
    var isAmbientPadEnabled: Boolean = false

    suspend fun preloadAssets() {
        ASSET_PATHS.forEach { (key, path) ->
            if (!resourceCache.containsKey(key)) {
                runCatching {
                    withContext(Dispatchers.IO) {
                        AudioResource.load(name = key, path = path, loadType = LoadType.FROM_ASSETS)
                    }
                }.onSuccess { res ->
                    resourceCache[key] = res
                }.onFailure { e ->
                    Log.w(TAG, "AudioResource preload skipped for $key: ${e.message}")
                }
            }
        }
    }

    suspend fun bindAgentOrbEntity(owner: String, agentId: String, orbEntity: Entity) {
        preloadAssets()
        runCatching {
            orbEntity.components.set(
                ObjectAudioComponent(
                    volume = 1.0f,
                    directivity = Directivity(0.45f, 1.8f),
                    distanceAttenuationMode = DistanceAttenuationMode.INVERSE_SQUARED,
                    reverbVolume = 0.55f
                )
            )
            val controllers = mutableMapOf<String, AudioPlayerController>()
            listOf(CUE_CONFIRM, CUE_APPROVE, CUE_REJECT, CUE_COMPLETE).forEach { cue ->
                resourceCache[cue]?.let { res ->
                    orbEntity.prepareAudio(res).let { ctrl ->
                        controllers[cue] = ctrl
                    }
                }
            }
            val byAgent = agentAudioControllers.getOrPut(owner) { ConcurrentHashMap() }
            byAgent.put(agentId, controllers)?.values?.forEach { release(it) }
        }.onFailure { e ->
            Log.w(TAG, "bindAgentOrbEntity fallback for $agentId: ${e.message}")
        }
    }

    suspend fun bindAmbientEntity(owner: String, ambientEntity: Entity) {
        preloadAssets()
        runCatching {
            ambientEntity.components.set(AmbientAudioComponent(0.35f))
            resourceCache[CUE_AMBIENT]?.let { res ->
                ambientEntity.prepareAudio(res).apply {
                    setLoop(true)
                    setVolume(0.25f)
                    if (isAmbientPadEnabled && isSpatialAudioEnabled) {
                        play()
                    }
                }.let { controller -> ambientControllers.put(owner, controller)?.let { release(it) } }
            }
        }
    }

    fun setAmbientEnabled(enabled: Boolean) {
        isAmbientPadEnabled = enabled
        ambientControllers.values.forEach { controller ->
            runCatching {
                if (enabled && isSpatialAudioEnabled) {
                    controller.setLoop(true)
                    controller.setVolume(0.25f)
                    controller.play()
                } else {
                    controller.stop()
                }
            }
        }
    }

    fun playAlertForEvent(event: SpatialAlertEvent) {
        if (!isSpatialAudioEnabled) return
        val cueKey = when (event.alertType) {
            SpatialAlertType.CONFIRMATION_REQUIRED -> CUE_CONFIRM
            SpatialAlertType.APPROVED -> CUE_APPROVE
            SpatialAlertType.REJECTED -> CUE_REJECT
            SpatialAlertType.TASK_COMPLETED -> CUE_COMPLETE
            SpatialAlertType.TASK_FAILED -> CUE_REJECT
        }

        val entityController = agentAudioControllers.values.firstNotNullOfOrNull { it[event.agentId]?.get(cueKey) }
        if (entityController != null) {
            val playedOn3dEntity = runCatching {
                entityController.setLoop(false)
                entityController.setVolume(1.0f)
                entityController.play()
                true
            }.getOrDefault(false)
            if (playedOn3dEntity) return
        }

        scope.launch {
            playDirectionalStereoFallback(event.alertType, event.spatialSlot.azimuthDeg)
        }
    }

    /** Releases the sound sources one 3D view bound; the other view keeps its own. */
    fun unbindOwner(owner: String) {
        agentAudioControllers.remove(owner)?.values?.forEach { cues -> cues.values.forEach { release(it) } }
        ambientControllers.remove(owner)?.let { release(it) }
    }

    private fun release(controller: AudioPlayerController) {
        runCatching {
            controller.stop()
            controller.close()
        }
    }

    private fun playDirectionalStereoFallback(type: SpatialAlertType, azimuthDeg: Float) {
        runCatching {
            val sampleRate = 24000
            val durationSec = 0.42f
            val frameCount = (sampleRate * durationSec).toInt()
            val pcm = ShortArray(frameCount * 2)
            val pan = (sin(azimuthDeg * (PI / 180.0))).coerceIn(-0.95, 0.95)
            val leftGain = ((1.0 - pan) * 0.5).coerceIn(0.08, 1.0)
            val rightGain = ((1.0 + pan) * 0.5).coerceIn(0.08, 1.0)

            val (f1, f2) = when (type) {
                SpatialAlertType.CONFIRMATION_REQUIRED -> 880.0 to 1318.5
                SpatialAlertType.APPROVED -> 587.3 to 880.0
                SpatialAlertType.REJECTED, SpatialAlertType.TASK_FAILED -> 349.2 to 261.6
                SpatialAlertType.TASK_COMPLETED -> 784.0 to 1046.5
            }

            for (i in 0 until frameCount) {
                val t = i.toDouble() / sampleRate
                val freq = if (t < 0.18) f1 else f2
                val localT = if (t < 0.18) t else (t - 0.18)
                val env = exp(-localT * 9.5) * (localT / 0.008).coerceAtMost(1.0)
                val mono = sin(2.0 * PI * freq * localT) * env * 0.65
                pcm[i * 2] = (mono * leftGain * 32767.0).toInt().coerceIn(-32767, 32767).toShort()
                pcm[i * 2 + 1] = (mono * rightGain * 32767.0).toInt().coerceIn(-32767, 32767).toShort()
            }

            val track = AudioTrack.Builder()
                .setAudioAttributes(
                    AudioAttributes.Builder()
                        .setUsage(AudioAttributes.USAGE_ASSISTANCE_SONIFICATION)
                        .setContentType(AudioAttributes.CONTENT_TYPE_SONIFICATION)
                        .build()
                )
                .setAudioFormat(
                    AudioFormat.Builder()
                        .setEncoding(AudioFormat.ENCODING_PCM_16BIT)
                        .setSampleRate(sampleRate)
                        .setChannelMask(AudioFormat.CHANNEL_OUT_STEREO)
                        .build()
                )
                .setBufferSizeInBytes(pcm.size * 2)
                .setTransferMode(AudioTrack.MODE_STATIC)
                .build()

            track.write(pcm, 0, pcm.size)
            track.play()
            Thread.sleep(460L)
            track.stop()
            track.release()
        }
    }

    companion object {
        private const val TAG = "SpatialAlertAudio"
        const val CUE_CONFIRM = "confirm_ping"
        const val CUE_APPROVE = "approve_chime"
        const val CUE_REJECT = "reject_low"
        const val CUE_COMPLETE = "complete_bell"
        const val CUE_AMBIENT = "ambient_cockpit"

        private val ASSET_PATHS = mapOf(
            CUE_CONFIRM to "asset://audio/confirm_ping.wav",
            CUE_APPROVE to "asset://audio/approve_chime.wav",
            CUE_REJECT to "asset://audio/reject_low.wav",
            CUE_COMPLETE to "asset://audio/complete_bell.wav",
            CUE_AMBIENT to "asset://audio/ambient_cockpit.wav"
        )
    }
}
