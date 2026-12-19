package persona.spatialcockpit.data.http

import persona.spatialcockpit.data.hub.HubEndpointConfig
import persona.spatialcockpit.domain.gateway.AgentGateway
import persona.spatialcockpit.domain.model.AgentProjectGroup
import persona.spatialcockpit.domain.model.AgentSession
import persona.spatialcockpit.domain.model.CockpitMetrics
import persona.spatialcockpit.domain.model.CommandInputMode
import persona.spatialcockpit.domain.model.ConfirmationDecision
import persona.spatialcockpit.domain.model.DecisionSource
import persona.spatialcockpit.domain.model.PendingConfirmation
import persona.spatialcockpit.domain.model.SpatialAlertEvent
import persona.spatialcockpit.domain.text.CockpitException
import persona.spatialcockpit.domain.text.TextKey
import persona.spatialcockpit.domain.text.UiText
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharedFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asSharedFlow
import kotlinx.coroutines.flow.asStateFlow

data class RemoteSnapshotDto(
    val projects: List<AgentProjectGroup>,
    val serverTimestampMs: Long
)

data class RemoteConfirmationPayload(
    val agentId: String,
    val confirmationId: String,
    val decision: ConfirmationDecision,
    val source: DecisionSource,
    val note: String?
)

data class RemoteCommandPayload(
    val agentId: String,
    val instruction: String,
    val inputMode: CommandInputMode
)

/** The calls a live hub connection needs. No implementation ships yet; see README, "Connecting to a Persona hub". */
interface AgentBackendHttpTransport {
    suspend fun fetchWorkspaceSnapshot(config: HubEndpointConfig): Result<RemoteSnapshotDto>

    suspend fun postConfirmationDecision(config: HubEndpointConfig, payload: RemoteConfirmationPayload): Result<Unit>

    suspend fun postAgentCommand(config: HubEndpointConfig, payload: RemoteCommandPayload): Result<Unit>
}

/**
 * Hub-backed gateway contract. It refuses every outgoing call until there is a validated hub address, a token and a
 * transport, so an unconfigured build can never send a decision anywhere.
 */
class HttpAgentGateway(
    private val configProvider: () -> HubEndpointConfig,
    private val transport: AgentBackendHttpTransport? = null
) : AgentGateway {

    override val gatewayName: UiText = UiText.of(TextKey.GATEWAY_HTTP)

    private val _projectsFlow = MutableStateFlow<List<AgentProjectGroup>>(emptyList())
    override val projectsFlow: StateFlow<List<AgentProjectGroup>> = _projectsFlow.asStateFlow()

    private val _agentsFlow = MutableStateFlow<List<AgentSession>>(emptyList())
    override val agentsFlow: StateFlow<List<AgentSession>> = _agentsFlow.asStateFlow()

    private val _pendingConfirmationsFlow = MutableStateFlow<List<PendingConfirmation>>(emptyList())
    override val pendingConfirmationsFlow: StateFlow<List<PendingConfirmation>> = _pendingConfirmationsFlow.asStateFlow()

    private val _metricsFlow = MutableStateFlow(CockpitMetrics.EMPTY)
    override val metricsFlow: StateFlow<CockpitMetrics> = _metricsFlow.asStateFlow()

    private val _spatialAlertsFlow = MutableSharedFlow<SpatialAlertEvent>(extraBufferCapacity = 16)
    override val spatialAlertsFlow: SharedFlow<SpatialAlertEvent> = _spatialAlertsFlow.asSharedFlow()

    private val _simulationSpeedFlow = MutableStateFlow(1.0f)
    override val simulationSpeedFlow: StateFlow<Float> = _simulationSpeedFlow.asStateFlow()

    override fun start() = Unit

    override fun stop() = Unit

    override suspend fun resolveConfirmation(
        agentId: String,
        confirmationId: String,
        decision: ConfirmationDecision,
        source: DecisionSource,
        note: String?
    ): Result<Unit> {
        val (cfg, ready) = readyTransport() ?: return notConfigured()
        return ready.postConfirmationDecision(cfg, RemoteConfirmationPayload(agentId, confirmationId, decision, source, note))
    }

    override suspend fun sendCommand(agentId: String, instruction: String, inputMode: CommandInputMode): Result<Unit> {
        if (instruction.isBlank()) return Result.failure(CockpitException(UiText.of(TextKey.ERROR_EMPTY_INSTRUCTION)))
        val (cfg, ready) = readyTransport() ?: return notConfigured()
        return ready.postAgentCommand(cfg, RemoteCommandPayload(agentId, instruction.trim(), inputMode))
    }

    override suspend fun triggerImmediateConfirmationDemo(targetAgentId: String?): Result<String> =
        Result.failure(CockpitException(UiText.of(TextKey.ERROR_DEMO_ONLY)))

    override suspend fun resetDemoScenario() = Unit

    /** Speed only drives the offline demo; a live hub runs at its own pace. */
    override fun setSimulationSpeed(multiplier: Float) = Unit

    private fun readyTransport(): Pair<HubEndpointConfig, AgentBackendHttpTransport>? {
        val cfg = configProvider()
        val t = transport ?: return null
        return if (cfg.isConfigured) cfg to t else null
    }

    private fun notConfigured(): Result<Nothing> = Result.failure(CockpitException(UiText.of(TextKey.ERROR_HUB_NOT_CONFIGURED)))
}
