package persona.spatialcockpit.spatial.tracking

import android.util.Log
import persona.spatialcockpit.domain.interaction.GazeRay
import persona.spatialcockpit.domain.text.TextKey
import persona.spatialcockpit.domain.text.UiText
import com.pico.spatial.tracking.DataProvider
import com.pico.spatial.tracking.eye.EyeTrackingProvider
import com.pico.spatial.tracking.hand.HandTrackingProvider
import com.pico.spatial.tracking.hmd.HMDTrackingProvider
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.launch

data class LiveTrackingSnapshot(
    val hardwareEyeActive: Boolean = false,
    val hardwareHandActive: Boolean = false,
    val gazeRay: GazeRay = GazeRay(),
    val rightPinchStrength: Float = 0f,
    val leftPinchStrength: Float = 0f,
    val statusText: UiText = UiText.of(TextKey.TRACKING_SIMULATOR)
)

class SpatialGazeHandTracker(
    private val onTrackingFrame: (GazeRay, Float, Float) -> Unit
) {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)
    private var eyeProvider: EyeTrackingProvider? = null
    private var hmdProvider: HMDTrackingProvider? = null
    private var handProvider: HandTrackingProvider? = null
    private val jobs = mutableListOf<Job>()

    private val _snapshot = MutableStateFlow(LiveTrackingSnapshot())
    val snapshot: StateFlow<LiveTrackingSnapshot> = _snapshot.asStateFlow()

    fun start() {
        stop()
        var eyeSupported = false
        var handSupported = false

        runCatching {
            val eye = EyeTrackingProvider()
            if (eye.supportState == DataProvider.SupportState.SUPPORTED) {
                eye.start()
                eyeProvider = eye
                eyeSupported = true
                jobs += scope.launch {
                    eye.dataFlow.collect { data ->
                        val pose = data.eyePose
                        val ray = GazeRay.fromQuaternion(
                            posX = pose.position.x,
                            posY = pose.position.y,
                            posZ = pose.position.z,
                            qx = pose.rotation.x,
                            qy = pose.rotation.y,
                            qz = pose.rotation.z,
                            qw = pose.rotation.w
                        )
                        val cur = _snapshot.value.copy(hardwareEyeActive = true, gazeRay = ray)
                        _snapshot.value = cur
                        onTrackingFrame(ray, cur.rightPinchStrength, cur.leftPinchStrength)
                    }
                }
            }
        }.onFailure { Log.i(TAG, "EyeTrackingProvider unavailable: ${it.message}") }

        if (!eyeSupported) {
            runCatching {
                val hmd = HMDTrackingProvider()
                if (hmd.supportState == DataProvider.SupportState.SUPPORTED) {
                    hmd.start()
                    hmdProvider = hmd
                    jobs += scope.launch {
                        hmd.dataFlow.collect { data ->
                            val pose = data.hmdPose
                            val ray = GazeRay.fromQuaternion(
                                posX = pose.position.x,
                                posY = pose.position.y,
                                posZ = pose.position.z,
                                qx = pose.rotation.x,
                                qy = pose.rotation.y,
                                qz = pose.rotation.z,
                                qw = pose.rotation.w
                            )
                            val cur = _snapshot.value.copy(gazeRay = ray)
                            _snapshot.value = cur
                            onTrackingFrame(ray, cur.rightPinchStrength, cur.leftPinchStrength)
                        }
                    }
                }
            }.onFailure { Log.i(TAG, "HMDTrackingProvider unavailable: ${it.message}") }
        }

        runCatching {
            val hand = HandTrackingProvider()
            if (hand.supportState == DataProvider.SupportState.SUPPORTED) {
                hand.start()
                handProvider = hand
                handSupported = true
                jobs += scope.launch {
                    hand.dataFlow.collect { data ->
                        val rPinch = data.rightPinch?.let { if (it.isReady) it.pinchValue else 0f } ?: 0f
                        val lPinch = data.leftPinch?.let { if (it.isReady) it.pinchValue else 0f } ?: 0f
                        val cur = _snapshot.value.copy(
                            hardwareHandActive = true,
                            rightPinchStrength = rPinch,
                            leftPinchStrength = lPinch
                        )
                        _snapshot.value = cur
                        onTrackingFrame(cur.gazeRay, rPinch, lPinch)
                    }
                }
            }
        }.onFailure { Log.i(TAG, "HandTrackingProvider unavailable: ${it.message}") }

        val modeLabel = when {
            eyeSupported && handSupported -> UiText.of(TextKey.TRACKING_EYE_AND_HAND)
            handSupported -> UiText.of(TextKey.TRACKING_HEAD_AND_HAND)
            else -> UiText.of(TextKey.TRACKING_FALLBACK)
        }
        _snapshot.value = _snapshot.value.copy(statusText = modeLabel)
    }

    fun injectSimulatedGazeYaw(yawDeg: Float) {
        val ray = GazeRay.fromYawPitchDeg(yawDeg = yawDeg, pitchDeg = 6f)
        val cur = _snapshot.value.copy(gazeRay = ray)
        _snapshot.value = cur
        onTrackingFrame(ray, cur.rightPinchStrength, cur.leftPinchStrength)
    }

    fun stop() {
        jobs.forEach { it.cancel() }
        jobs.clear()
        runCatching { eyeProvider?.stop() }
        runCatching { hmdProvider?.stop() }
        runCatching { handProvider?.stop() }
        eyeProvider = null
        hmdProvider = null
        handProvider = null
    }

    companion object {
        private const val TAG = "SpatialGazeHandTracker"
    }
}
