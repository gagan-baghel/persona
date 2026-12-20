package persona.feature.settings

import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import android.content.res.Resources
import persona.core.contracts.Machine
import persona.core.contracts.ModelProfileChangedEvent
import persona.core.contracts.ServerEvent
import persona.core.contracts.api.AssistantManagement
import persona.core.contracts.api.AssistantRepository
import persona.core.contracts.api.ExecutionConfig
import persona.core.contracts.api.ManagerRoster
import persona.core.contracts.api.ModelConfiguration
import persona.core.contracts.api.ModelPurpose
import persona.core.contracts.api.ProviderSetup
import persona.core.contracts.generated.ModelInheritanceKind
import persona.core.designsystem.*
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.icons.PhIcons
import persona.core.domain.models.ModelPanel
import persona.core.domain.models.ModelVariantGroups
import persona.core.domain.models.OrchestratorModelLogic
import persona.core.navigation.LocalDetailKey
import persona.core.navigation.ModelPurposeRoute
import kotlinx.coroutines.launch
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.collect
import kotlinx.coroutines.flow.filterIsInstance

/**
 * Settings › Model configuration (docs/assistant/model-config.md): each AI use of the hub with what is in effect for it. The hub owns the
 * catalog; a row opens that use's page. The current assistant's (docs/assistant/managers.md "Clients"): another one current, the
 * page reads that one's.
 */
@Composable
internal fun ModelConfigurationPage(
    models: ModelConfiguration?, onBack: () -> Unit, onPurpose: (String, String) -> Unit,
    providers: ProviderSetup? = null, onProviders: (() -> Unit)? = null,
    machines: List<Machine> = emptyList(),
    execution: ExecutionConfig? = null,
    assistant: AssistantRepository? = null,
    assistantManagement: AssistantManagement? = null,
    events: Flow<ServerEvent>? = null,
) {
    val owner = currentAssistant().id.ifBlank { ManagerRoster.ASSISTANT_MANAGER }
    val default = LocalManagerRoster.current?.defaultManagerId
    val snapshot = assistant?.assistant?.collectAsState()?.value
    val rolesEnabled = snapshot?.managerId == owner && snapshot.collaborationRoles == true
    val rolesApi = remember(assistantManagement, owner, rolesEnabled) {
        assistantManagement?.takeIf { rolesEnabled }?.forManager(owner)
    }
    key(models, owner) {
        ModelConfigurationDetails(models, onBack, { onPurpose(it, owner) },
            remember(providers, owner, default) { providers?.namingOwner(owner, default) }, owner, onProviders, machines,
            remember(execution, owner, default) { execution?.namingOwner(owner, default) }, rolesApi, events)
    }
}

@Composable
private fun ModelConfigurationDetails(models: ModelConfiguration?, onBack: () -> Unit, onPurpose: (String) -> Unit,
    providers: ProviderSetup?, owner: String, onProviders: (() -> Unit)?, machines: List<Machine>,
    execution: ExecutionConfig?, rolesApi: AssistantManagement?, events: Flow<ServerEvent>?) {
    if (models == null) {
        JListPage(title = stringResource(R.string.settings_home_models), onBack = onBack) {
            item { JNotice(stringResource(R.string.settings_src_model_demo)) }
            onProviders?.let { open ->
                item { JSectionHeader(stringResource(R.string.settings_pedit_advanced)) }
                item { JGroupItem(GroupPosition.Single) { JRow(stringResource(R.string.settings_providers_title), onClick = open) } }
            }
        }
        return
    }
    val default = LocalManagerRoster.current?.defaultManagerId
    val scopedModels = remember(models, owner, default) { models.namingOwner(owner, default) }
    val writeModels = remember(models, owner) { models.forManager(owner) }
    val scopedProviders = remember(providers, owner, default) { providers?.namingOwner(owner, default) }
    val model = remember(scopedModels, writeModels) { ModelCatalogModel(scopedModels, writeModels) }
    val profilesModel = remember(scopedModels) { ModelProfilesModel(scopedModels) }
    val state by model.state.collectAsState()
    val profilesState by profilesModel.state.collectAsState()
    val rolesModel = remember(rolesApi) { rolesApi?.let(::CollaborationRolesModel) }
    val rolesState = rolesModel?.state?.collectAsState()?.value
    val rolesScope = if (rolesModel != null) rememberCoroutineScope() else null
    var roleEditor by remember(rolesModel) { mutableStateOf<RoleEditorSession?>(null) }
    val scope = rememberCoroutineScope()
    val feedback = LocalAppFeedback.current
    val res = LocalResources.current
    var query by remember { mutableStateOf("") }
    var advancedOverridesOpen by rememberSaveable(owner) { mutableStateOf(false) }
    var advanced by rememberSaveable { mutableStateOf(false) }
    var selectedProfileId by rememberSaveable(owner) { mutableStateOf<String?>(null) }
    var creatingProfile by rememberSaveable(owner) { mutableStateOf(false) }
    // "New model provider" opens over this page (`debug.newProvider` opens it for captures).
    var adding by remember { mutableStateOf<String?>(if (providers != null) NewProviderPreview.take() else null) }
    var executionSubpage by rememberSaveable(owner) { mutableStateOf<String?>(null) }
    // Switch all models (docs/assistant/model-config.md): its revision is always the catalog's latest, and a conflict reloads it.
    // It always names its assistant, the default one included: the hub relays a model write (the switch, its preview,
    // Undo) only to the Manager a request names, as the web client does (server/internal/hub/assistant_models.go).
    val switchAll = remember(model, models, owner) {
        ModelSwitchAllModel(models.forManager(owner), { model.state.value.catalog?.overridesRevision }, { model.load() })
    }
    val switchAllState by switchAll.state.collectAsState()
    // The entry says how many directions and conversations are pinned (a switch leaves them alone); read once it can show.
    val switchAllOffered = model.state.collectAsState().value.catalog?.switchAll == true
    LaunchedEffect(switchAll, switchAllOffered) { if (switchAllOffered) switchAll.loadPins() }
    var switchingAll by rememberSaveable(owner) { mutableStateOf(false) }
    var pendingChannel by remember(owner) { mutableStateOf<String?>(null) }
    LaunchedEffect(execution, owner) {
        val requested = ExecutionChannelNavigation.take()
        if (requested != null && execution != null) {
            pendingChannel = requested
            executionSubpage = "channels"
        }
    }
    LaunchedEffect(model, profilesModel) {
        val _ = launch { model.load() }
        val _ = launch { val _ = profilesModel.load() }
    }
    LaunchedEffect(rolesModel, events, default) {
        if (rolesModel != null) {
            launch { rolesModel.load() }
            events?.filterIsInstance<ModelProfileChangedEvent>()?.collect { event ->
                val eventOwner = event.manager?.takeIf(String::isNotBlank) ?: default ?: ManagerRoster.ASSISTANT_MANAGER
                if (eventOwner == owner) rolesModel.load()
            }
        }
    }
    if (switchingAll) {
        ModelSwitchAllPage(switchAll, onBack = { switchingAll = false }, writeScope = scope)
        return
    }
    if (executionSubpage == "runtimes" && execution != null) {
        RuntimesPage(execution = execution, onBack = { executionSubpage = null }, owner = owner)
        return
    }
    if (executionSubpage == "discovered" && execution != null) {
        DiscoveredToolsPage(
            execution = execution,
            onBack = {
                executionSubpage = null
                scope.launch { model.load() }
            },
            owner = owner,
        )
        return
    }
    if (executionSubpage == "channels" && execution != null) {
        ExecutionChannelsScreen(
            execution = execution,
            machines = machines,
            onBack = { executionSubpage = null; pendingChannel = null },
            owner = owner,
            initialChannel = pendingChannel,
            onInitialChannelConsumed = { pendingChannel = null },
        )
        return
    }
    if (adding != null && providers != null) {
        NewProviderPage(providers, onBack = { adding = null }, onSaved = { adding = null; val _ = scope.launch { model.load() } },
            preferPreset = adding == "preset", manager = owner, machines = machines)
        return
    }
    val profilesView = profilesState.view
    val activeProfile = profilesView?.active?.takeIf(String::isNotBlank)?.let { activeId ->
        profilesView.profiles.firstOrNull { it.id == activeId }
    }
    if (creatingProfile || (selectedProfileId != null && profilesView?.profiles?.any { it.id == selectedProfileId } == true)) {
        ModelProfileFlowHost(
            profilesModel = profilesModel,
            catalogModel = model,
            profilesState = profilesState,
            catalog = state.catalog,
            scopedModels = scopedModels,
            scopedProviders = scopedProviders,
            owner = owner,
            creatingProfile = creatingProfile,
            onCloseCreate = { creatingProfile = false },
            selectedProfileId = selectedProfileId,
            onClearSelected = { selectedProfileId = null },
        )
        return
    }
    val catalog = state.catalog
    val inheritanceView = remember(catalog, query, res) { catalog?.let { buildInheritanceView(res, it, query) } }
    val groups = if (inheritanceView == null) catalog?.let { modelPurposeGroups(res, it.purposes, it.providers, query) }.orEmpty() else emptyList()
    val detail = LocalDetailKey.current
    val selectedPurposeId = (detail as? ModelPurposeRoute)?.takeIf { it.manager == owner }?.purposeId
    val refreshing = (state.loading || profilesState.loading || rolesState?.loading == true) &&
        (catalog != null || profilesState.view != null)
    val defaultRoleId = rolesState?.view?.effectiveDefaultRole?.takeIf(String::isNotBlank)
    val rolesOwnDispatch = defaultRoleId != null
    val defaultRoleLabel = defaultRoleId?.let { "@$it" }
    fun refreshAll() {
        scope.launch {
            launch { model.load() }
            launch { profilesModel.load() }
        }
        if (rolesModel != null) rolesScope?.launch { rolesModel.load() }
    }
    fun onResetScope(resetScope: persona.core.contracts.generated.ModelOverrideScope, key: String, target: ModelPurpose?) {
        scope.launch {
            model.resetOverrides(res, resetScope, key, target)?.let { notice ->
                feedback?.notice(notice.resolve(res))
            }
        }
    }
    fun onUndoReset() {
        scope.launch {
            model.undoOverrideReset()?.let { notice ->
                feedback?.notice(notice.resolve(res))
            }
        }
    }
    JListPage(title = stringResource(R.string.settings_src_model_title), onBack = onBack, refreshing = refreshing, onRefresh = ::refreshAll,
        actions = {
            JIconButton(PersonaIcons.retry, stringResource(R.string.settings_src_refresh), ::refreshAll, enabled = !state.loading && !profilesState.loading)
        }) {
        item("manager") { ModelConfigurationOwner(owner) }
        item("search") {
            JSearchField(query, { next ->
                if (next.isNotBlank() && query.isBlank()) advancedOverridesOpen = true
                query = next
                if (next.isNotBlank() && catalog != null) {
                    val preview = buildInheritanceView(res, catalog, next)
                    if (preview != null && preview.independent.isNotEmpty()) advanced = true
                }
            }, stringResource(R.string.settings_src_model_search), Modifier.padding(top = Tokens.Space.s))
        }
        if (catalog != null && query.isBlank()) {
            if (inheritanceView != null) {
                everydayInheritanceSection(
                    res = res,
                    catalog = catalog,
                    rolesOwnDispatch = rolesOwnDispatch,
                    defaultRoleLabel = defaultRoleLabel,
                    onOpenDefaultRole = defaultRoleId?.let { roleId ->
                        rolesState?.view?.let { view -> { roleEditor = view.openEditor(roleId); rolesModel?.clearError() } }
                    },
                    busyResetKey = state.busyResetKey,
                    onOpenPurpose = onPurpose,
                    onResetScope = ::onResetScope,
                )
                if (!advancedOverridesOpen) {
                    overrideResetBanners(
                        res = res,
                        purposes = catalog.purposes,
                        resetError = state.resetError,
                        resetConflict = state.resetConflict,
                        resetFeedback = state.resetFeedback,
                        busyResetKey = state.busyResetKey,
                        onRefresh = ::refreshAll,
                        onUndo = ::onUndoReset,
                        onDismissFeedback = model::dismissResetFeedback,
                        keyPrefix = "overview",
                    )
                }
            } else {
                effectiveOverviewSection(
                    res = res,
                    catalog = catalog,
                    activeProfile = activeProfile,
                    roleDispatchSupported = rolesOwnDispatch,
                    resettingPurposeId = state.resettingPurposeId,
                    onResetOverride = { purpose ->
                        scope.launch {
                            if (model.resetOverride(purpose)) {
                                feedback?.notice(res.getString(R.string.settings_src_model_pinned_reset_done, purpose.displayName))
                            }
                        }
                    },
                )
            }
            if (catalog.switchAll && !catalog.overridesRevision.isNullOrBlank()) {
                switchAllEntry(switchAllState, onOpen = { switchingAll = true }, onUndo = { scope.launch { switchAll.undo() } })
            }
            if (rolesState != null && rolesScope != null) {
                collaborationRolesSection(
                    state = rolesState,
                    providers = catalog.providers,
                    onOpen = { roleEditor = it; rolesModel.clearError() },
                    onReload = { rolesScope.launch { rolesModel.load() } },
                )
            }
        }
        modelProfilesSection(
            res = res,
            state = profilesState,
            query = query,
            onSelect = { profile ->
                profilesModel.clearErrors()
                selectedProfileId = profile.id
            },
            onRollback = {
                scope.launch {
                    if (profilesModel.rollback()) {
                        feedback?.notice(res.getString(R.string.settings_model_profiles_rolled_back))
                        model.load()
                    }
                }
            },
            onRetry = { scope.launch { profilesModel.load() } },
            onCreate = {
                profilesModel.clearErrors()
                creatingProfile = true
            },
            onDeactivate = {
                scope.launch {
                    if (profilesModel.deactivate()) {
                        feedback?.notice(res.getString(R.string.settings_model_profiles_deactivated))
                        model.load()
                    }
                }
            },
        )
        when {
            state.unsupported -> item("unsupported") {
                JNotice(stringResource(R.string.settings_src_model_unsupported), Modifier.padding(top = Tokens.Space.m), status = Status.NeedsYou)
            }
            state.error != null -> item("error") {
                JNotice(state.error?.text().orEmpty(), Modifier.padding(top = Tokens.Space.m), status = Status.NeedsYou,
                    actionLabel = stringResource(R.string.settings_src_retry), onAction = { scope.launch { model.load() } })
            }
        }
        if (catalog == null && state.loading) item("loading") { JLoading() }
        val noMatches = catalog != null && (if (inheritanceView != null) {
            if (query.isBlank()) catalog.purposes.isEmpty() else !inheritanceView.hasMatches
        } else {
            groups.isEmpty()
        })
        if (noMatches) item("empty") {
            JEmptyState(stringResource(if (query.isBlank()) R.string.settings_src_model_none else R.string.settings_src_model_no_match), stringResource(R.string.settings_src_model_no_match_hint), icon = PersonaIcons.search)
        }
        if (catalog != null && !noMatches) {
            if (inheritanceView != null) {
                advancedOverridesSection(
                    res = res,
                    catalog = catalog,
                    view = inheritanceView,
                    open = advancedOverridesOpen,
                    onToggle = { advancedOverridesOpen = !advancedOverridesOpen },
                    query = query,
                    selectedPurposeId = selectedPurposeId,
                    busyResetKey = state.busyResetKey,
                    resetError = state.resetError,
                    resetConflict = state.resetConflict,
                    resetFeedback = state.resetFeedback,
                    onRefresh = ::refreshAll,
                    onUndo = ::onUndoReset,
                    onDismissFeedback = model::dismissResetFeedback,
                    onOpenPurpose = onPurpose,
                    onResetScope = ::onResetScope,
                )
            } else {
                groups.forEach { (group, purposes) ->
                    item("group-$group") { JSectionHeader(group, count = purposes.size) }
                    itemsIndexed(purposes, key = { _, it -> "purpose-${it.id}" }) { index, purpose ->
                        JGroupItem(GroupPosition.of(index, purposes.size)) {
                            JRow(purpose.displayName, subtitle = purposeSubtitle(res, purpose, catalog), subtitleLines = purposeSubtitleLines(purpose),
                                selected = detail == ModelPurposeRoute(purpose.id, owner), onClick = { onPurpose(purpose.id) })
                        }
                    }
                }
            }
        }
        item("advanced") {
            JSectionHeader(stringResource(R.string.settings_pedit_advanced), Modifier.heightIn(min = Tokens.MinTouch.android),
                leading = { JIcon(if (advanced) PersonaIcons.collapse else PersonaIcons.expand, null, decorative = true) },
                open = advanced, onClick = { advanced = !advanced })
        }
        if (advanced) {
            if (catalog != null && inheritanceView != null && inheritanceView.independent.isNotEmpty()) {
                independentReviewSection(
                    res = res,
                    independent = inheritanceView.independent,
                    purposes = catalog.purposes,
                    providers = catalog.providers,
                    selectedPurposeId = selectedPurposeId,
                    onOpenPurpose = onPurpose,
                )
            }
            val entries = listOfNotNull(
                onProviders?.let { R.string.settings_providers_title to it },
                providers?.let { R.string.settings_model_add_provider to { adding = "manual" } },
                execution?.let { R.string.settings_execution_discovered_title to { executionSubpage = "discovered" } },
                execution?.let { R.string.settings_execution_runtimes_title to { executionSubpage = "runtimes" } },
                execution?.let { R.string.settings_execution_channels_title to { executionSubpage = "channels" } },
            )
            itemsIndexed(entries, key = { _, entry -> "advanced-${entry.first}" }) { index, (title, action) ->
                JGroupItem(GroupPosition.of(index, entries.size)) {
                    JRow(stringResource(title), onClick = action)
                }
            }
            item("how-models-run") {
                JGroupItem(GroupPosition.Single, Modifier.padding(top = Tokens.Space.m)) {
                    JRow(stringResource(R.string.settings_model_how_runs),
                        subtitle = stringResource(R.string.settings_model_how_runs_detail), subtitleLines = Int.MAX_VALUE,
                        leadingIcon = PersonaIcons.run, chevron = false)
                }
            }
            item("advanced-note") {
                SettingsCaption(stringResource(R.string.settings_src_model_caption),
                    Modifier.padding(horizontal = rowPadding, vertical = Tokens.Space.s))
            }
        }
    }
    val editor = roleEditor
    if (editor != null && rolesModel != null && rolesState != null && rolesScope != null && catalog != null) {
        val binding = RoleBindingCatalog(catalog.providers, scopedModels, scopedProviders,
            catalog.purposes.firstOrNull { it.id == "agent.new" }?.machineId)
        CollaborationRoleEditor(
            editor = editor,
            state = rolesState,
            binding = binding,
            onSave = { draft -> rolesScope.launch {
                if (rolesModel.save(editor, draft)) {
                    roleEditor = null
                    feedback?.notice(res.getString(R.string.settings_roles_saved))
                    launch { model.load() }
                    launch { profilesModel.load() }
                }
            } },
            onDelete = { rolesScope.launch {
                if (rolesModel.delete(editor)) {
                    roleEditor = null
                    feedback?.notice(res.getString(R.string.settings_roles_deleted))
                    launch { model.load() }
                    launch { profilesModel.load() }
                }
            } },
            onReload = { rolesScope.launch {
                val fresh = rolesModel.load() ?: return@launch
                roleEditor = if (editor.id == null || editor.id in fresh.roles) fresh.openEditor(editor.id) else null
            } },
            onClose = { roleEditor = null; rolesModel.clearError() },
        )
    }
}

/** One AI use: what is in effect, and its own provider, model and effort (blank: inherit). */
@Composable
fun ModelPurposePage(models: ModelConfiguration?, purposeId: String, onBack: () -> Unit, providers: ProviderSetup? = null, manager: String? = null,
    machines: List<Machine> = emptyList(), onOpenOrigin: ((String) -> Unit)? = null) {
    val owner = manager?.takeIf(String::isNotBlank) ?: LocalManagerRoster.current?.defaultManagerId
        ?: persona.core.contracts.api.ManagerRoster.ASSISTANT_MANAGER
    val default = LocalManagerRoster.current?.defaultManagerId
    key(models, purposeId, owner) {
        ModelPurposeDetails(models, purposeId, onBack, remember(providers, owner, default) { providers?.namingOwner(owner, default) }, owner, machines, onOpenOrigin)
    }
}

@Composable
private fun ModelPurposeDetails(models: ModelConfiguration?, purposeId: String, onBack: () -> Unit, providers: ProviderSetup?, owner: String,
    machines: List<Machine>, onOpenOrigin: ((String) -> Unit)?) {
    if (models == null) {
        JListPage(title = stringResource(R.string.settings_src_model_title), onBack = onBack) { item { JNotice(stringResource(R.string.settings_src_model_demo)) } }
        return
    }
    val default = LocalManagerRoster.current?.defaultManagerId
    val model = remember(models, purposeId, owner, default, providers) {
        ModelPurposeModel(models.namingOwner(owner, default), purposeId, providers)
    }
    val state by model.state.collectAsState()
    val scope = rememberCoroutineScope()
    val feedback = LocalAppFeedback.current
    val res = LocalResources.current
    var choosingProvider by remember { mutableStateOf(false) }
    var choosingEffort by remember { mutableStateOf(false) }
    var choosingPermissionMode by remember { mutableStateOf(false) }
    var pickingModel by remember { mutableStateOf(false) }
    var adding by remember { mutableStateOf(false) }
    var requestedOpen by rememberSaveable { mutableStateOf(false) }
    LaunchedEffect(model) { model.load() }
    LaunchedEffect(model, state.listProvider) { model.loadModels() }
    if (adding && providers != null) {
        // A provider added from here is picked for this use (the edit is kept; saving is still the user's).
        NewProviderPage(providers, onBack = { adding = false }, onSaved = { id -> adding = false; scope.launch { model.providerAdded(id) } }, manager = owner,
            machines = machines)
        return
    }
    fun save(restore: Boolean) {
        scope.launch { model.save(restore)?.let { notice -> feedback?.notice(notice.resolve(res)); onBack() } }
    }
    val purpose = state.purpose
    JListPage(title = purpose?.displayName ?: stringResource(R.string.settings_src_model_title), onBack = onBack, largeTitle = false, bottomBar = if (purpose == null) null else ({
        Row(Modifier.fillMaxWidth().padding(horizontal = pagePadding, vertical = Tokens.Space.s)) {
            JButton(stringResource(R.string.settings_src_save), { save(false) }, Modifier.fillMaxWidth(), loading = state.busy,
                enabled = !state.busy && !state.conflict && !state.invalidModelDraft && !state.orchestratorProblem && !(state.candidateChanged && state.candidateProblem != null))
        }
    })) {
        item("manager") { ModelConfigurationOwner(owner) }
        if (purpose == null && state.busy) item("loading") { JLoading() }
        // what the purpose is for, under its name (#5086); a task's, an extension's and an older hub's have none
        purpose?.about?.let { about ->
            item("about") { SettingsCaption(about, Modifier.padding(horizontal = rowPadding, vertical = Tokens.Space.s).testTag("model-purpose-about")) }
        }
        if (purpose != null) {
            effective(res, purpose, state, onOpenOrigin)
            extensionCandidates(state, requestedOpen, onRequested = { requestedOpen = !requestedOpen },
                onEdit = { model.edit(state.draft.copy(candidates = it)) })
            form(res, purpose, state, onProvider = { choosingProvider = true }, onEffort = { choosingEffort = true },
                onPermissionMode = { choosingPermissionMode = true }, onEdit = model::edit, onRestore = { save(true) },
                onPickModel = { pickingModel = true }, onRetryModels = { scope.launch { model.loadModels(refresh = true) } },
                onOpenOrigin = onOpenOrigin)
        }
        state.error?.let { error ->
            item("error") {
                Column(Modifier.padding(top = Tokens.Space.m), verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                    JInlineStatus(error.text(), tone = InlineTone.Failed)
                    if (state.conflict || purpose == null) JButton(stringResource(if (state.conflict) R.string.settings_src_model_reload else R.string.settings_src_retry),
                        { scope.launch { model.load() } }, Modifier.fillMaxWidth(), kind = JButtonKind.Secondary, enabled = !state.busy)
                }
            }
        }
    }
    val modelList = state.modelList
    if (pickingModel && modelList != null && modelList.locked == null) {
        val provider = state.provider?.displayName.orEmpty()
        val isApi = state.provider?.kind == "api"
        val machine = modelList.machine.ifBlank { null }
        val inherit = state.draft.provider.isEmpty()
        JModelSheet(
            note = when {
                isApi -> stringResource(R.string.settings_src_model_sheet_note_api, provider)
                machine == null && inherit -> stringResource(R.string.settings_src_model_sheet_note_inherit, provider)
                machine == null -> stringResource(R.string.settings_src_model_sheet_note_default, provider)
                inherit -> stringResource(R.string.settings_src_model_sheet_note_inherit_from, provider, machine)
                else -> stringResource(R.string.settings_src_model_sheet_note_default_from, provider, machine)
            },
            models = modelList.models, selected = state.draft.model, defaultDetail = state.defaultModelDetail,
            loading = state.models.loading, error = state.models.error?.text(),
            onPick = { model.edit(state.draftPickingModel(it)) }, onRefresh = { scope.launch { model.loadModels(refresh = true) } },
            onDismiss = { pickingModel = false }, custom = true,
            acceptsCustomId = { ModelPanel.typedModelId(it) != null },
            suggestCustomId = { ModelPanel.suggestModelId(it, modelList.models) },
            foldVariants = true,
        )
    }
    if (choosingProvider && purpose != null) JActionSheet(providerOptions(res, purpose, state.detail?.providers.orEmpty(), state.draft.provider).map { option ->
        JAction(option.label, checked = option.id == state.draft.provider, onClick = { model.edit(state.draft.choosingProvider(option.id)) })
    } + listOfNotNull(providers?.let {
        JAction(stringResource(R.string.settings_src_provider_new_more), icon = PhIcons.Plus, separatorBefore = true, onClick = { adding = true })
    }), { choosingProvider = false }, title = stringResource(R.string.settings_src_model_provider), multilineActions = true)
    if (choosingEffort && purpose != null && showsEffort(purpose, state.provider, isOrchestrator = state.isOrchestratorActive)) {
        val binding = state.launcherBinding
        val effectiveModelId = state.draft.model.trim().ifEmpty {
            if (state.draft.provider.isEmpty() || state.draft.provider == purpose.effectiveResolved?.provider) {
                purpose.effectiveResolved?.model ?: purpose.effective.model.orEmpty()
            } else {
                ""
            }
        }
        val sameResolvedTarget =
            (state.draft.provider.isEmpty() || state.draft.provider == purpose.effectiveResolved?.provider) &&
                (state.draft.model.isEmpty() || state.draft.model == purpose.effectiveResolved?.model)
        val efforts = if (binding.folded) {
            binding.choices
        } else {
            filteredEffortLevels(
                modelId = effectiveModelId,
                models = state.modelList?.models.orEmpty(),
                resolvedEfforts = purpose.effectiveResolved?.modelEfforts?.takeIf { sameResolvedTarget },
                currentEffort = state.draft.effort,
                effortRule = state.modelList?.effortRule,
            )
        }
        val defaultEffort = if (binding.folded) binding.defaultEffort else purposeDefaultEffort(purpose, state.draft.provider, state.draft.model, state.modelList)
        val current = binding.value
        val actions = listOf(
            JAction(followDefaultEffortLabel(res, defaultEffort), checked = current.isEmpty(),
                onClick = { model.edit(state.draftPickingEffort("")) })
        ) + efforts.map { level ->
            JAction(effortDisplayLabel(res, level), checked = current == level,
                onClick = { model.edit(state.draftPickingEffort(level)) })
        }
        JActionSheet(actions, { choosingEffort = false }, title = stringResource(R.string.settings_src_model_effort))
    }
    if (choosingPermissionMode && purpose != null) {
        val modes = state.provider?.permissionModes?.takeIf { it.size >= 2 } ?: ModelProfileRules.PERMISSION_MODES
        val current = state.draft.permissionMode
        val actions = listOf(
            JAction(stringResource(R.string.settings_src_model_follow_default), checked = current.isEmpty(),
                onClick = { model.edit(state.draft.copy(permissionMode = "")) })
        ) + modes.map { mode ->
            JAction(permissionModeDisplayLabel(res, mode), checked = current == mode,
                onClick = { model.edit(state.draft.copy(permissionMode = mode)) })
        } + listOfNotNull(
            current.takeIf { it.isNotEmpty() && it !in modes }?.let { custom ->
                JAction(permissionModeDisplayLabel(res, custom), checked = true, onClick = {})
            }
        )
        JActionSheet(actions, { choosingPermissionMode = false }, title = stringResource(R.string.settings_model_profiles_permission_mode))
    }
}

private fun androidx.compose.foundation.lazy.LazyListScope.effective(
    res: Resources,
    purpose: ModelPurpose,
    state: ModelPurposeState,
    onOpenOrigin: ((String) -> Unit)? = null,
) {
    val providers = state.detail?.providers.orEmpty()
    val resolved = purpose.effectiveResolved
    val resolvedProviderId = resolved?.provider?.takeIf(String::isNotBlank)
        ?: purpose.effective.provider?.takeIf(String::isNotBlank)
    val providerValue = resolved?.providerName?.takeIf(String::isNotBlank)
        ?: resolvedProviderId?.let { id ->
            providers.firstOrNull { it.id == id }?.displayName ?: id
        }
        ?: res.getString(R.string.settings_src_state_not_configured)
    val modelValue = resolvedModelDisplay(resolved)
        ?: purpose.effective.model?.takeIf { it.isNotBlank() }
        ?: res.getString(R.string.settings_src_model_provider_default)
    val rawModelId = resolved?.model?.takeIf(String::isNotBlank)
        ?: purpose.effective.model?.takeIf(String::isNotBlank)
    val effectiveIsOrch = isOrchestratorModelForProvider(rawModelId, resolvedProviderId, providers)
    val effectiveOrch = if (effectiveIsOrch) {
        OrchestratorModelLogic.normalize(resolved?.orchestrator ?: purpose.effective.orchestrator)
    } else null
    val effortRaw = if (effectiveIsOrch) {
        null
    } else {
        resolved?.effort?.takeIf(String::isNotBlank)
            ?: purpose.effective.effort?.takeIf { it.isNotBlank() }
    }
    val catalogModels = state.modelList?.models.orEmpty()
    val originLabel = resolved?.originLabel?.takeIf(String::isNotBlank)
    val jumpAction = resolved?.jumpTarget?.let { target ->
        onOpenOrigin?.takeIf { parseOriginJumpTarget(target) != null }?.let { cb -> { cb(target) } }
    }
    data class EffectiveRow(
        val key: String,
        val labelRes: Int,
        val value: String,
        val subtitle: String? = null,
        val tag: String? = null,
        val onClick: (() -> Unit)? = null,
    )
    val rows = listOfNotNull(
        EffectiveRow("provider", R.string.settings_src_model_effective_provider, providerValue),
        EffectiveRow("model", R.string.settings_src_model_effective_model, modelValue),
        effectiveOrch?.planner?.let { planner ->
            EffectiveRow("orch-planner", R.string.settings_src_orch_planner, OrchestratorModelLogic.roleDisplayName(planner, catalogModels))
        },
        effectiveOrch?.executor?.let { executor ->
            EffectiveRow("orch-executor", R.string.settings_src_orch_executor, OrchestratorModelLogic.roleDisplayName(executor, catalogModels))
        },
        effortRaw?.let { EffectiveRow("effort", R.string.settings_src_model_effort, effortDisplayLabel(res, it)) },
        purpose.effective.permissionMode?.takeIf { it.isNotBlank() }?.let {
            EffectiveRow("permission", R.string.settings_model_profiles_permission_mode, permissionModeDisplayLabel(res, it))
        },
        originLabel?.let {
            EffectiveRow(
                key = "origin",
                labelRes = R.string.settings_src_model_origin,
                value = it,
                subtitle = resolved.originFile?.takeIf { file -> file.isNotBlank() && file !in it },
                tag = "model-purpose-origin",
                onClick = jumpAction,
            )
        },
        purpose.inheritance?.let {
            EffectiveRow(
                key = "inheritance-status",
                labelRes = R.string.settings_src_status_header,
                value = primaryInheritanceStatus(res, purpose).text,
                tag = "model-purpose-primary-status",
            )
        },
        purpose.status?.takeIf { it.isNotBlank() }?.let { EffectiveRow("status", R.string.settings_src_status_header, it) },
    )
    item("effective-title") { JSectionHeader(stringResource(R.string.settings_src_model_effective)) }
    itemsIndexed(rows, key = { _, it -> "effective-${it.key}" }) { index, row ->
        JGroupItem(GroupPosition.of(index, rows.size)) {
            JRow(
                title = stringResource(row.labelRes),
                value = row.value,
                subtitle = row.subtitle,
                modifier = row.tag?.let { Modifier.testTag(it) } ?: Modifier,
                chevron = row.onClick != null,
                onClick = row.onClick,
            )
        }
    }
    resolved?.warning?.takeIf(String::isNotBlank)?.let { warning ->
        val warningTarget = resolved.warningTarget ?: resolved.jumpTarget
        val warningAction = warningTarget?.let { target ->
            onOpenOrigin?.takeIf { parseOriginJumpTarget(target) != null }?.let { cb -> { cb(target) } }
        }
        item("effective-warning") {
            JNotice(
                text = warning,
                modifier = Modifier.padding(top = Tokens.Space.s).testTag("model-purpose-warning"),
                status = Status.NeedsYou,
                actionLabel = if (warningAction != null) stringResource(R.string.settings_src_model_open_origin) else null,
                onAction = warningAction,
            )
        }
    }
    agentsOverrideMode(res, purpose)?.let { mode ->
        item("agents-override-mode") { SettingsCaption(mode, Modifier.padding(horizontal = rowPadding, vertical = Tokens.Space.s)) }
    }
    if (originLabel == null) {
        purpose.inheritedFrom?.takeIf { it.isNotBlank() }?.let { from ->
            item("effective-note") { SettingsCaption(stringResource(R.string.settings_src_model_inherited_from, from), Modifier.padding(horizontal = rowPadding, vertical = Tokens.Space.s)) }
        }
    }
}

private fun androidx.compose.foundation.lazy.LazyListScope.form(
    res: Resources, purpose: ModelPurpose, state: ModelPurposeState, onProvider: () -> Unit,
    onEffort: () -> Unit, onPermissionMode: () -> Unit,
    onEdit: (persona.core.contracts.api.ModelConfigurationDraft) -> Unit, onRestore: () -> Unit,
    onPickModel: () -> Unit, onRetryModels: () -> Unit, onOpenOrigin: ((String) -> Unit)? = null,
) {
    val draft = state.draft
    val editable = !state.busy
    item("form-title") { JSectionHeader(stringResource(R.string.settings_src_model_form)) }
    if (purpose.supports("provider")) item("provider") {
        val label = providerOptions(res, purpose, state.detail?.providers.orEmpty(), draft.provider).firstOrNull { it.id == draft.provider }?.label
        JGroupItem(GroupPosition.Single) {
            JRow(
                title = stringResource(R.string.settings_src_model_provider),
                modifier = Modifier.heightIn(min = Tokens.MinTouch.android),
                subtitle = label ?: stringResource(R.string.settings_src_model_follow_default),
                subtitleLines = Int.MAX_VALUE,
                enabled = editable,
                onClick = onProvider,
            )
        }
    }
    if (purpose.supports("model")) item("model") {
        if (state.picksModel) {
            // A launcher's /model list (#943): the pick, "Default", or an id the list does not have.
            val list = state.modelList
            val foldedModels = list?.models?.let(ModelVariantGroups::foldLauncherModels).orEmpty()
            val picked = if (draft.model.isNotEmpty()) ModelVariantGroups.exactModelMatch(foldedModels, draft.model) else null
            val foldedPicked = picked != null && ModelVariantGroups.isFoldedLauncherModel(picked)
            JGroupItem(GroupPosition.Single, Modifier.padding(top = Tokens.Space.m)) {
                if (list == null) JRow(stringResource(R.string.settings_src_model_model), subtitle = stringResource(R.string.settings_src_model_list_loading, state.provider?.displayName.orEmpty()), chevron = false,
                    trailing = { JSpinner() })
                // The launcher passes its own --model: a pick would not reach it (saving one fails the hub's check).
                else if (list.locked != null) JRow(stringResource(R.string.settings_src_model_model), value = draft.model.ifEmpty { stringResource(R.string.settings_src_default) }, subtitle = list.locked, subtitleLines = 3,
                    enabled = false, chevron = false, trailing = { JIcon(PhIcons.LockSimple, stringResource(R.string.settings_src_model_locked), tint = PersonaTheme.palette.ink3) })
                else JRow(stringResource(R.string.settings_src_model_model), value = picked?.label ?: draft.model.ifEmpty { stringResource(R.string.settings_src_default) },
                    subtitle = when {
                        foldedPicked -> state.launcherBinding.model.ifBlank { draft.model }
                        picked != null -> picked.detailLine()
                        draft.model.isNotEmpty() -> stringResource(R.string.settings_src_model_not_listed)
                        else -> state.defaultModelDetail
                    }, enabled = editable, onClick = onPickModel, trailing = if (state.models.loading) ({ JSpinner() }) else null)
            }
        } else {
            JTextField(draft.model, { onEdit(draft.copy(model = it)) }, Modifier.fillMaxWidth().padding(top = Tokens.Space.m), label = stringResource(R.string.settings_src_model_model),
                placeholder = (if (purpose.kind == "plugin") stringResource(R.string.settings_src_model_follow_extension) else null) ?: state.provider?.model ?: purpose.effective.model
                    ?: stringResource(R.string.settings_src_model_follow_default),
                singleLine = true, enabled = editable)
            if (state.invalidModelDraft) {
                ModelIdValidationNotice(
                    suggestion = ModelPanel.suggestModelId(draft.model, state.modelList?.models.orEmpty()),
                    modifier = Modifier.padding(top = Tokens.Space.xs),
                    enabled = editable,
                    onUseSuggestion = { onEdit(state.draftPickingModel(it)) },
                )
            }
            state.models.error?.takeIf { state.models.provider == state.listProvider && state.listProvider.isNotEmpty() }?.let { error ->
                Row(Modifier.fillMaxWidth().padding(top = Tokens.Space.s), verticalAlignment = Alignment.CenterVertically) {
                    JInlineStatus(stringResource(R.string.settings_src_model_list_failed, error.text()), Modifier.weight(1f), tone = InlineTone.Failed)
                    JButton(stringResource(R.string.settings_src_retry), onRetryModels, enabled = editable, kind = JButtonKind.Secondary, size = JButtonSize.Small)
                }
            }
        }
    }
    if (state.picksModel) {
        val localDefault = state.modelList?.localDefault
        val localWarning = localDefault?.warning?.takeIf { it.isNotBlank() && it != purpose.effectiveResolved?.warning }
        if (localWarning != null) {
            item("local-default-warning") {
                val target = localDefault.settingsTarget
                val action = target?.let { t ->
                    onOpenOrigin?.takeIf { parseOriginJumpTarget(t) != null }?.let { cb -> { cb(t) } }
                }
                JNotice(
                    text = localWarning,
                    modifier = Modifier.padding(top = Tokens.Space.s).testTag("model-purpose-local-warning"),
                    status = Status.NeedsYou,
                    actionLabel = if (action != null) stringResource(R.string.settings_src_model_open_origin) else null,
                    onAction = action,
                )
            }
        }
    }
    if (state.isOrchestratorActive) item("orchestrator") {
        val defaults = state.resolvedOrchestratorDefaults
        OrchestratorPickerSection(
            config = draft.orchestrator,
            models = state.modelList?.models.orEmpty(),
            modifier = Modifier.padding(top = Tokens.Space.m),
            defaultPlanner = defaults?.planner,
            defaultExecutor = defaults?.executor,
            enabled = editable,
            testTagPrefix = "model-config-orchestrator",
            onChange = { next -> onEdit(draft.copy(orchestrator = next)) },
        )
    }
    if (showsEffort(purpose, state.provider, isOrchestrator = state.isOrchestratorActive)) item("effort") {
        val binding = state.launcherBinding
        val defaultEffort = if (binding.folded) binding.defaultEffort else purposeDefaultEffort(purpose, draft.provider, draft.model, state.modelList)
        val effortLabel = binding.value.takeIf(String::isNotBlank)?.let { effortDisplayLabel(res, it) }
            ?: followDefaultEffortLabel(res, defaultEffort)
        JGroupItem(GroupPosition.Single, Modifier.padding(top = Tokens.Space.m)) {
            JRow(stringResource(R.string.settings_src_model_effort), value = effortLabel, enabled = editable, onClick = onEffort)
        }
    }
    if (purpose.kind == "launcher" && purpose.supports("permission_mode")) item("permission-mode") {
        val modeLabel = draft.permissionMode.takeIf(String::isNotBlank)?.let { permissionModeDisplayLabel(res, it) }
            ?: stringResource(R.string.settings_src_model_follow_default)
        JGroupItem(GroupPosition.Single, Modifier.padding(top = Tokens.Space.m)) {
            JRow(stringResource(R.string.settings_model_profiles_permission_mode), value = modeLabel, enabled = editable, onClick = onPermissionMode)
        }
    }
    item("form-note") {
        SettingsCaption(stringResource(R.string.settings_src_model_form_note),
            Modifier.padding(horizontal = rowPadding, vertical = Tokens.Space.m))
    }
    if (purpose.kind == "plugin") item("plugin") { JNotice(stringResource(R.string.settings_src_model_plugin_note), title = stringResource(R.string.settings_src_model_plugin_title)) }
    val resetInfo = purpose.inheritance?.reset
    if (resetInfo != null && resetInfo.compatible != true && !resetInfo.reason.isNullOrBlank()) {
        item("inheritance-reset-warning") {
            JNotice(
                text = resetInfo.reason.orEmpty(),
                modifier = Modifier.padding(top = Tokens.Space.s).testTag("model-purpose-reset-warning"),
                status = Status.NeedsYou,
            )
        }
    }
    if (purpose.inheritance?.kind != ModelInheritanceKind.ReadOnly) {
        val resetPreview = resetInfo?.takeIf { it.compatible == true }?.let { info ->
            val resolved = formatResetResolved(res, info.effectiveResolved, state.detail?.providers.orEmpty())
            listOfNotNull(
                resolved.takeIf(String::isNotBlank)?.let { res.getString(R.string.settings_model_inh_follow_target_preview, it) },
                info.reason?.trim()?.takeIf(String::isNotBlank),
            ).joinToString("\n").takeIf(String::isNotEmpty)
        }
        item("restore") {
            JGroupItem(GroupPosition.Single, Modifier.padding(top = Tokens.Space.m)) {
                JRow(
                    title = stringResource(R.string.settings_src_model_restore),
                    subtitle = resetPreview,
                    subtitleLines = 4,
                    leadingIcon = PhIcons.ArrowUUpLeft,
                    enabled = editable && !state.conflict && !state.candidateChanged,
                    chevron = false,
                    onClick = onRestore,
                )
            }
        }
    }
}

@Composable
internal fun ModelConfigurationOwner(owner: String) {
    val name = LocalManagerRoster.current?.manager(owner)?.shownName ?: owner
    JGroupItem(GroupPosition.Single) {
        JRow(stringResource(R.string.settings_model_assistant), value = name, chevron = false)
    }
}

/**
 * [this] naming [owner] on its requests; the default assistant's, and any on a hub without a roster ([default] null), name
 * none, the requests the hub always got (docs/assistant/managers.md "Clients").
 */
internal fun ModelConfiguration.namingOwner(owner: String, default: String?): ModelConfiguration =
    if (default == null || owner.isBlank() || owner == default) this else forManager(owner)

/** [ModelConfiguration.namingOwner] for model providers. */
internal fun ProviderSetup.namingOwner(owner: String, default: String?): ProviderSetup =
    if (default == null || owner.isBlank() || owner == default) this else forManager(owner)
