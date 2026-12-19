package persona.spatialcockpit.data.mock

import persona.spatialcockpit.domain.gateway.AgentGateway
import persona.spatialcockpit.domain.model.AgentProjectGroup
import persona.spatialcockpit.domain.model.AgentSession
import persona.spatialcockpit.domain.model.AgentStatus
import persona.spatialcockpit.domain.model.AgentStep
import persona.spatialcockpit.domain.model.ChatMessage
import persona.spatialcockpit.domain.model.CockpitMetrics
import persona.spatialcockpit.domain.model.CommandInputMode
import persona.spatialcockpit.domain.model.ConfirmationDecision
import persona.spatialcockpit.domain.model.DecisionSource
import persona.spatialcockpit.domain.model.MessageSender
import persona.spatialcockpit.domain.model.PendingConfirmation
import persona.spatialcockpit.domain.model.RiskLevel
import persona.spatialcockpit.domain.model.SpatialAlertEvent
import persona.spatialcockpit.domain.model.SpatialAlertType
import persona.spatialcockpit.domain.model.SpatialSlot
import persona.spatialcockpit.domain.model.StepState
import persona.spatialcockpit.domain.text.CockpitException
import persona.spatialcockpit.domain.text.TextKey
import persona.spatialcockpit.domain.text.UiText
import persona.spatialcockpit.domain.voice.VoiceIntent
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import java.util.concurrent.atomic.AtomicLong
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharedFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asSharedFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock

/**
 * Offline demo data source: three projects and five Agents that move on by themselves and periodically stop for a
 * confirmation, so the cockpit can be shown on the PICO emulator without a Persona hub.
 *
 * [clock] returns epoch milliseconds; tests pass a fixed clock so waiting times are deterministic.
 */
class MockAgentGateway(
    private val dispatcher: CoroutineDispatcher = Dispatchers.Default,
    private val baseTickIntervalMs: Long = 1_500L,
    private val clock: () -> Long = System::currentTimeMillis
) : AgentGateway {

    override val gatewayName: UiText = UiText.of(TextKey.GATEWAY_MOCK)

    private val scope = CoroutineScope(SupervisorJob() + dispatcher)
    private val mutex = Mutex()
    private val idCounter = AtomicLong(100L)
    private var tickJob: Job? = null
    private var tickCount: Int = 0
    private var resolvedConfirmationCount: Int = 0

    private val _simulationSpeedFlow = MutableStateFlow(1.0f)
    override val simulationSpeedFlow: StateFlow<Float> = _simulationSpeedFlow.asStateFlow()

    private val _agentsFlow = MutableStateFlow(buildInitialAgents(clock()))
    override val agentsFlow: StateFlow<List<AgentSession>> = _agentsFlow.asStateFlow()

    private val _projectsFlow = MutableStateFlow(groupIntoProjects(_agentsFlow.value))
    override val projectsFlow: StateFlow<List<AgentProjectGroup>> = _projectsFlow.asStateFlow()

    private val _pendingConfirmationsFlow = MutableStateFlow(extractConfirmations(_agentsFlow.value))
    override val pendingConfirmationsFlow: StateFlow<List<PendingConfirmation>> =
        _pendingConfirmationsFlow.asStateFlow()

    private val _metricsFlow = MutableStateFlow(computeMetrics(_agentsFlow.value, 0))
    override val metricsFlow: StateFlow<CockpitMetrics> = _metricsFlow.asStateFlow()

    private val _spatialAlertsFlow = MutableSharedFlow<SpatialAlertEvent>(replay = 1, extraBufferCapacity = 32)
    override val spatialAlertsFlow: SharedFlow<SpatialAlertEvent> = _spatialAlertsFlow.asSharedFlow()

    override fun start() {
        if (tickJob?.isActive == true) return
        _agentsFlow.value.firstOrNull { it.status == AgentStatus.WAITING_CONFIRMATION }?.let { blocked ->
            val pending = blocked.pendingConfirmation ?: return@let
            emitAlert(
                blocked,
                SpatialAlertType.CONFIRMATION_REQUIRED,
                UiText.of(TextKey.ALERT_CONFIRMATION_REQUESTED, blocked.name, blocked.spatialSlot.direction, pending.title)
            )
        }
        tickJob = scope.launch {
            while (isActive) {
                val speed = _simulationSpeedFlow.value
                if (speed <= PAUSED_SPEED) {
                    delay(400L)
                    continue
                }
                delay((baseTickIntervalMs / speed).toLong().coerceIn(250L, 5_000L))
                advanceSimulationTick()
            }
        }
    }

    override fun stop() {
        tickJob?.cancel()
        tickJob = null
    }

    override fun setSimulationSpeed(multiplier: Float) {
        // NaN would otherwise slip through coerceIn and stall the tick loop.
        _simulationSpeedFlow.value = if (multiplier.isNaN()) 1f else multiplier.coerceIn(0f, MAX_SPEED)
    }

    override suspend fun resetDemoScenario() {
        mutex.withLock {
            tickCount = 0
            resolvedConfirmationCount = 0
            val initial = buildInitialAgents(clock())
            publishStateLocked(initial)
            initial.firstOrNull { it.status == AgentStatus.WAITING_CONFIRMATION }?.let { blocked ->
                emitAlert(
                    blocked,
                    SpatialAlertType.CONFIRMATION_REQUIRED,
                    UiText.of(TextKey.ALERT_SCENARIO_RESET, blocked.name, blocked.spatialSlot.direction)
                )
            }
        }
    }

    override suspend fun resolveConfirmation(
        agentId: String,
        confirmationId: String,
        decision: ConfirmationDecision,
        source: DecisionSource,
        note: String?
    ): Result<Unit> = mutex.withLock {
        resolveConfirmationLocked(agentId, confirmationId, decision, source, note)
    }

    override suspend fun sendCommand(
        agentId: String,
        instruction: String,
        inputMode: CommandInputMode
    ): Result<Unit> = mutex.withLock {
        val trimmed = instruction.trim()
        if (trimmed.isEmpty()) return Result.failure(CockpitException(UiText.of(TextKey.ERROR_EMPTY_INSTRUCTION)))
        val currentList = _agentsFlow.value
        val idx = currentList.indexOfFirst { it.id == agentId }
        if (idx < 0) return Result.failure(CockpitException(UiText.of(TextKey.ERROR_AGENT_NOT_FOUND, agentId)))
        val agent = currentList[idx]
        val userMsg = message(MessageSender.USER, UiText.raw(trimmed), isVoice = inputMode == CommandInputMode.VOICE)

        val pending = agent.pendingConfirmation
        val intent = VoiceIntent.classify(trimmed)
        if (pending != null && intent != VoiceIntent.OTHER) {
            publishStateLocked(currentList.replace(idx, agent.copy(messages = (agent.messages + userMsg).takeLast(MAX_MESSAGES))))
            return@withLock resolveConfirmationLocked(
                agentId = agentId,
                confirmationId = pending.id,
                decision = if (intent == VoiceIntent.APPROVE) ConfirmationDecision.APPROVE else ConfirmationDecision.REJECT,
                source = if (inputMode == CommandInputMode.VOICE) DecisionSource.VOICE_COMMAND else DecisionSource.PANEL_BUTTON,
                note = trimmed
            )
        }

        val replyMsg = message(
            MessageSender.AGENT,
            UiText.of(TextKey.MSG_COMMAND_RECEIVED, UiText.of(inputMode.label), trimmed)
        )
        val updatedSteps = agent.steps.mapIndexed { stepIdx, step ->
            if (stepIdx == agent.currentStepIndex) {
                step.copy(
                    title = UiText.of(TextKey.MSG_RESPONDING_TO, trimmed.take(STEP_TITLE_CHARS)),
                    detail = UiText.raw(trimmed),
                    // A waiting Agent stays blocked until its confirmation is answered.
                    state = if (agent.status == AgentStatus.WAITING_CONFIRMATION) StepState.BLOCKED else StepState.ACTIVE
                )
            } else {
                step
            }
        }
        val revived = agent.status == AgentStatus.COMPLETED || agent.status == AgentStatus.FAILED
        val updatedAgent = agent.copy(
            status = if (revived) AgentStatus.RUNNING else agent.status,
            progress = if (revived) agent.progress.coerceIn(0.18f, 0.85f) else agent.progress,
            steps = updatedSteps,
            messages = (agent.messages + userMsg + replyMsg).takeLast(MAX_MESSAGES)
        )
        publishStateLocked(currentList.replace(idx, updatedAgent))
        Result.success(Unit)
    }

    override suspend fun triggerImmediateConfirmationDemo(targetAgentId: String?): Result<String> = mutex.withLock {
        val currentList = _agentsFlow.value
        val candidateIdx = if (targetAgentId != null) {
            currentList.indexOfFirst { it.id == targetAgentId }
        } else {
            currentList.indexOfFirst { it.status == AgentStatus.RUNNING }.takeIf { it >= 0 }
                ?: currentList.indexOfFirst { it.status != AgentStatus.WAITING_CONFIRMATION }
        }
        if (candidateIdx < 0) {
            val key = if (targetAgentId != null) TextKey.ERROR_AGENT_NOT_FOUND else TextKey.ERROR_ALL_WAITING
            return Result.failure(CockpitException(UiText.of(key, targetAgentId.orEmpty())))
        }
        val target = currentList[candidateIdx]
        if (target.status == AgentStatus.WAITING_CONFIRMATION) {
            // Replacing an open confirmation would silently drop the one the person has not answered yet.
            return Result.success(target.id)
        }
        val template = CONFIRMATION_TEMPLATES[(tickCount + candidateIdx) % CONFIRMATION_TEMPLATES.size]
        val blocked = createBlockedAgentState(target, template)
        publishStateLocked(currentList.replace(candidateIdx, blocked))
        emitAlert(
            blocked,
            SpatialAlertType.CONFIRMATION_REQUIRED,
            UiText.of(TextKey.ALERT_NEW_BLOCKER, blocked.name, blocked.spatialSlot.direction, template.title)
        )
        Result.success(blocked.id)
    }

    internal suspend fun stepOnceForTest() {
        advanceSimulationTick()
    }

    private suspend fun advanceSimulationTick() = mutex.withLock {
        tickCount += 1
        val now = clock()
        val currentList = _agentsFlow.value
        val activeWaitingCount = currentList.count { it.status == AgentStatus.WAITING_CONFIRMATION }
        var spawnedBlockerThisTick = false

        val nextList = currentList.mapIndexed { idx, agent ->
            when (agent.status) {
                AgentStatus.WAITING_CONFIRMATION -> {
                    val pending = agent.pendingConfirmation
                    val waited = pending?.let { ((now - it.createdAtEpochMs) / 1_000L).toInt().coerceAtLeast(0) } ?: 0
                    val updatedPending = pending?.copy(waitingSeconds = waited)
                    if (tickCount % REMINDER_EVERY_TICKS == 0) {
                        emitAlert(
                            agent,
                            SpatialAlertType.CONFIRMATION_REQUIRED,
                            UiText.of(TextKey.ALERT_STILL_WAITING, agent.name, agent.spatialSlot.direction, waited)
                        )
                    }
                    val blockedBefore = pending?.waitingSeconds ?: 0
                    agent.copy(
                        pendingConfirmation = updatedPending,
                        totalBlockedSeconds = agent.totalBlockedSeconds + (waited - blockedBefore).coerceAtLeast(0)
                    )
                }

                AgentStatus.RUNNING -> {
                    val shouldTriggerConfirm = !spawnedBlockerThisTick &&
                        activeWaitingCount < MAX_WAITING &&
                        (tickCount + idx * 2) % 5 == 0 &&
                        agent.progress in 0.25f..0.84f
                    if (shouldTriggerConfirm) {
                        spawnedBlockerThisTick = true
                        val tpl = CONFIRMATION_TEMPLATES[(tickCount + idx) % CONFIRMATION_TEMPLATES.size]
                        val blocked = createBlockedAgentState(agent, tpl)
                        emitAlert(
                            blocked,
                            SpatialAlertType.CONFIRMATION_REQUIRED,
                            UiText.of(TextKey.ALERT_CONFIRMATION_REQUESTED, blocked.name, blocked.spatialSlot.direction, tpl.title)
                        )
                        blocked
                    } else {
                        advanceRunningAgent(agent)
                    }
                }

                AgentStatus.COMPLETED -> if ((tickCount + idx) % 9 == 0) {
                    agent.copy(
                        status = AgentStatus.RUNNING,
                        progress = 0.16f,
                        currentStepIndex = 0,
                        steps = agent.steps.mapIndexed { sIdx, st ->
                            st.copy(state = if (sIdx == 0) StepState.ACTIVE else StepState.PENDING)
                        },
                        messages = (agent.messages + message(MessageSender.AGENT, UiText.of(TextKey.MSG_NEXT_TASK)))
                            .takeLast(MAX_MESSAGES)
                    )
                } else {
                    agent
                }

                AgentStatus.FAILED -> if ((tickCount + idx) % 10 == 0) {
                    val tpl = CONFIRMATION_TEMPLATES[2]
                    val blocked = createBlockedAgentState(agent.copy(progress = 0.42f), tpl)
                    emitAlert(
                        blocked,
                        SpatialAlertType.CONFIRMATION_REQUIRED,
                        UiText.of(TextKey.ALERT_RETRY_REQUESTED, blocked.name, blocked.spatialSlot.direction, tpl.title)
                    )
                    blocked
                } else {
                    agent
                }
            }
        }
        publishStateLocked(nextList)
    }

    private fun advanceRunningAgent(agent: AgentSession): AgentSession {
        val nextProgress = (agent.progress + 0.09f).coerceAtMost(1.0f)
        if (nextProgress >= 1.0f) {
            val doneSteps = agent.steps.map { it.copy(state = StepState.COMPLETED) }
            val doneAgent = agent.copy(
                status = AgentStatus.COMPLETED,
                progress = 1.0f,
                currentStepIndex = doneSteps.lastIndex,
                steps = doneSteps,
                messages = (agent.messages + message(MessageSender.AGENT, UiText.of(TextKey.MSG_ALL_STEPS_PASSED)))
                    .takeLast(MAX_MESSAGES)
            )
            emitAlert(doneAgent, SpatialAlertType.TASK_COMPLETED, UiText.of(TextKey.ALERT_TASK_COMPLETED, doneAgent.name))
            return doneAgent
        }
        val mappedStep = (nextProgress * agent.steps.size).toInt().coerceIn(0, agent.steps.lastIndex)
        val stepped = agent.steps.withActiveStep(mappedStep)
        val newMessages = if (mappedStep != agent.currentStepIndex) {
            (agent.messages + message(
                MessageSender.TOOL,
                UiText.of(TextKey.MSG_STEP_ADVANCED, mappedStep + 1, stepped.size, stepped[mappedStep].title)
            )).takeLast(MAX_MESSAGES)
        } else {
            agent.messages
        }
        return agent.copy(progress = nextProgress, currentStepIndex = mappedStep, steps = stepped, messages = newMessages)
    }

    private fun resolveConfirmationLocked(
        agentId: String,
        confirmationId: String,
        decision: ConfirmationDecision,
        source: DecisionSource,
        note: String?
    ): Result<Unit> {
        val currentList = _agentsFlow.value
        val idx = currentList.indexOfFirst { it.id == agentId }
        if (idx < 0) return Result.failure(CockpitException(UiText.of(TextKey.ERROR_AGENT_NOT_FOUND, agentId)))
        val agent = currentList[idx]
        val pending = agent.pendingConfirmation
        if (pending == null || pending.id != confirmationId) {
            return Result.failure(CockpitException(UiText.of(TextKey.ERROR_NO_MATCHING_CONFIRMATION, agent.name)))
        }

        resolvedConfirmationCount += 1
        val nextStepIdx = (agent.currentStepIndex + 1).coerceAtMost(agent.steps.lastIndex)
        val updatedSteps = agent.steps.withActiveStep(nextStepIdx)
        val summary = when (decision) {
            ConfirmationDecision.APPROVE -> UiText.of(
                TextKey.MSG_APPROVED,
                UiText.of(source.label),
                pending.commandPreview,
                updatedSteps[nextStepIdx].title
            )
            ConfirmationDecision.REJECT -> UiText.of(TextKey.MSG_REJECTED, UiText.of(source.label), pending.commandPreview)
        }
        val content = if (note.isNullOrBlank()) summary else UiText.of(TextKey.MSG_NOTE, summary, note)
        val updatedAgent = agent.copy(
            status = AgentStatus.RUNNING,
            progress = (agent.progress + 0.22f).coerceAtMost(0.92f),
            currentStepIndex = nextStepIdx,
            steps = updatedSteps,
            pendingConfirmation = null,
            messages = (agent.messages + message(
                MessageSender.SYSTEM,
                content,
                isVoice = source == DecisionSource.VOICE_COMMAND
            )).takeLast(MAX_MESSAGES)
        )
        publishStateLocked(currentList.replace(idx, updatedAgent))
        emitAlert(
            updatedAgent,
            if (decision == ConfirmationDecision.APPROVE) SpatialAlertType.APPROVED else SpatialAlertType.REJECTED,
            summary
        )
        return Result.success(Unit)
    }

    private fun createBlockedAgentState(agent: AgentSession, template: ConfirmationTemplate): AgentSession {
        val confirmation = PendingConfirmation(
            id = nextId("cfm"),
            agentId = agent.id,
            agentName = agent.name,
            projectName = agent.projectName,
            title = template.title,
            commandPreview = template.command,
            impactSummary = template.impact,
            riskLevel = template.risk,
            createdAtEpochMs = clock(),
            waitingSeconds = 0,
            azimuthDeg = agent.spatialSlot.azimuthDeg
        )
        return agent.copy(
            status = AgentStatus.WAITING_CONFIRMATION,
            steps = agent.steps.mapIndexed { sIdx, st ->
                if (sIdx == agent.currentStepIndex) st.copy(state = StepState.BLOCKED) else st
            },
            pendingConfirmation = confirmation,
            messages = (agent.messages + message(
                MessageSender.TOOL,
                UiText.of(TextKey.MSG_BLOCKED, template.title, template.command, agent.spatialSlot.direction)
            )).takeLast(MAX_MESSAGES)
        )
    }

    private fun publishStateLocked(agents: List<AgentSession>) {
        _agentsFlow.value = agents
        _projectsFlow.value = groupIntoProjects(agents)
        _pendingConfirmationsFlow.value = extractConfirmations(agents)
        _metricsFlow.value = computeMetrics(agents, resolvedConfirmationCount)
    }

    private fun emitAlert(agent: AgentSession, type: SpatialAlertType, summary: UiText) {
        _spatialAlertsFlow.tryEmit(
            SpatialAlertEvent(
                eventId = nextId("evt"),
                agentId = agent.id,
                agentName = agent.name,
                alertType = type,
                spatialSlot = agent.spatialSlot,
                summary = summary,
                timestampMs = clock()
            )
        )
    }

    private fun message(sender: MessageSender, content: UiText, isVoice: Boolean = false) = ChatMessage(
        id = nextId("msg"),
        sender = sender,
        content = content,
        timestampLabel = SimpleDateFormat("HH:mm:ss", Locale.US).format(Date(clock())),
        isVoiceOrigin = isVoice
    )

    private fun nextId(prefix: String): String = "${prefix}_${idCounter.incrementAndGet()}"

    internal data class ConfirmationTemplate(
        val title: UiText,
        val command: String,
        val impact: UiText,
        val risk: RiskLevel
    )

    companion object {
        private const val PAUSED_SPEED = 0.05f
        const val MAX_SPEED = 4f
        private const val MAX_MESSAGES = 18
        private const val MAX_WAITING = 2
        private const val REMINDER_EVERY_TICKS = 8
        private const val STEP_TITLE_CHARS = 18

        /** Minutes a person typically loses to an unnoticed confirmation; drives the "time saved" metric. */
        const val SAVED_MINUTES_PER_CONFIRMATION = 25

        private val CONFIRMATION_TEMPLATES = listOf(
            ConfirmationTemplate(
                UiText.of(TextKey.TPL_INDEX_MIGRATION),
                "psql -f migrations/202612_recreate_agent_index.sql",
                UiText.of(TextKey.TPL_INDEX_MIGRATION_IMPACT),
                RiskLevel.HIGH
            ),
            ConfirmationTemplate(
                UiText.of(TextKey.TPL_CLEAN_NDK_CACHE),
                "rm -rf app/.cxx/Debug build/intermediates/cxx",
                UiText.of(TextKey.TPL_CLEAN_NDK_CACHE_IMPACT),
                RiskLevel.MEDIUM
            ),
            ConfirmationTemplate(
                UiText.of(TextKey.TPL_MANIFEST_PERMISSIONS),
                "patch AndroidManifest.xml +EYE_TRACKING +HAND_TRACKING",
                UiText.of(TextKey.TPL_MANIFEST_PERMISSIONS_IMPACT),
                RiskLevel.LOW
            ),
            ConfirmationTemplate(
                UiText.of(TextKey.TPL_SCHEMA_SNAPSHOT),
                "./gradlew :core:contracts:updateGoldenWireSchema",
                UiText.of(TextKey.TPL_SCHEMA_SNAPSHOT_IMPACT),
                RiskLevel.MEDIUM
            )
        )

        private val PROJECTS = mapOf(
            PROJECT_CORE to (TextKey.PROJECT_CORE to TextKey.PROJECT_CORE_SUBTITLE),
            PROJECT_SPATIAL to (TextKey.PROJECT_SPATIAL to TextKey.PROJECT_SPATIAL_SUBTITLE),
            PROJECT_QA to (TextKey.PROJECT_QA to TextKey.PROJECT_QA_SUBTITLE)
        )

        private fun <T> List<T>.replace(index: Int, value: T): List<T> = toMutableList().apply { set(index, value) }

        private fun List<AgentStep>.withActiveStep(active: Int): List<AgentStep> = mapIndexed { i, step ->
            step.copy(
                state = when {
                    i < active -> StepState.COMPLETED
                    i == active -> StepState.ACTIVE
                    else -> StepState.PENDING
                }
            )
        }

        private fun groupIntoProjects(agents: List<AgentSession>): List<AgentProjectGroup> =
            agents.groupBy { it.projectId }.map { (projId, list) ->
                val keys = PROJECTS[projId]
                AgentProjectGroup(
                    id = projId,
                    name = keys?.let { UiText.of(it.first) } ?: UiText.raw(projId),
                    subtitle = UiText.of(keys?.second ?: TextKey.PROJECT_FALLBACK_SUBTITLE),
                    agents = list
                )
            }

        private fun extractConfirmations(agents: List<AgentSession>): List<PendingConfirmation> =
            agents.mapNotNull { it.pendingConfirmation }.sortedByDescending { it.waitingSeconds }

        private fun computeMetrics(agents: List<AgentSession>, resolved: Int) = CockpitMetrics(
            totalAgents = agents.size,
            runningCount = agents.count { it.status == AgentStatus.RUNNING },
            waitingCount = agents.count { it.status == AgentStatus.WAITING_CONFIRMATION },
            completedCount = agents.count { it.status == AgentStatus.COMPLETED },
            failedCount = agents.count { it.status == AgentStatus.FAILED },
            resolvedConfirmations = resolved,
            savedWaitMinutesEstimate = resolved * SAVED_MINUTES_PER_CONFIRMATION
        )

        private const val PROJECT_CORE = "proj_persona_core"
        private const val PROJECT_SPATIAL = "proj_spacepro_xr"
        private const val PROJECT_QA = "proj_qa_guard"

        private fun step(index: Int, title: TextKey, detail: UiText, state: StepState) =
            AgentStep(index, UiText.of(title), detail, state)

        private fun step(index: Int, title: TextKey, detail: TextKey, state: StepState) =
            step(index, title, UiText.of(detail), state)

        private fun msg(id: String, sender: MessageSender, content: TextKey, time: String) =
            ChatMessage(id, sender, UiText.of(content), time)

        internal fun buildInitialAgents(now: Long): List<AgentSession> {
            val slotLeftFar = SpatialSlot(0, -52f, 0.14f, 1.35f)
            val slotLeftMid = SpatialSlot(1, -26f, 0.20f, 1.40f)
            val slotCenter = SpatialSlot(2, 0f, 0.24f, 1.44f)
            val slotRightMid = SpatialSlot(3, 26f, 0.20f, 1.40f)
            val slotRightFar = SpatialSlot(4, 52f, 0.14f, 1.35f)
            val core = UiText.of(TextKey.PROJECT_CORE)
            val spatial = UiText.of(TextKey.PROJECT_SPATIAL)
            val qa = UiText.of(TextKey.PROJECT_QA)

            val initialBlockedConfirm = PendingConfirmation(
                id = "cfm_init_1",
                agentId = "agent_cipher_db",
                agentName = "Cipher-DB",
                projectName = core,
                title = UiText.of(TextKey.CIPHER_CONFIRM_TITLE),
                commandPreview = "psql -f migrations/042_partition_collab_runs.sql",
                impactSummary = UiText.of(TextKey.CIPHER_CONFIRM_IMPACT),
                riskLevel = RiskLevel.HIGH,
                createdAtEpochMs = now - 18_000L,
                waitingSeconds = 18,
                azimuthDeg = slotRightMid.azimuthDeg
            )

            return listOf(
                AgentSession(
                    id = "agent_atlas_api",
                    name = "Atlas-API",
                    roleTag = UiText.of(TextKey.ROLE_ATLAS),
                    projectId = PROJECT_CORE,
                    projectName = core,
                    status = AgentStatus.RUNNING,
                    progress = 0.45f,
                    currentStepIndex = 1,
                    steps = listOf(
                        step(0, TextKey.ATLAS_STEP_0, TextKey.ATLAS_STEP_0_DETAIL, StepState.COMPLETED),
                        step(1, TextKey.ATLAS_STEP_1, TextKey.ATLAS_STEP_1_DETAIL, StepState.ACTIVE),
                        step(2, TextKey.ATLAS_STEP_2, UiText.raw("go test -race ./..."), StepState.PENDING),
                        step(3, TextKey.ATLAS_STEP_3, TextKey.ATLAS_STEP_3_DETAIL, StepState.PENDING)
                    ),
                    messages = listOf(
                        msg("m1", MessageSender.USER, TextKey.ATLAS_MSG_USER, "10:12:04"),
                        msg("m2", MessageSender.AGENT, TextKey.ATLAS_MSG_AGENT, "10:12:19")
                    ),
                    pendingConfirmation = null,
                    spatialSlot = slotLeftFar
                ),
                AgentSession(
                    id = "agent_cipher_db",
                    name = "Cipher-DB",
                    roleTag = UiText.of(TextKey.ROLE_CIPHER),
                    projectId = PROJECT_CORE,
                    projectName = core,
                    status = AgentStatus.WAITING_CONFIRMATION,
                    progress = 0.52f,
                    currentStepIndex = 1,
                    steps = listOf(
                        step(0, TextKey.CIPHER_STEP_0, TextKey.CIPHER_STEP_0_DETAIL, StepState.COMPLETED),
                        step(1, TextKey.CIPHER_STEP_1, TextKey.CIPHER_STEP_1_DETAIL, StepState.BLOCKED),
                        step(2, TextKey.CIPHER_STEP_2, TextKey.CIPHER_STEP_2_DETAIL, StepState.PENDING),
                        step(3, TextKey.CIPHER_STEP_3, TextKey.CIPHER_STEP_3_DETAIL, StepState.PENDING)
                    ),
                    messages = listOf(
                        msg("m3", MessageSender.USER, TextKey.CIPHER_MSG_USER, "10:11:30"),
                        msg("m4", MessageSender.TOOL, TextKey.CIPHER_MSG_TOOL, "10:12:35")
                    ),
                    pendingConfirmation = initialBlockedConfirm,
                    spatialSlot = slotRightMid,
                    totalBlockedSeconds = 18
                ),
                AgentSession(
                    id = "agent_nova_xr",
                    name = "Nova-XR",
                    roleTag = UiText.of(TextKey.ROLE_NOVA),
                    projectId = PROJECT_SPATIAL,
                    projectName = spatial,
                    status = AgentStatus.RUNNING,
                    progress = 0.68f,
                    currentStepIndex = 2,
                    steps = listOf(
                        step(0, TextKey.NOVA_STEP_0, TextKey.NOVA_STEP_0_DETAIL, StepState.COMPLETED),
                        step(1, TextKey.NOVA_STEP_1, TextKey.NOVA_STEP_1_DETAIL, StepState.COMPLETED),
                        step(2, TextKey.NOVA_STEP_2, TextKey.NOVA_STEP_2_DETAIL, StepState.ACTIVE),
                        step(3, TextKey.NOVA_STEP_3, UiText.raw("./gradlew assembleDebug"), StepState.PENDING)
                    ),
                    messages = listOf(
                        msg("m5", MessageSender.USER, TextKey.NOVA_MSG_USER, "10:10:50"),
                        msg("m6", MessageSender.AGENT, TextKey.NOVA_MSG_AGENT, "10:12:28")
                    ),
                    pendingConfirmation = null,
                    spatialSlot = slotCenter
                ),
                AgentSession(
                    id = "agent_lyric_voice",
                    name = "Lyric-Voice",
                    roleTag = UiText.of(TextKey.ROLE_LYRIC),
                    projectId = PROJECT_SPATIAL,
                    projectName = spatial,
                    status = AgentStatus.COMPLETED,
                    progress = 1.0f,
                    currentStepIndex = 2,
                    steps = listOf(
                        step(0, TextKey.LYRIC_STEP_0, TextKey.LYRIC_STEP_0_DETAIL, StepState.COMPLETED),
                        step(1, TextKey.LYRIC_STEP_1, TextKey.LYRIC_STEP_1_DETAIL, StepState.COMPLETED),
                        step(2, TextKey.LYRIC_STEP_2, TextKey.LYRIC_STEP_2_DETAIL, StepState.COMPLETED)
                    ),
                    messages = listOf(msg("m7", MessageSender.AGENT, TextKey.LYRIC_MSG_AGENT, "10:11:55")),
                    pendingConfirmation = null,
                    spatialSlot = slotLeftMid
                ),
                AgentSession(
                    id = "agent_sentinel_qa",
                    name = "Sentinel-QA",
                    roleTag = UiText.of(TextKey.ROLE_SENTINEL),
                    projectId = PROJECT_QA,
                    projectName = qa,
                    status = AgentStatus.FAILED,
                    progress = 0.38f,
                    currentStepIndex = 1,
                    steps = listOf(
                        step(0, TextKey.SENTINEL_STEP_0, TextKey.SENTINEL_STEP_0_DETAIL, StepState.COMPLETED),
                        step(1, TextKey.SENTINEL_STEP_1, TextKey.SENTINEL_STEP_1_DETAIL, StepState.FAILED),
                        step(2, TextKey.SENTINEL_STEP_2, TextKey.SENTINEL_STEP_2_DETAIL, StepState.PENDING)
                    ),
                    messages = listOf(msg("m8", MessageSender.TOOL, TextKey.SENTINEL_MSG_TOOL, "10:12:12")),
                    pendingConfirmation = null,
                    spatialSlot = slotRightFar
                )
            )
        }
    }
}
