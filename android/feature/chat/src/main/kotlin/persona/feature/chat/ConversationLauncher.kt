package persona.feature.chat

import androidx.compose.runtime.*
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.res.stringResource
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import persona.core.contracts.ModelNames
import persona.core.contracts.ModelPick
import persona.core.contracts.Session
import persona.core.contracts.api.*
import persona.core.designsystem.ComposerMetaChip
import persona.core.designsystem.JAction
import persona.core.designsystem.JActionSheet
import persona.core.designsystem.LocalHubFeatures
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.operationFeedback
import persona.core.domain.models.ExecutionRules
import persona.core.domain.models.PersonaModelPanel

/** A saved id names its concrete canonical row first, then a folded alias or default row. */
internal fun listedAgentModel(models: List<AgentModel>, id: String): AgentModel? {
    if (id.isEmpty()) return null
    val concrete = models.filterNot(AgentModel::isDefault)
    return concrete.firstOrNull { it.id.equals(id, ignoreCase = true) }
        ?: concrete.firstOrNull { persona.core.domain.models.ModelPanel.isCurrentModel(it.id, it.resolved, id, it.aliases) }
        ?: models.firstOrNull { it.id.equals(id, ignoreCase = true) }
        ?: models.firstOrNull { persona.core.domain.models.ModelPanel.isCurrentModel(it.id, it.resolved, id, it.aliases) }
}

/** Optimistic server-synced pick held until authoritative session updates settle. */
internal data class DrawnConversationPick(
    val pick: ModelPick?,
    val rev: Long?,
)

/** Resolved presentation state for Brief/Board [ConversationLauncherChip]. */
internal data class ConversationLauncherState(
    val synced: Boolean,
    val activePick: ModelPick?,
    val defaultLauncher: String,
    val effectiveLauncher: String,
    val activeModel: String?,
    val overridden: Boolean,
    val showChip: Boolean,
)

/** Plans the next server [ModelPick] (or null to clear) for classic Brief/Board sheet taps. */
internal sealed interface ConversationLauncherAction {
    data object ClearToDefault : ConversationLauncherAction
    data class Persist(val pick: ModelPick) : ConversationLauncherAction
}

internal fun resolveConversationLauncherState(
    session: Session?,
    synced: Boolean,
    drawn: DrawnConversationPick?,
    isMain: Boolean,
    configuredLauncher: String?,
    sessionLauncher: String?,
    pagePickedLauncher: String?,
    pagePickedModel: String?,
    open: Boolean,
): ConversationLauncherState {
    val baseLauncher = (if (isMain) configuredLauncher ?: sessionLauncher else sessionLauncher ?: configuredLauncher)
        ?.takeIf(String::isNotBlank) ?: "claude"
    val activePick: ModelPick? = if (synced && session != null) {
        if (drawn != null && drawn.rev == session.rev) drawn.pick else session.modelPick
    } else {
        if (pagePickedLauncher != null || pagePickedModel != null) {
            ModelPick(launcher = pagePickedLauncher ?: baseLauncher, model = pagePickedModel)
        } else {
            null
        }
    }
    val effective = activePick?.launcher?.takeIf(String::isNotBlank) ?: baseLauncher
    val activeModel = activePick?.model?.takeIf(String::isNotBlank)
        ?: session?.requestedModel?.takeIf(String::isNotBlank)
    val overridden = if (synced) activePick != null else (pagePickedLauncher != null || pagePickedModel != null)
    val showChip = isMain || open || (synced && overridden)
    return ConversationLauncherState(
        synced = synced,
        activePick = activePick,
        defaultLauncher = baseLauncher,
        effectiveLauncher = effective,
        activeModel = activeModel,
        overridden = overridden,
        showChip = showChip,
    )
}

internal fun conversationLauncherChipModelText(
    modelId: String?,
    models: List<AgentModel>,
    synced: Boolean,
    fallbackSelected: String,
): String? {
    val id = modelId?.takeIf(String::isNotBlank) ?: return null
    val listed = listedAgentModel(models, id)
    if (listed != null) return listed.label
    val friendly = ModelNames.display(id).ifEmpty { id }
    return if (synced) friendly else fallbackSelected
}

internal fun planClearToDefault(): ConversationLauncherAction = ConversationLauncherAction.ClearToDefault

internal fun planSelectLauncher(launcher: String): ConversationLauncherAction =
    ConversationLauncherAction.Persist(ModelPick(launcher = launcher))

internal fun planSelectDefaultModel(state: ConversationLauncherState): ConversationLauncherAction =
    if (state.effectiveLauncher == state.defaultLauncher) {
        ConversationLauncherAction.ClearToDefault
    } else {
        ConversationLauncherAction.Persist(ModelPick(launcher = state.effectiveLauncher))
    }

internal fun planSelectModel(state: ConversationLauncherState, modelId: String): ConversationLauncherAction =
    ConversationLauncherAction.Persist(
        ModelPick(
            launcher = state.effectiveLauncher,
            model = modelId,
            effort = state.activePick?.effort,
            runtime = state.activePick?.runtime,
            channel = state.activePick?.channel,
        ),
    )

/**
 * An existing Persona conversation's launcher/model chip in Brief and Board.
 * Syncs with `session.modelPick` via `PUT`/`DELETE .../model` when the hub advertises `assistant_model_pick`
 * (superseding #15265), opens [SimpleModelSheet] when the hub exposes `/api/v1/execution/catalog`, and falls back
 * cleanly to the classic launcher/model sheet on older hubs or when "All models and providers" is tapped.
 */
@Composable
internal fun ConversationLauncherChip(
    api: AssistantManagement,
    machineId: String,
    sessionId: String,
    sessionLauncher: String?,
    pickedLauncher: String?,
    pickedModel: String?,
    openRequested: Boolean = false,
    onOpenHandled: () -> Unit = {},
    session: Session? = null,
    execution: ExecutionConfig? = null,
    enabled: Boolean = true,
    clearRequested: Boolean = false,
    onClearHandled: () -> Unit = {},
    onOverlay: (Boolean) -> Unit = {},
    onNotice: (String) -> Unit = {},
    onSynced: () -> Unit = {},
    onPick: (launcher: String?, model: String?) -> Unit,
) {
    val res = LocalResources.current
    val scope = rememberCoroutineScope()
    val features = LocalHubFeatures.current
    val synced = PersonaModelPanel.MODEL_PICK in features && session != null

    var open by remember { mutableStateOf(false) }
    var forceClassic by remember { mutableStateOf(false) }
    var drawn by remember(session?.key) { mutableStateOf<DrawnConversationPick?>(null) }
    var saving by remember(session?.key) { mutableStateOf(false) }

    LaunchedEffect(open) {
        onOverlay(open)
        if (!open) forceClassic = false
    }
    DisposableEffect(Unit) { onDispose { onOverlay(false) } }
    LaunchedEffect(openRequested) {
        if (openRequested) {
            open = true
            onOpenHandled()
        }
    }
    LaunchedEffect(session?.rev, session?.modelPick) {
        val optimistic = drawn ?: return@LaunchedEffect
        if (session == null || session.rev != optimistic.rev || session.modelPick == optimistic.pick) {
            drawn = null
        }
    }

    var config by remember(api) { mutableStateOf<AssistantConfig?>(null) }
    var launchers by remember(api, machineId) { mutableStateOf<List<AgentLauncher>?>(null) }
    var launchersFailed by remember(api, machineId) { mutableStateOf(false) }
    var models by remember(api, machineId) { mutableStateOf<LauncherModels?>(null) }
    var modelsLoading by remember(api, machineId) { mutableStateOf(false) }
    var modelsFailed by remember(api, machineId) { mutableStateOf(false) }
    var modelsForLauncher by remember(api, machineId) { mutableStateOf<String?>(null) }

    val main = config?.main == sessionId
    val configured = config?.launcher?.takeIf(String::isNotBlank)
    val state = resolveConversationLauncherState(
        session = session,
        synced = synced,
        drawn = drawn,
        isMain = main,
        configuredLauncher = configured,
        sessionLauncher = sessionLauncher,
        pagePickedLauncher = pickedLauncher,
        pagePickedModel = pickedModel,
        open = open,
    )
    val effective = state.effectiveLauncher

    val executionCatalog = rememberExecutionCatalog(execution, machineId, enabled = open && execution != null)
    val recommended = remember(executionCatalog) { ExecutionRules.recommendedPicks(executionCatalog) }

    LaunchedEffect(open, api, machineId) {
        try { config = api.config() } catch (cancelled: CancellationException) { throw cancelled } catch (_: Exception) { }
        if (!open) return@LaunchedEffect
        launchers = null
        launchersFailed = false
        try { launchers = api.assistantLaunchers(machineId) }
        catch (cancelled: CancellationException) { throw cancelled }
        catch (_: Exception) { launchersFailed = true }
    }
    LaunchedEffect(open, api, machineId, effective, state.activeModel) {
        if (!open && state.activeModel == null) return@LaunchedEffect
        if (modelsForLauncher == effective && models != null && !open) return@LaunchedEffect
        if (modelsForLauncher != effective) models = null
        modelsLoading = true
        modelsFailed = false
        try {
            models = api.launcherModels(machineId, effective)
            modelsForLauncher = effective
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            modelsFailed = true
        }
        modelsLoading = false
    }

    suspend fun persistPick(pick: ModelPick?): Boolean {
        val currentSession = session ?: return false
        if (!synced || saving) return false
        val before = drawn
        drawn = DrawnConversationPick(pick, currentSession.rev)
        saving = true
        return try {
            val saved = if (pick == null) {
                api.clearModelPick(currentSession.key)
                null
            } else {
                api.setModelPick(currentSession.key, pick)
            }
            drawn = DrawnConversationPick(saved, currentSession.rev)
            onSynced()
            true
        } catch (cancelled: CancellationException) {
            drawn = before
            throw cancelled
        } catch (error: Exception) {
            drawn = before
            onNotice(operationFeedback(error).text.resolve(res))
            false
        } finally {
            saving = false
        }
    }

    fun applyClassicAction(action: ConversationLauncherAction) {
        if (!synced) {
            when (action) {
                ConversationLauncherAction.ClearToDefault -> onPick(null, null)
                is ConversationLauncherAction.Persist -> onPick(action.pick.launcher, action.pick.model)
            }
            return
        }
        if (saving) return
        val target = when (action) {
            ConversationLauncherAction.ClearToDefault -> null
            is ConversationLauncherAction.Persist -> action.pick
        }
        scope.launch { persistPick(target) }
    }

    LaunchedEffect(clearRequested) {
        if (clearRequested) {
            onClearHandled()
            if (synced) persistPick(null) else onPick(null, null)
        }
    }

    if (!state.showChip) return

    val defaultLabel = stringResource(R.string.chat_conversation_launcher_default_named, effective)
    val pickedModelLabel = conversationLauncherChipModelText(
        modelId = state.activeModel,
        models = models?.models.orEmpty(),
        synced = synced,
        fallbackSelected = stringResource(R.string.chat_conversation_model_selected),
    )
    val label = if (state.overridden) listOfNotNull(effective, pickedModelLabel).joinToString(" · ") else defaultLabel
    ComposerMetaChip(
        text = label,
        icon = PersonaIcons.model,
        selected = state.overridden,
        dropdown = true,
        onClick = if (enabled && !saving) ({ open = true }) else null,
    )
    if (!open) return

    if (executionCatalog != null && recommended.isNotEmpty() && !forceClassic) {
        SimpleModelSheet(
            catalog = executionCatalog,
            picks = recommended,
            machine = machineId,
            current = state.activePick ?: ModelPick(launcher = effective, model = state.activeModel),
            keptSession = if (synced) session else null,
            management = api,
            execution = execution,
            onApply = { pick ->
                if (synced) {
                    persistPick(pick)
                } else {
                    onPick(pick.launcher, pick.model)
                    true
                }
            },
            onRestored = { restored ->
                if (synced) {
                    drawn = DrawnConversationPick(restored, session?.rev)
                    onSynced()
                } else {
                    onPick(restored.launcher, restored.model)
                }
            },
            onNotice = onNotice,
            onMore = { forceClassic = true },
            onDismiss = { open = false },
        )
        return
    }

    val launcherSection = stringResource(R.string.chat_conversation_launcher_section)
    val modelSection = stringResource(R.string.chat_conversation_model_section)
    val useDefault = stringResource(R.string.chat_conversation_launcher_default)
    val launchersLoading = stringResource(R.string.chat_conversation_launchers_loading)
    val launchersFailedLabel = stringResource(R.string.chat_conversation_launchers_failed)
    val noLaunchers = stringResource(R.string.chat_conversation_launchers_none)
    val defaultModel = stringResource(R.string.chat_conversation_model_default)
    val modelsLoadingLabel = stringResource(R.string.chat_conversation_models_loading)
    val modelsFailedLabel = stringResource(R.string.chat_conversation_models_failed)
    val modelsUnavailable = stringResource(R.string.chat_conversation_models_unavailable)
    val listedMatch = state.activeModel?.let { listedAgentModel(models?.models.orEmpty(), it) }
    val pickedLauncherName = if (synced) state.activePick?.launcher else pickedLauncher

    val actions = buildList {
        add(JAction(useDefault, section = launcherSection, checked = !state.overridden) {
            applyClassicAction(planClearToDefault())
        })
        when {
            launchers == null -> add(JAction(if (launchersFailed) launchersFailedLabel else launchersLoading, enabled = false) {})
            launchers.orEmpty().isEmpty() -> add(JAction(noLaunchers, enabled = false) {})
            else -> launchers.orEmpty().forEach { launcher ->
                val text = listOfNotNull(launcher.name, launcherModel(launcher)).joinToString(" · ")
                add(JAction(text, checked = launcher.name == pickedLauncherName) {
                    applyClassicAction(planSelectLauncher(launcher.name))
                })
            }
        }
        add(JAction(defaultModel, section = modelSection, checked = state.activeModel == null) {
            applyClassicAction(planSelectDefaultModel(state))
        })
        if (synced && state.activeModel != null && listedMatch == null) {
            add(JAction(state.activeModel, checked = true, enabled = false) {})
        }
        when {
            modelsLoading -> add(JAction(modelsLoadingLabel, enabled = false) {})
            modelsFailed -> add(JAction(modelsFailedLabel, enabled = false) {})
            models == null -> add(JAction(modelsUnavailable, enabled = false) {})
            else -> models?.models?.filterNot(AgentModel::isDefault).orEmpty().forEach { model ->
                add(JAction(model.label, checked = listedMatch == model) {
                    applyClassicAction(planSelectModel(state, model.id))
                })
            }
        }
    }
    JActionSheet(
        actions,
        onDismiss = { open = false },
        title = stringResource(R.string.chat_conversation_launcher_title),
        note = stringResource(R.string.chat_conversation_launcher_note),
    )
}

/** Compact bridge called from ChatPage so Brief/Board wires server model_pick + 4D SimpleModelSheet without growing ChatPage. */
@Composable
internal fun ChatAssistantLauncherChip(
    api: AssistantManagement,
    execution: ExecutionConfig?,
    session: Session?,
    machineId: String,
    sessionId: String,
    pickedLauncher: String?,
    pickedModel: String?,
    enabled: Boolean,
    openRequested: Boolean,
    onOpenHandled: () -> Unit,
    clearRequested: Boolean,
    onClearHandled: () -> Unit,
    onOverlay: (Boolean) -> Unit,
    onNotice: (String) -> Unit,
    onSynced: () -> Unit,
    onPick: (launcher: String?, model: String?) -> Unit,
) {
    ConversationLauncherChip(
        api = api,
        machineId = machineId,
        sessionId = sessionId,
        sessionLauncher = session?.launcher,
        pickedLauncher = pickedLauncher,
        pickedModel = pickedModel,
        openRequested = openRequested,
        onOpenHandled = onOpenHandled,
        session = session,
        execution = execution,
        enabled = enabled,
        clearRequested = clearRequested,
        onClearHandled = onClearHandled,
        onOverlay = onOverlay,
        onNotice = onNotice,
        onSynced = onSynced,
        onPick = onPick,
    )
}
