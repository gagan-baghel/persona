package persona.spatialcockpit.ui.viewmodel

import android.Manifest
import android.content.Context
import android.content.pm.PackageManager
import androidx.core.content.ContextCompat
import persona.spatialcockpit.app.MicrophonePermissionActivity
import persona.spatialcockpit.BuildConfig
import persona.spatialcockpit.data.http.HttpAgentGateway
import persona.spatialcockpit.data.hub.HubEndpointConfig
import persona.spatialcockpit.data.mock.MockAgentGateway
import persona.spatialcockpit.domain.gateway.AgentGateway
import persona.spatialcockpit.domain.interaction.GazeGestureArbiter
import persona.spatialcockpit.domain.interaction.GazeRay
import persona.spatialcockpit.domain.interaction.GazeTargetMatch
import persona.spatialcockpit.domain.interaction.actionableId
import persona.spatialcockpit.domain.interaction.orbTapMayApprove
import persona.spatialcockpit.domain.model.AgentProjectGroup
import persona.spatialcockpit.domain.model.AgentSession
import persona.spatialcockpit.domain.model.CockpitMetrics
import persona.spatialcockpit.domain.model.CommandInputMode
import persona.spatialcockpit.domain.model.ConfirmationDecision
import persona.spatialcockpit.domain.model.DecisionSource
import persona.spatialcockpit.domain.model.PendingConfirmation
import persona.spatialcockpit.domain.text.CockpitException
import persona.spatialcockpit.domain.text.TextKey
import persona.spatialcockpit.domain.text.UiText
import persona.spatialcockpit.domain.voice.VoiceCaptureState
import persona.spatialcockpit.domain.voice.VoiceCommandController
import persona.spatialcockpit.spatial.audio.SpatialAlertAudioEngine
import persona.spatialcockpit.spatial.tracking.LiveTrackingSnapshot
import persona.spatialcockpit.spatial.tracking.SpatialGazeHandTracker
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharingStarted
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.flatMapLatest
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.flow.stateIn
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

/**
 * The single place the windows, the volume and the MR stage share state through. Everything the UI shows comes from
 * the active [AgentGateway]: switching to the hub contract switches every list, count and alert with it, so the UI
 * never shows demo data while decisions go somewhere else.
 */
@OptIn(ExperimentalCoroutinesApi::class)
class CockpitCoordinator private constructor() {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)

    val mockGateway = MockAgentGateway()
    val httpGateway = HttpAgentGateway(configProvider = { hubConfig })

    /** Address from the build property `personaSpatialCockpitHubUrl`; no token until a pairing flow provides one. */
    private val hubConfig: HubEndpointConfig by lazy { HubEndpointConfig(BuildConfig.PERSONA_HUB_URL) }

    private val _usingHttpAdapter = MutableStateFlow(false)
    val usingHttpAdapter: StateFlow<Boolean> = _usingHttpAdapter.asStateFlow()

    private val activeGateway: AgentGateway
        get() = if (_usingHttpAdapter.value) httpGateway else mockGateway

    private val gatewayFlow: StateFlow<AgentGateway> = _usingHttpAdapter
        .map { useHttp -> if (useHttp) httpGateway else mockGateway }
        .stateIn(scope, SharingStarted.Eagerly, mockGateway)

    private fun <T> follow(initial: T, pick: (AgentGateway) -> StateFlow<T>): StateFlow<T> =
        gatewayFlow.flatMapLatest { pick(it) }.stateIn(scope, SharingStarted.Eagerly, initial)

    val projectsFlow: StateFlow<List<AgentProjectGroup>> = follow(mockGateway.projectsFlow.value) { it.projectsFlow }
    val agentsFlow: StateFlow<List<AgentSession>> = follow(mockGateway.agentsFlow.value) { it.agentsFlow }
    val pendingConfirmationsFlow: StateFlow<List<PendingConfirmation>> =
        follow(mockGateway.pendingConfirmationsFlow.value) { it.pendingConfirmationsFlow }
    val metricsFlow: StateFlow<CockpitMetrics> = follow(mockGateway.metricsFlow.value) { it.metricsFlow }
    val simulationSpeedFlow: StateFlow<Float> = follow(mockGateway.simulationSpeedFlow.value) { it.simulationSpeedFlow }

    val audioEngine = SpatialAlertAudioEngine()
    val voiceController = VoiceCommandController()
    private val gestureArbiter = GazeGestureArbiter()

    private val _gazeMatch = MutableStateFlow<GazeTargetMatch?>(null)
    val gazeMatch: StateFlow<GazeTargetMatch?> = _gazeMatch.asStateFlow()

    private val _simulatedYawDeg = MutableStateFlow(INITIAL_YAW_DEG)
    val simulatedYawDeg: StateFlow<Float> = _simulatedYawDeg.asStateFlow()

    private val _lastActionBanner = MutableStateFlow<UiText>(UiText.of(TextKey.BANNER_READY))
    val lastActionBanner: StateFlow<UiText> = _lastActionBanner.asStateFlow()

    private val _openAgentWindowIds = MutableStateFlow<Set<String>>(emptySet())
    val openAgentWindowIds: StateFlow<Set<String>> = _openAgentWindowIds.asStateFlow()

    private val _isOrbVolumeOpen = MutableStateFlow(false)
    val isOrbVolumeOpen: StateFlow<Boolean> = _isOrbVolumeOpen.asStateFlow()

    /** True while the overview window is minimized so the MR stage around the person is not hidden behind it. */
    @Volatile
    var overviewMinimizedForStage: Boolean = false

    var stageActive = false

    private val _isSpatialAudioEnabled = MutableStateFlow(true)
    val isSpatialAudioEnabled: StateFlow<Boolean> = _isSpatialAudioEnabled.asStateFlow()

    private val _isAmbientAudioEnabled = MutableStateFlow(false)
    val isAmbientAudioEnabled: StateFlow<Boolean> = _isAmbientAudioEnabled.asStateFlow()

    val trackingMonitor = SpatialGazeHandTracker { ray, rightPinch, leftPinch ->
        handleTrackingUpdate(ray, rightPinch, leftPinch)
    }
    val trackingSnapshot: StateFlow<LiveTrackingSnapshot> = trackingMonitor.snapshot
    val voiceState: StateFlow<VoiceCaptureState> = voiceController.state

    private var started = false

    fun ensureStarted() {
        if (started) return
        started = true
        mockGateway.start()
        trackingMonitor.start()
        trackingMonitor.injectSimulatedGazeYaw(_simulatedYawDeg.value)

        scope.launch { audioEngine.preloadAssets() }
        // The gaze target follows the Agents too, not only the head: after a data source switch the old target is gone,
        // and a target that starts or stops waiting changes what a pinch does.
        scope.launch {
            agentsFlow.collect { agents ->
                _gazeMatch.value = gestureArbiter.findGazedAgent(trackingSnapshot.value.gazeRay, agents)
            }
        }
        scope.launch {
            gatewayFlow.flatMapLatest { it.spatialAlertsFlow }.collect { alert ->
                audioEngine.playAlertForEvent(alert)
                _lastActionBanner.value = alert.summary
            }
        }
    }

    private fun handleTrackingUpdate(ray: GazeRay, rightPinch: Float, leftPinch: Float) {
        val agents = agentsFlow.value
        val match = gestureArbiter.findGazedAgent(ray, agents)
        _gazeMatch.value = match
        val gazedAgent = match?.let { m -> agents.find { it.id == m.agentId } }
        val decision = gestureArbiter.evaluateHandFrame(
            // A movable volume does not share the stage's coordinate space. Only its
            // entity hit tests may pick a target; never route a global pinch behind it.
            gazedAgent = gazedAgent.takeUnless { _isOrbVolumeOpen.value && !stageActive },
            rightPinchStrength = rightPinch,
            leftPinchStrength = leftPinch,
            nowMs = System.currentTimeMillis()
        ) ?: return
        resolve(decision.agentId, decision.confirmationId, decision.decision, decision.source)
    }

    fun updateSimulatedHeadYaw(yawDeg: Float) {
        _simulatedYawDeg.value = yawDeg
        trackingMonitor.injectSimulatedGazeYaw(yawDeg)
    }

    fun focusGazeOnAgent(agent: AgentSession) {
        updateSimulatedHeadYaw(agent.spatialSlot.azimuthDeg)
    }

    fun decideForGaze(shown: GazeTargetMatch?, approve: Boolean) {
        val request = shown?.confirmationId ?: return
        if (_gazeMatch.value?.agentId != shown.agentId) return
        val agent = agentsFlow.value.find { it.id == shown.agentId } ?: return
        if (agent.actionableId() != request) return
        resolveFromPanel(agent.id, request, if (approve) ConfirmationDecision.APPROVE else ConfirmationDecision.REJECT)
    }

    fun onSpatialOrbTapped(agentId: String) {
        val agent = agentsFlow.value.find { it.id == agentId } ?: return
        focusGazeOnAgent(agent)
        val pending = agent.pendingConfirmation
        when {
            pending == null -> _lastActionBanner.value = UiText.of(
                TextKey.BANNER_GAZE_LOCKED,
                agent.name,
                agent.spatialSlot.direction,
                UiText.of(agent.status.label)
            )
            orbTapMayApprove(pending.riskLevel) ->
                resolve(agent.id, pending.id, ConfirmationDecision.APPROVE, DecisionSource.SPATIAL_ORB_TAP)
            else -> _lastActionBanner.value = UiText.of(TextKey.BANNER_HIGH_RISK_NEEDS_CONFIRM, agent.name, pending.title)
        }
    }

    fun onSpatialOrbRotated(agentId: String, rotationDeg: Float) {
        val agent = agentsFlow.value.find { it.id == agentId } ?: return
        val resolved = gestureArbiter.evaluateSpatialRotation(
            targetAgent = agent,
            rotationDegrees = rotationDeg,
            nowMs = System.currentTimeMillis()
        ) ?: return
        resolve(resolved.agentId, resolved.confirmationId, resolved.decision, resolved.source)
    }

    fun resolveFromPanel(
        agentId: String,
        confirmationId: String,
        decision: ConfirmationDecision,
        source: DecisionSource = DecisionSource.PANEL_BUTTON
    ) = resolve(agentId, confirmationId, decision, source)

    /** Every decision path reports a failure on the banner instead of dropping it. */
    private fun resolve(agentId: String, confirmationId: String, decision: ConfirmationDecision, source: DecisionSource) {
        scope.launch {
            activeGateway.resolveConfirmation(agentId, confirmationId, decision, source)
                .onFailure { _lastActionBanner.value = it.toUiText() }
        }
    }

    fun sendCommand(agentId: String, instruction: String, mode: CommandInputMode) {
        scope.launch {
            activeGateway.sendCommand(agentId, instruction, mode)
                .onSuccess {
                    val targetName = agentsFlow.value.find { it.id == agentId }?.name ?: agentId
                    _lastActionBanner.value =
                        UiText.of(TextKey.BANNER_COMMAND_SENT, targetName, UiText.of(mode.label), instruction.trim())
                }
                .onFailure { _lastActionBanner.value = it.toUiText() }
        }
    }

    private fun voiceTarget(explicit: String?): String? = explicit
        ?: _gazeMatch.value?.agentId
        ?: pendingConfirmationsFlow.value.firstOrNull()?.agentId
        ?: agentsFlow.value.firstOrNull()?.id

    fun startVoiceForTarget(context: Context, targetAgentId: String?) {
        if (ContextCompat.checkSelfPermission(context, Manifest.permission.RECORD_AUDIO) != PackageManager.PERMISSION_GRANTED) {
            // Ask now; the controller below shows the "microphone is off" hint until the person allows it.
            MicrophonePermissionActivity.launch(context)
        }
        voiceController.startListening(context, voiceTarget(targetAgentId)) { id, transcript ->
            if (id != null) sendCommand(id, transcript, CommandInputMode.VOICE)
        }
    }

    fun sendSimulatedVoicePreset(targetAgentId: String?, transcript: String) {
        val resolvedId = voiceTarget(targetAgentId) ?: return
        voiceController.injectSimulatedVoice(resolvedId, transcript) { id, text ->
            if (id != null) sendCommand(id, text, CommandInputMode.VOICE)
        }
    }

    fun stopVoice() = voiceController.stopListening()

    /** The answer to the microphone prompt: say what happens next either way, so a "Don't allow" is not a dead end. */
    fun onMicrophonePermissionResult(granted: Boolean) {
        if (granted) voiceController.onMicrophoneAllowed() else stopVoice()
        _lastActionBanner.value = UiText.of(if (granted) TextKey.BANNER_MIC_ALLOWED else TextKey.BANNER_MIC_DENIED)
    }

    fun triggerNewConfirmationNow(agentId: String? = null) {
        scope.launch {
            activeGateway.triggerImmediateConfirmationDemo(agentId).onFailure { _lastActionBanner.value = it.toUiText() }
        }
    }

    fun resetScenario() {
        scope.launch {
            activeGateway.resetDemoScenario()
            updateSimulatedHeadYaw(INITIAL_YAW_DEG)
        }
    }

    fun setSimulationSpeed(speed: Float) = activeGateway.setSimulationSpeed(speed)

    fun toggleSpatialAudio(enabled: Boolean) {
        _isSpatialAudioEnabled.value = enabled
        audioEngine.isSpatialAudioEnabled = enabled
        if (!enabled) {
            audioEngine.setAmbientEnabled(false)
            _isAmbientAudioEnabled.value = false
        }
    }

    fun toggleAmbientAudio(enabled: Boolean) {
        // Ambient sound follows the master switch: it cannot be on while spatial audio is off.
        val effective = enabled && _isSpatialAudioEnabled.value
        _isAmbientAudioEnabled.value = effective
        audioEngine.setAmbientEnabled(effective)
    }

    fun setGatewayMode(useHttpContractPreview: Boolean) {
        _usingHttpAdapter.value = useHttpContractPreview
        _lastActionBanner.value = when {
            !useHttpContractPreview -> UiText.of(TextKey.BANNER_GATEWAY_MOCK)
            hubConfig.baseUrl == null -> UiText.of(TextKey.BANNER_GATEWAY_HTTP_NOT_CONNECTED)
            else -> UiText.of(TextKey.BANNER_GATEWAY_HTTP, hubConfig.redacted())
        }
    }

    fun reportStageUnavailable() {
        _lastActionBanner.value = UiText.of(TextKey.BANNER_STAGE_UNAVAILABLE)
    }

    fun markAgentWindowOpened(agentId: String) {
        _openAgentWindowIds.value = _openAgentWindowIds.value + agentId
    }

    fun markAgentWindowClosed(agentId: String) {
        _openAgentWindowIds.value = _openAgentWindowIds.value - agentId
    }

    fun markOrbVolumeOpen(open: Boolean) {
        _isOrbVolumeOpen.value = open
        if (open) _orbVolumeClosing.value = false
    }

    private val _orbVolumeClosing = MutableStateFlow(false)
    /** True just before the orb volume closes: its name plates (attachment windows) leave first, or they leak. */
    val orbVolumeClosing: StateFlow<Boolean> = _orbVolumeClosing.asStateFlow()

    /** Takes the volume's name plates out of the scene, waits for them to detach, then runs [close]. */
    fun closeOrbVolume(close: () -> Unit) {
        _orbVolumeClosing.value = true
        scope.launch {
            delay(ATTACHMENT_DETACH_MS)
            markOrbVolumeOpen(false)
            close()
        }
    }

    companion object {
        /** The demo opens looking at Cipher-DB, the Agent that is already waiting. */
        private const val INITIAL_YAW_DEG = 26f

        /** A few frames at 72-90 Hz: long enough for attachment windows to detach, short enough to feel immediate. */
        private const val ATTACHMENT_DETACH_MS = 120L

        val instance: CockpitCoordinator by lazy { CockpitCoordinator() }

        private fun Throwable.toUiText(): UiText =
            (this as? CockpitException)?.text ?: UiText.of(TextKey.ERROR_ACTION_FAILED)
    }
}
