package persona.feature.agents

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyItemScope
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.material3.Text
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import android.content.res.Resources
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import kotlinx.coroutines.launch
import persona.core.contracts.Machine
import persona.core.contracts.PaseoAgent
import persona.core.contracts.TraeCliDisplayName
import persona.core.contracts.api.AgentLauncher
import persona.core.contracts.api.PickerTier
import persona.core.contracts.isTraeCliId
import persona.core.designsystem.*
import persona.core.designsystem.R as DesignR
import persona.core.designsystem.dense
import persona.feature.chat.UltracodeQuotaLines
import persona.feature.chat.rememberUltracodeQuota
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.icons.PhIcons
import persona.core.domain.models.AgentModelPanel
import persona.core.domain.models.OrchestratorModelLogic
import persona.feature.chat.ForwardComposerCards
import persona.feature.chat.ForwardMessage
import java.net.URI

/** A blocked launcher picked directly, or through the Agent preset whose whole setup Try anyway applies. */
private data class NewAgentBlockedChoice(val launcher: AgentLauncher, val tier: PickerTier? = null)

@Composable
internal fun NewAgentDialog(
    model: NewAgentViewModel, machines: List<Machine>, online: Boolean,
    /** Settings › Model providers, for a launcher the terminal can't run (#4530); null where none can be added. */
    onAddProvider: (() -> Unit)? = null,
    /** A provider's page in Settings, the How to fix of one left out on this computer (#8109); null where there is none. */
    onOpenProvider: ((String) -> Unit)? = null,
    onDismiss: () -> Unit,
) {
    val state by model.state.collectAsStateWithLifecycle()
    var query by remember { mutableStateOf("") }
    var helping by remember { mutableStateOf<NewAgentBlockedChoice?>(null) }
    // Outside the list: the model list stays open whatever the form below it scrolls away.
    var picking by remember { mutableStateOf(false) }
    val list = rememberLazyListState()
    val prompt = rememberPromptFocus(state, list)
    val activeBlocker = if (state.browsing || state.starting) null else firstFooterStartBlocker(state, machines, online)
    val locator = rememberNewAgentBlockerLocator(state, activeBlocker, list, prompt, query) { query = it }
    val pickers = rememberNewAgentPickers(model)
    CloseAttachmentsOnLeave(model)
    val close = { if (!state.starting) { if (state.browsing) model.closeBrowser() else onDismiss() } }
    JSheet(onDismiss = { if (!state.starting) onDismiss() }, title = stringResource(R.string.agents_action_new_session)) {
        BackHandler(onBack = close)
        Box(Modifier.fillMaxWidth().weight(1f)) {
            Column(Modifier.fillMaxSize().imePadding()) {
                LazyColumn(Modifier.weight(1f), list, contentPadding = PaddingValues(bottom = 16.dp.dense), verticalArrangement = Arrangement.spacedBy(8.dp.dense)) {
                    trackItemIndices(locator.itemIndices) {
                        newAgentItems(state, model, machines, query, { query = it }, close, onModels = { picking = true }, prompt,
                            onBlocked = { helping = NewAgentBlockedChoice(it) },
                            onTierBlocked = { tier, launcher -> helping = NewAgentBlockedChoice(launcher, tier) }, pickers,
                            onOpenProvider = onOpenProvider?.let { open -> { name: String -> onDismiss(); open(name) } },
                            presetHelpFor = helping?.tier?.launcher,
                            activeBlocker = activeBlocker,
                            orchestratorFocusRequest = locator.orchestratorFocusRequest)
                    }
                }
                NewAgentFooter(state, model, online, activeBlocker, Modifier.fillMaxWidth().padding(top = 8.dp.dense),
                    onLocateBlocker = locator.locate)
            }
            NewAgentToast(model, Modifier.align(Alignment.TopCenter))
        }
        if (picking) NewAgentModelSheet(state, model::pickModel, model::reloadModels, onDismiss = { picking = false })
        LauncherHelp(helping, state, model, onAddProvider?.let { add -> { helping = null; onDismiss(); add() } }) { helping = null }
    }
}

/** The help of the blocked launcher chosen directly or through [NewAgentBlockedChoice.tier]; Try Anyway applies that choice. */
@Composable
private fun LauncherHelp(
    choice: NewAgentBlockedChoice?, state: NewAgentState, model: NewAgentViewModel,
    onAddProvider: (() -> Unit)?, onDismiss: () -> Unit,
) {
    val launcher = choice?.launcher ?: return
    val block = launcher.block ?: return
    // ponytail: a provider added in Settings goes to the primary group's hub; other groups' computers only get the words.
    val adds = onAddProvider.takeIf { persona.core.contracts.GroupKeys.namespaceOf(state.machineId) == null }
    LauncherBlockedSheet(launcher, block, adds, onTryAnyway = {
        val tier = choice.tier
        if (tier != null) model.pickTier(tier, allowBlocked = true)
        else model.selection(state.selection.copy(launcher = launcher.name))
        onDismiss()
    }, onDismiss = onDismiss)
}

/**
 * The same form as a page (`NewAgentRoute`), for callers outside Agents that fill some of it in ahead (the knowledge
 * base's "Open Agent"). Back closes the folder browser first.
 */
@Composable
internal fun NewAgentPage(
    model: NewAgentViewModel, machines: List<Machine>, online: Boolean, onBack: () -> Unit,
    /** Opens the model list at once, searching for this (captures). */
    initialModelQuery: String? = null,
    /** Settings › Model providers, for a launcher the terminal can't run (#4530). */
    onAddProvider: (() -> Unit)? = null,
    /** A provider's page in Settings, the How to fix of one left out on this computer (#8109). */
    onOpenProvider: ((String) -> Unit)? = null,
) {
    val state by model.state.collectAsStateWithLifecycle()
    var query by remember { mutableStateOf("") }
    var helping by remember { mutableStateOf<NewAgentBlockedChoice?>(null) }
    var picking by remember(initialModelQuery) { mutableStateOf(initialModelQuery != null) }
    val list = rememberLazyListState()
    val prompt = rememberPromptFocus(state, list)
    val activeBlocker = if (state.browsing || state.starting) null else firstFooterStartBlocker(state, machines, online)
    val locator = rememberNewAgentBlockerLocator(state, activeBlocker, list, prompt, query) { query = it }
    val pickers = rememberNewAgentPickers(model)
    CloseAttachmentsOnLeave(model)
    val close = { if (!state.starting) { if (state.browsing) model.closeBrowser() else onBack() } }
    BackHandler(onBack = close)
    Box(Modifier.fillMaxSize()) {
        JListPage(title = stringResource(R.string.agents_action_new_session), onBack = close, largeTitle = false, state = list, bottomBar = {
            NewAgentFooter(state, model, online, activeBlocker, Modifier.fillMaxWidth().padding(horizontal = pagePadding, vertical = Tokens.Space.s),
                onLocateBlocker = locator.locate)
        }) {
            trackItemIndices(locator.itemIndices) {
                newAgentItems(state, model, machines, query, { query = it }, close, onModels = { picking = true }, prompt,
                    onBlocked = { helping = NewAgentBlockedChoice(it) },
                    onTierBlocked = { tier, launcher -> helping = NewAgentBlockedChoice(launcher, tier) }, pickers,
                    onOpenProvider = onOpenProvider, presetHelpFor = helping?.tier?.launcher,
                    activeBlocker = activeBlocker,
                    orchestratorFocusRequest = locator.orchestratorFocusRequest)
            }
        }
        NewAgentToast(model, Modifier.align(Alignment.TopCenter).statusBarsPadding())
    }
    if (picking) NewAgentModelSheet(state, model::pickModel, model::reloadModels, onDismiss = { picking = false },
        initialQuery = initialModelQuery.orEmpty())
    LauncherHelp(helping, state, model, onAddProvider?.let { add -> { helping = null; add() } }) { helping = null }
}

/**
 * The first message's focus: once a "Recent" card has filled the form ([NewAgentState.focusPrompt] went up), the list
 * scrolls to the message, its last item, and the cursor goes there. Opening the form again does not take it there.
 */
@Composable
private fun rememberPromptFocus(state: NewAgentState, list: LazyListState): FocusRequester {
    val requester = remember { FocusRequester() }
    var handled by remember { mutableIntStateOf(state.focusPrompt) }
    LaunchedEffect(state.focusPrompt) {
        if (state.focusPrompt == handled) return@LaunchedEffect
        handled = state.focusPrompt
        list.animateScrollToItem((list.layoutInfo.totalItemsCount - 1).coerceAtLeast(0))
        withFrameNanos { }
        val _ = runCatching { requester.requestFocus() }
    }
    return requester
}

/** Tracks item key → list index during lazy-list construction so blocker navigation stays exact across dynamic items. */
private class ItemIndexRef(var map: Map<String, Int> = emptyMap())

@OptIn(ExperimentalFoundationApi::class)
private class TrackingLazyListScope(
    private val inner: LazyListScope,
    private val indices: MutableMap<String, Int>,
) : LazyListScope by inner {
    private var next = 0

    override fun item(key: Any?, contentType: Any?, content: @Composable LazyItemScope.() -> Unit) {
        if (key is String) indices[key] = next
        next++
        inner.item(key = key, contentType = contentType, content = content)
    }

    override fun items(
        count: Int,
        key: ((index: Int) -> Any)?,
        contentType: (index: Int) -> Any?,
        itemContent: @Composable LazyItemScope.(index: Int) -> Unit,
    ) {
        if (key != null) {
            for (i in 0 until count) {
                val itemKey = key(i)
                if (itemKey is String) indices[itemKey] = next + i
            }
        }
        next += count
        inner.items(count = count, key = key, contentType = contentType, itemContent = itemContent)
    }

    override fun stickyHeader(key: Any?, contentType: Any?, content: @Composable LazyItemScope.(index: Int) -> Unit) {
        if (key is String) indices[key] = next
        next++
        inner.stickyHeader(key = key, contentType = contentType, content = content)
    }
}

private fun LazyListScope.trackItemIndices(ref: ItemIndexRef, block: LazyListScope.() -> Unit) {
    val indices = HashMap<String, Int>()
    TrackingLazyListScope(this, indices).block()
    ref.map = indices
}

private class NewAgentBlockerLocator(
    val itemIndices: ItemIndexRef,
    val orchestratorFocusRequest: Int,
    val locate: (NewAgentStartBlocker) -> Unit,
)

/**
 * Coordinates automatic locating of off-screen configuration/validation blockers (once per blocker key) and explicit
 * tap-to-locate from [NewAgentFooter] (including clearing a hiding launcher filter and focusing text fields).
 */
@Composable
private fun rememberNewAgentBlockerLocator(
    state: NewAgentState,
    activeBlocker: NewAgentStartBlocker?,
    list: LazyListState,
    prompt: FocusRequester,
    query: String,
    onQuery: (String) -> Unit,
): NewAgentBlockerLocator {
    val itemIndices = remember { ItemIndexRef() }
    val scope = rememberCoroutineScope()
    val reduceMotion = PersonaTheme.reduceMotion
    var orchestratorFocus by remember { mutableIntStateOf(0) }
    var lastAutoKey by remember { mutableStateOf("") }
    val latestState by rememberUpdatedState(state)
    val latestQuery by rememberUpdatedState(query)
    val latestOnQuery by rememberUpdatedState(onQuery)

    suspend fun scrollAndReveal(target: NewAgentBlockerTarget, onlyIfOffScreen: Boolean, requestFieldFocus: Boolean) {
        if (target == NewAgentBlockerTarget.Launcher && latestQuery.isNotBlank()) {
            latestOnQuery("")
            withFrameNanos { }
        }
        val itemKey = target.itemKey(latestState)
        if (onlyIfOffScreen && list.layoutInfo.visibleItemsInfo.any { it.key == itemKey }) {
            return
        }
        val index = itemIndices.map[itemKey]
        if (index != null) {
            if (reduceMotion) list.scrollToItem(index) else list.animateScrollToItem(index)
        }
        if (requestFieldFocus) {
            when (target) {
                NewAgentBlockerTarget.Prompt -> {
                    withFrameNanos { }
                    val _ = runCatching { prompt.requestFocus() }
                }
                NewAgentBlockerTarget.Orchestrator -> {
                    orchestratorFocus++
                }
                else -> Unit
            }
        }
    }

    LaunchedEffect(state.browsing, state.machineId, activeBlocker?.code) {
        if (state.browsing || activeBlocker == null || !activeBlocker.autoLocate) {
            lastAutoKey = ""
            return@LaunchedEffect
        }
        val target = activeBlocker.target ?: return@LaunchedEffect
        val key = "${state.machineId}:${activeBlocker.code}"
        if (lastAutoKey == key) return@LaunchedEffect
        lastAutoKey = key
        withFrameNanos { }
        scrollAndReveal(target, onlyIfOffScreen = true, requestFieldFocus = false)
    }

    val locate: (NewAgentStartBlocker) -> Unit = { blocker ->
        val target = blocker.target
        if (target != null && !blocker.transient) {
            scope.launch { scrollAndReveal(target, onlyIfOffScreen = false, requestFieldFocus = true) }
        }
    }
    return NewAgentBlockerLocator(itemIndices, orchestratorFocus, locate)
}

private fun LazyListScope.newAgentItems(
    state: NewAgentState, model: NewAgentViewModel, machines: List<Machine>, query: String, onQuery: (String) -> Unit, close: () -> Unit,
    onModels: () -> Unit, prompt: FocusRequester, onBlocked: (persona.core.contracts.api.AgentLauncher) -> Unit,
    onTierBlocked: (PickerTier, AgentLauncher) -> Unit,
    /** The add menu's pickers (#2321); null where the form takes no attachments. */
    pickers: NewAgentPickers? = null,
    /** A provider's page in Settings (#8109); null where there is none to open. */
    onOpenProvider: ((String) -> Unit)? = null,
    /** A preset help sheet owns its launcher's health reason; hide the duplicates behind it only while it is open. */
    presetHelpFor: String? = null,
    /** Active start blocker, used to show inline field errors on offending inputs. */
    activeBlocker: NewAgentStartBlocker? = null,
    /** Incremented when the footer locates an invalid Orchestrator field so its custom input takes focus. */
    orchestratorFocusRequest: Int = 0,
) {
    val editable = !state.locked && !state.loading
    // while a workspace engine's launchers are read (#19313) its list stays, waiting; the folder can still change
    val launcherEditable = editable && !state.hostLoading
    if (state.loading || state.hostLoading) item("loading") { JLinearProgress(null) }
    if (state.browsing) {
        item("browser-title") {
            JSectionHeader(stringResource(R.string.agents_new_choose_directory), action = { JTextButton(stringResource(R.string.agents_new_back), close, enabled = !state.starting) })
            Text(state.browser?.path ?: state.browsePath, style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink2)
        }
        state.browser?.let { directory ->
            if (directory.parent.isNotBlank() && directory.parent != directory.path) item("parent") {
                JTextButton(stringResource(R.string.agents_new_parent), { model.browse(directory.parent) }, enabled = !state.loading)
            }
            if (directory.entries.isEmpty()) item("empty-directory") {
                Text(stringResource(R.string.agents_new_no_subdirectories), style = PersonaTheme.type.callout, color = PersonaTheme.palette.ink2)
            }
            itemsIndexed(directory.entries, key = { _, entry -> entry.path }) { index, entry ->
                JGroupItem(GroupPosition.of(index, directory.entries.size)) {
                    JRow(entry.name, subtitle = if (entry.isGit) stringResource(R.string.agents_new_git_repo) else null, leadingIcon = PhIcons.FolderSimple,
                        enabled = !state.loading, onClick = { model.browse(entry.path) })
                }
            }
        }
        if (!state.loading && state.browser == null) item("retry-browser") {
            JButton(stringResource(R.string.agents_new_retry_open), { model.browse(state.browsePath) }, kind = JButtonKind.Secondary)
        }
        return
    }
    recentSetupItems(state, machines, model)
    val space = state.space
    // Existing spaces keep their machine and directory fixed.
    if (space != null) item("space") {
        val machine = machines.firstOrNull { it.id == space.machineId }
        JSectionHeader(stringResource(R.string.agents_new_tab_in, space.name))
        JRow(machine?.displayName ?: space.machineId, value = stringResource(if (machine?.online == true) R.string.agents_new_online else R.string.agents_new_offline), leadingIcon = PhIcons.Laptop)
        JRow(stringResource(R.string.agents_directory), subtitle = space.cwd, leadingIcon = PhIcons.FolderSimple)
        if (machine?.online != true) Text(stringResource(R.string.agents_new_space_offline), style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink2)
    } else item("machines") {
        JSectionHeader(stringResource(R.string.agents_new_machine))
        Row(Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(8.dp.dense)) {
            machines.forEach { machine ->
                JChip(machine.displayName, selected = machine.id == state.machineId, icon = PhIcons.Laptop,
                    status = if (machine.online) Status.Idle else Status.Offline,
                    onClick = if (editable && machine.online) ({ onQuery(""); model.selectMachine(machine.id) }) else null)
            }
        }
        if (machines.none { it.online }) Text(stringResource(R.string.agents_new_no_online), style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink2)
        state.prefillOffline?.let {
            Text(stringResource(R.string.agents_new_prefill_offline, it), style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink2)
        }
    }
    if (state.error != null && !state.loading && state.pending == null && state.machineId.isNotBlank()) item("reload") {
        JButton(stringResource(R.string.agents_new_reload), model::reload, enabled = !state.locked, kind = JButtonKind.Secondary)
    }
    if (space == null) {
        item("directory") {
            val picked = state.workspace
            // A catalog workspace picked (#7259) stands in the folder's place until "Choose by folder".
            JSectionHeader(stringResource(R.string.agents_directory), action = picked?.let {
                { JTextButton(stringResource(R.string.agents_workspace_choose_folder), model::chooseByFolder, enabled = editable) }
            })
            JGroupItem(GroupPosition.Single) {
                val icon = PhIcons.FolderSimple
                if (picked != null) {
                    val row = NewAgentWorkspaces.row(picked)
                    JRow(row.title, subtitle = workspaceLine(row) + "\n" + picked.cwd, subtitleLines = 3, leadingIcon = icon)
                } else JRow(stringResource(R.string.agents_new_choose_directory), subtitle = state.selection.cwd.takeIf { it.isNotBlank() }, leadingIcon = icon,
                    enabled = editable && state.machineId.isNotBlank(), onClick = { model.browse() })
            }
            if (activeBlocker?.code == NewAgentStartBlockerCode.DirectoryInvalid) {
                JInlineStatus(
                    text = stringResource(R.string.agents_new_blocked_directory_invalid),
                    modifier = Modifier.padding(top = Tokens.Space.xs).testTag("newAgent.directory.error"),
                    tone = InlineTone.Failed,
                )
            }
        }
        itemsIndexed(state.recent, key = { _, recent -> "recent:${recent.path}" }) { index, recent ->
            JGroupItem(GroupPosition.of(index, state.recent.size)) {
                JRow(recent.name.ifEmpty { recent.path.substringAfterLast('/') }, subtitle = recent.path,
                    leading = { JRadio(state.workspace == null && state.selection.cwd == recent.path, null, enabled = editable) }, enabled = editable,
                    onClick = { model.useFolder(recent.path) }, chevron = false)
            }
        }
        newAgentWorkspaceItems(state, editable, model::pickWorkspace)
    }
    // A branch and a checkout of its own (#4532, iOS NewAgentWorktreeSection), for a folder in a Git repository or a
    // Paseo or Orca workspace picked in one (#8856, #17050).
    state.repo?.takeIf { state.worktreeOffered }?.let { repo -> item("worktree") {
        val suggested = AgentWorktree.branch(AgentWorktree.nameHint(state.prompt, state.selection.cwd))
        JSectionHeader(stringResource(R.string.agents_worktree_title))
        JGroupItem(GroupPosition.of(0, if (state.inWorktree) 2 else 1)) {
            JSwitchRow(stringResource(R.string.agents_worktree_switch), state.inWorktree, model::inWorktree,
                leadingIcon = PersonaIcons.gitBranch, enabled = editable)
        }
        if (state.inWorktree) JGroupItem(GroupPosition.of(1, 2)) {
            JTextField(state.worktreeBranch, model::worktreeBranch, placeholder = suggested,
                label = stringResource(R.string.agents_worktree_branch), singleLine = true, enabled = editable,
                modifier = Modifier.fillMaxWidth().padding(Tokens.Space.s))
        }
        Text(stringResource(R.string.agents_worktree_footer), Modifier.padding(top = Tokens.Space.xs),
            style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink2)
        val path = AgentWorktree.checkout(repo, state.worktreeBranch.trim().ifEmpty { suggested })
        if (state.inWorktree && path.isNotEmpty()) {
            val home = machines.firstOrNull { it.id == state.machineId }?.home
            Text(stringResource(R.string.agents_worktree_checks_out, home?.takeIf { it.isNotEmpty() && path.startsWith("$it/") }
                ?.let { "~" + path.removePrefix(it) } ?: path), maxLines = 2,
                style = PersonaTheme.type.codeSmall, color = PersonaTheme.palette.ink2)
        }
        if (state.runsOffered) {
            Column(
                modifier = Modifier.padding(top = Tokens.Space.s),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                Text(
                    text = stringResource(R.string.agents_new_runs_label),
                    style = PersonaTheme.type.labelSmall,
                    color = PersonaTheme.palette.ink2,
                )
                Row(horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                    (1..persona.core.domain.compareruns.COMPARE_MAX_RUNS).forEach { count ->
                        JChip(
                            text = count.toString(),
                            selected = state.runCount == count,
                            onClick = if (editable) ({ model.runTimes(count) }) else null,
                            modifier = Modifier.testTag("newAgent.runs.$count"),
                        )
                    }
                }
                if (state.runCount > 1) {
                    Text(
                        text = stringResource(R.string.agents_new_runs_hint, state.runCount),
                        style = PersonaTheme.type.caption,
                        color = PersonaTheme.palette.ink2,
                        modifier = Modifier.testTag("newAgent.runs.hint"),
                    )
                }
            }
        }
    } }
    if (state.tiers.isNotEmpty()) {
        item("presets-title") {
            JSectionHeader(stringResource(R.string.agents_new_presets))
            state.profile?.name?.takeIf(String::isNotBlank)?.let {
                Text(it, style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink2)
            }
        }
        itemsIndexed(state.tiers, key = { _, tier -> "preset:${tier.name}" }) { index, tier ->
            val launcher = state.launchers.firstOrNull { it.name == tier.launcher }
            val block = launcher?.block
            val selected = state.pickedTier?.name == tier.name
            val tierIsOrch = launcher?.agentType == "agy" && OrchestratorModelLogic.isOrchestratorModelId(tier.model)
            val tierOrchSummary = if (tierIsOrch) {
                OrchestratorModelLogic.formatSummary(
                    config = tier.orchestrator,
                    models = emptyList(),
                    plannerLabel = stringResource(R.string.agents_orch_planner_short),
                    executorLabel = stringResource(R.string.agents_orch_executor_short),
                ).takeIf(String::isNotEmpty)
            } else null
            val details = listOfNotNull(
                launcher?.title ?: tier.launcher,
                tier.model?.takeIf(String::isNotBlank),
                tierOrchSummary,
                if (tierIsOrch) null else tier.effort?.takeIf(String::isNotBlank),
                block?.takeUnless { presetHelpFor == tier.launcher }?.let { stringResource(it.reason) },
            ).joinToString("\n")
            JGroupItem(GroupPosition.of(index, state.tiers.size)) {
                JRow(tier.name, Modifier.alpha(if (block != null && !selected) 0.5f else 1f),
                    subtitle = details.takeIf(String::isNotEmpty), subtitleLines = Int.MAX_VALUE,
                    leading = { JRadio(selected, null, enabled = launcherEditable) }, enabled = launcherEditable,
                    onClick = {
                        if (block != null && launcher != null && !selected) onTierBlocked(tier, launcher)
                        else model.pickTier(tier, allowBlocked = block != null)
                    }, chevron = false)
                tier.description?.takeIf(String::isNotBlank)?.let { description ->
                    Text(description, Modifier.padding(horizontal = rowPadding).padding(bottom = Tokens.Space.s),
                        style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink2)
                }
            }
        }
        if (state.presetLeftOut.isNotEmpty()) item("preset-compatibility") {
            Text(stringResource(R.string.agents_new_preset_left_out), style = PersonaTheme.type.caption,
                color = PersonaTheme.palette.cautionText)
            state.presetLeftOut.forEach {
                Text(it.resolve(), Modifier.testTag("newAgent.presetLeftOut"), style = PersonaTheme.type.callout,
                    color = PersonaTheme.palette.cautionText)
            }
        }
    }
    item("agent-types-title") { JSectionHeader(stringResource(R.string.agents_new_agent_type)) }
    val types = state.launchers.map { it.agentType }.distinct()
    val selectedType = state.agentType.takeIf { state.following || state.selection.launcher.isNotEmpty() }
    itemsIndexed(types, key = { _, type -> "type:$type" }) { index, type ->
        JGroupItem(GroupPosition.of(index, types.size)) {
            JRow(agentTypeTitle(type), leading = { JRadio(selectedType == type, null, enabled = launcherEditable) }, enabled = launcherEditable,
                // The type the configuration already starts keeps following it; another type picks its first launcher.
                onClick = { if (!(state.following && state.agentType == type))
                    model.selection(state.selection.copy(launcher = initialLauncher(null, state.launchers.filter { it.agentType == type }))) },
                chevron = false)
        }
    }
    item("launcher-search") {
        JSectionHeader(stringResource(if (state.follow != null) R.string.agents_new_launcher_this_time else R.string.agents_new_launcher))
        JSearchField(query, { if (launcherEditable) onQuery(it) }, stringResource(R.string.agents_new_search_launcher))
        if (!state.loading && state.launchers.isEmpty()) Text(stringResource(R.string.agents_new_no_launchers), style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink2)
    }
    val launchers = state.launchers.filter { launcher ->
        launcher.agentType == (selectedType ?: "claude") && (query.isBlank() || launcher.name.contains(query, true) ||
            launcher.title.contains(query, true) || launcher.model.orEmpty().contains(query, true))
    }
    // The providers left out on this computer (#8109, the hub's `unavailable`): listed off after the launchers, with why.
    val leftOut = leftOutLaunchers(state.unavailable, state.launchers, selectedType ?: "claude", query)
    // Models are configured by use (Settings › Model configuration): a new agent follows it unless a launcher is picked for this start.
    val follow = state.follow
    val head = if (follow != null) 1 else 0
    val rows = head + launchers.size + leftOut.size
    if (follow != null) item("launcher:follow") {
        JGroupItem(GroupPosition.of(0, rows)) {
            JRow(stringResource(R.string.agents_new_follow_config), subtitle = followSummary(agentResources(), state), subtitleLines = 3,
                leading = { JRadio(state.following, null, enabled = launcherEditable) }, enabled = launcherEditable,
                onClick = { model.selection(state.selection.copy(launcher = "")) }, chevron = false)
        }
    }
    itemsIndexed(launchers, key = { _, launcher -> "launcher:${launcher.name}" }) { index, launcher ->
        val host = launcher.baseUrl?.let { runCatching { URI(it).host }.getOrNull() }
        // Blocked on this computer (#4530, iOS): listed grayed with why; choosing it opens its help instead of picking it.
        val block = launcher.block
        val reason = block?.takeUnless { presetHelpFor == launcher.name }?.let { stringResource(it.reason) }
        JGroupItem(GroupPosition.of(head + index, rows)) {
            // By its own name where it has one (a runtime's provider, Paseo's "Grok", #8261), as the web's pickers name it.
            JRow(launcher.title, Modifier.alpha(if (block != null && state.selection.launcher != launcher.name) 0.5f else 1f),
                subtitle = listOfNotNull(reason, launcherAgentLine(launcher), launcher.model, host).joinToString("\n"),
                subtitleLines = 4, leading = { JRadio(state.selection.launcher == launcher.name, null, enabled = launcherEditable) },
                enabled = launcherEditable, onClick = {
                    if (block != null && state.selection.launcher != launcher.name) onBlocked(launcher)
                    else model.selection(state.selection.copy(launcher = launcher.name))
                }, chevron = false)
        }
    }
    // A provider added in Settings goes to the primary group's hub: another group's computers only get the words.
    val fix = onOpenProvider.takeIf { persona.core.contracts.GroupKeys.namespaceOf(state.machineId) == null }
    itemsIndexed(leftOut, key = { _, u -> "left-out:${u.name}" }) { index, u ->
        JGroupItem(GroupPosition.of(head + launchers.size + index, rows)) {
            // Nothing of it to pick here: its radio is off and the hub's words say why, in full (they say what to change).
            // How to fix, under them so they keep the row's width at every text size, opens its page in Settings, where
            // "Computers" has the switch (the web's New Agent panel, #8122).
            val engine = AgentModelPanel.unavailableAgentType(u.kind, u.agent)
            val isDirectApi = u.kind.equals(AgentModelPanel.DIRECT_API_ENGINE, ignoreCase = true) ||
                AgentModelPanel.isDirectApiEngine(engine)
            val engineLabel = when {
                isDirectApi -> stringResource(DesignR.string.designsystem_modelpanel_direct_api)
                engine == PaseoAgent -> null
                else -> engine.agentLabel()
            }
            JRow(
                u.title,
                Modifier.testTag("newAgent.leftOut"),
                subtitle = listOfNotNull(u.reason.trim().takeIf(String::isNotEmpty), engineLabel)
                    .joinToString("\n"),
                subtitleLines = Int.MAX_VALUE,
                titleAccessory = if (isDirectApi) ({
                    JDirectApiTag()
                }) else null,
                leading = { JRadio(false, null, enabled = false) },
                chevron = false,
            )
            fix?.let { open ->
                JTextButton(stringResource(R.string.agents_launcher_help_how), { open(u.name) },
                    Modifier.align(Alignment.End).padding(end = rowPadding), enabled = launcherEditable)
            }
        }
    }
    newAgentModelItems(state, launcherEditable, onModels, model::reloadModels)
    if (state.isOrchestratorActive) {
        item("orchestrator") {
            val defaults = state.orchestratorDefaults
            NewAgentOrchestratorPicker(
                config = state.orchestrator,
                models = state.modelList?.models.orEmpty(),
                defaultPlanner = defaults?.planner,
                defaultExecutor = defaults?.executor,
                enabled = launcherEditable,
                focusInvalidRequest = orchestratorFocusRequest,
                onChange = model::orchestrator,
            )
        }
    }
    // A launcher that lists its own permission modes (#8261, Paseo's Grok, OpenCode or Codex): its own approval, or Allow
    // everything where it lists that too, and only the efforts its model lists; never Claude Code's five modes or the
    // choice remembered for them. One with its own approval alone shows no mode, one whose model lists none no effort.
    state.providerModes?.let { listed -> item("provider-options") {
        val resources = agentResources()
        val rawChoices = listOf("" to R.string.agents_mode_follow) + permissionModes.filter { (id, _) -> id.isNotEmpty() && id != "default" && id in listed }
        if (rawChoices.size > 1) {
            val selected = state.providerMode.takeIf { it in listed }.orEmpty()
            val resolved = state.resolvedDefaultPermissionMode
            val choices = labeledPermissionChoices(resources, rawChoices, resolved)
            LabeledChoiceMenu(
                stringResource(R.string.agents_new_permission_mode),
                selected,
                choices,
                launcherEditable,
                model::providerMode,
                modifier = Modifier.testTag("newAgent.permissionMode"),
            )
            PermissionModeHintLine(
                selectedMode = selected,
                resolvedDefaultMode = resolved,
                providerFallback = true,
            )
        }
        val efforts = state.providerEfforts
        if (efforts.isNotEmpty() && !state.isOrchestratorActive) ChoiceMenu(stringResource(R.string.agents_new_effort), state.providerEffort, effortChoices(efforts), launcherEditable, model::providerEffort)
    } }
    if (state.listedEffortControl && !state.isOrchestratorActive) item("listed-effort") {
        val efforts = state.providerEfforts
        if (efforts.isNotEmpty()) ChoiceMenu(stringResource(R.string.agents_new_effort), state.providerEffort, effortChoices(efforts), launcherEditable, model::providerEffort)
    }
    if (state.claudeModes) item("claude-options") {
        val resources = agentResources()
        val resolved = state.resolvedDefaultPermissionMode
        val choices = labeledPermissionChoices(resources, permissionModes, resolved)
        LabeledChoiceMenu(
            stringResource(R.string.agents_new_permission_mode),
            state.selection.mode,
            choices,
            launcherEditable,
            { model.selection(state.selection.copy(mode = it)) },
            modifier = Modifier.testTag("newAgent.permissionMode"),
        )
        PermissionModeHintLine(
            selectedMode = state.selection.mode,
            resolvedDefaultMode = resolved,
            providerFallback = false,
        )
        // Only the levels the model that will run takes; none: it has no effort setting.
        val efforts = state.modelEfforts
        if (!state.isOrchestratorActive) {
            if (efforts?.isEmpty() == true) JRow(stringResource(R.string.agents_new_effort), subtitle = stringResource(R.string.agents_new_no_effort), enabled = false)
            else ChoiceMenu(stringResource(R.string.agents_new_effort), state.selection.effort, effortChoices(efforts), launcherEditable) { model.selection(state.selection.copy(effort = it)) }
        }
        // Claude Code's ultracode for this start (#582, iOS UltracodeStartRow): off each time, never saved; a known CLI
        // too old for it says so and can't be switched on.
        val shown = NewAgentUltracode.offered(LocalHubFeatures.current, state.agentType, efforts)
        val version = machines.firstOrNull { it.id == state.machineId }?.claudeVersion?.trim()
        val blocked = version?.takeIf { shown && NewAgentUltracode.tooOld(it) }
        LaunchedEffect(shown, blocked) { if (!shown || blocked != null) model.ultracode(false) }
        if (shown) JSwitchRow("ultracode", state.ultracode && blocked == null, model::ultracode, // i18n-ignore: a proper name, never translated
            subtitle = blocked?.let { stringResource(R.string.agents_new_ultracode_old, it, NewAgentUltracode.MIN_VERSION.joinToString(".")) }
                ?: stringResource(R.string.agents_new_ultracode_subtitle),
            enabled = launcherEditable && blocked == null, subtitleLines = Int.MAX_VALUE)
        // The Claude subscription's use on this computer's hub (iOS UltracodeStartRow); no warning under a CLI too old for it.
        val read = model.usage?.let { usage -> state.machineId.takeIf { shown && it.isNotEmpty() }?.let { id -> suspend { usage(id) } } }
        rememberUltracodeQuota(read, state.machineId)?.let { quota ->
            UltracodeQuotaLines(quota, blocked == null, Modifier.padding(horizontal = rowPadding).padding(bottom = Tokens.Space.m))
        }
    }
    // A forwarded message (#3901) goes before the first message: its card over it.
    usableForward(state.context)?.let { context ->
        item("forward") {
            val refs = remember(context) { ForwardMessage.readAll(context) }
            ForwardComposerCards(refs, singleLines = 4, onRemove = if (state.locked) null else ({ removed ->
                model.forwardContext((refs - removed.toSet()).takeIf { it.isNotEmpty() }?.joinToString("\n") { it.xml() })
            }))
        }
    }
    item("prompt") {
        JTextField(state.prompt, model::prompt, enabled = !state.locked,
            label = stringResource(when {
                state.promptRequired -> R.string.agents_new_first_message_codex
                state.agentType == "codex" -> R.string.agents_new_first_message_codex_optional
                else -> R.string.agents_new_first_message
            }),
            minLines = 3, maxLines = 8, modifier = Modifier.fillMaxWidth().focusRequester(prompt))
    }
    // Photos and files for the first message (#2321, iOS NewAgentAttachmentRows), under it.
    item("attachments") { NewAgentAttachmentRows(state, model, pickers) }
}

/** What following the configuration starts: the configured provider and model, and whether this machine has that launcher. */
private fun followSummary(res: Resources, state: NewAgentState): String {
    val detail = state.follow ?: return ""
    val eff = detail.purpose.effective
    val effIsOrch = state.configuredLauncher?.agentType == "agy" &&
        OrchestratorModelLogic.isOrchestratorModelId(eff.model)
    val separator = res.getString(R.string.agents_new_summary_separator)
    val notConfigured = res.getString(R.string.agents_new_not_configured)
    val baseSummary = if (effIsOrch) {
        val orchSummary = OrchestratorModelLogic.formatSummary(
            config = eff.orchestrator,
            models = state.modelList?.models.orEmpty(),
            plannerLabel = res.getString(R.string.agents_orch_planner_short),
            executorLabel = res.getString(R.string.agents_orch_executor_short),
        ).takeIf(String::isNotEmpty)
        listOfNotNull(
            eff.provider?.takeIf { it.isNotBlank() }?.let { id ->
                detail.providers.firstOrNull { it.id == id }?.displayName ?: id
            },
            eff.model?.takeIf { it.isNotBlank() },
            orchSummary,
        ).joinToString(separator)
            .ifEmpty { notConfigured }
    } else {
        detail.purpose.summaryParts(detail.providers).joinToString(separator)
            .ifEmpty { notConfigured }
    }
    val resolvedMode = state.resolvedDefaultPermissionMode
    val followingPermissionDefault = (state.claudeModes && state.selection.mode.isEmpty()) ||
        (state.providerModes != null && state.providerMode.isEmpty())
    val summary = if (baseSummary != notConfigured && resolvedMode != null && followingPermissionDefault) {
        baseSummary + separator + resolvedPermissionModeLabel(res, resolvedMode)
    } else {
        baseSummary
    }
    val provider = detail.purpose.effective.provider.orEmpty()
    val missing = provider.startsWith("launcher.") && state.launchers.isNotEmpty() && state.configuredLauncher == null
    val text = if (missing) res.getString(R.string.agents_new_launcher_missing, summary) else summary
    // The configured launcher is blocked here (#4530, iOS LauncherBlockLine): said under it; Start stays possible.
    return state.configuredLauncher?.block?.let { text + "\n" + res.getString(it.reason) } ?: text
}

@Composable
private fun NewAgentFooter(
    state: NewAgentState,
    model: NewAgentViewModel,
    online: Boolean,
    blocker: NewAgentStartBlocker?,
    modifier: Modifier,
    onLocateBlocker: ((NewAgentStartBlocker) -> Unit)? = null,
) {
    Column(modifier, verticalArrangement = Arrangement.spacedBy(8.dp.dense)) {
        if (state.pending != null) PendingBadge(if (state.starting) PendingStatus.Verifying else PendingStatus.Unconfirmed)
        state.error?.let { Text(it.resolve(), color = PersonaTheme.palette.ink2, style = PersonaTheme.type.callout) }
        if (state.browsing && !online) {
            Text(stringResource(R.string.agents_new_offline_footer), color = PersonaTheme.palette.ink2, style = PersonaTheme.type.callout)
        }
        // Where this start goes when the computer starts new Agents as Orca chats (#17650): said over Start
        state.opensAsOrcaChat?.takeIf { state.pending == null && !state.browsing }?.let {
            Text(stringResource(if (it.dropped) R.string.agents_new_opens_orca_chat_own else R.string.agents_new_opens_orca_chat, it.title),
                Modifier.testTag("newAgent.orcaChat"), color = PersonaTheme.palette.ink2, style = PersonaTheme.type.callout)
        }
        // A launcher picked that the workspace's engine lacks went back to that engine's default (#19313)
        state.hostDropped?.takeIf { state.pending == null && !state.browsing }?.let {
            Text(it.resolve(), Modifier.testTag("newAgent.hostDropped"), color = PersonaTheme.palette.ink2, style = PersonaTheme.type.callout)
        }
        if (!state.browsing && blocker != null) {
            NewAgentStartBlockerBanner(
                blocker = blocker,
                onLocate = onLocateBlocker?.takeIf { blocker.target != null && !blocker.transient }?.let { locate -> { locate(blocker) } },
            )
        }
        if (state.browsing) {
            JButton(stringResource(R.string.agents_new_use_directory), { model.closeBrowser(use = true) }, enabled = state.browser != null && !state.loading, modifier = Modifier.fillMaxWidth())
        } else {
            val startLabel = when {
                state.pending != null -> stringResource(R.string.agents_new_retry_check)
                state.runCount > 1 -> stringResource(R.string.agents_new_start_runs, state.runCount)
                else -> stringResource(R.string.agents_new_start)
            }
            JButton(startLabel, model::submit, loading = state.starting,
                enabled = !state.starting && blocker == null,
                modifier = Modifier.fillMaxWidth())
        }
    }
}

@Composable
private fun NewAgentStartBlockerBanner(
    blocker: NewAgentStartBlocker,
    onLocate: (() -> Unit)?,
) {
    val text = blocker.message.resolve()
    val (inlineTone, icon) = when (blocker.tone) {
        NewAgentStartBlockerTone.Busy -> InlineTone.Busy to null
        NewAgentStartBlockerTone.Info -> InlineTone.Busy to PersonaIcons.info
        NewAgentStartBlockerTone.Error -> InlineTone.Failed to null
    }
    val locateLabel = stringResource(R.string.agents_new_blocker_locate)
    val statusModifier = if (onLocate != null) {
        Modifier
            .clip(PersonaTheme.shapes.controlShape)
            .heightIn(min = Tokens.MinTouch.android)
            .clickable(role = Role.Button, onClickLabel = locateLabel, onClick = onLocate)
    } else {
        Modifier
    }
    val trailing: (@Composable () -> Unit)? = if (onLocate != null) {
        {
            val tint = if (inlineTone == InlineTone.Failed) PersonaTheme.palette.danger.text else PersonaTheme.palette.ink3
            JIcon(PersonaIcons.disclosure, null, size = Tokens.Size.markS, tint = tint, decorative = true)
        }
    } else null
    val banner: @Composable () -> Unit = {
        JInlineStatus(
            text = text,
            modifier = statusModifier.testTag("newAgent.startBlocker"),
            tone = inlineTone,
            icon = icon,
            action = trailing,
        )
    }
    val legacyTag = blocker.legacyTag
    if (legacyTag != null) {
        Box(Modifier.testTag(legacyTag)) { banner() }
    } else {
        banner()
    }
}

/** A folder, a launcher or the configuration to follow, an online machine, valid Orchestrator roles, a first message when required, and attachments ready to go. */
internal fun startable(state: NewAgentState, machines: List<Machine>): Boolean =
    firstStartBlocker(state, machines) == null

internal fun String.agentLabel() = when {
    this == "claude" -> "Claude Code"
    this == "codex" -> "Codex"
    isTraeCliId(this) -> TraeCliDisplayName
    else -> this
}

/**
 * What the "Agent type" list calls a launcher's agent type ([agentLabel]): Paseo's providers other than Claude Code and
 * Codex ([PaseoAgent], each listed under it by its own name) together as "Other agents", never the engine's id (#8143).
 */
@Composable
internal fun agentTypeTitle(type: String): String =
    if (type == PaseoAgent) stringResource(R.string.agents_new_type_other) else type.agentLabel()

/** A launcher row's line naming what it runs; descriptor display name wins, none for a Paseo provider ([PaseoAgent], #8143). */
internal fun launcherAgentLine(launcher: AgentLauncher): String? =
    launcher.driver?.displayName?.trim()?.takeIf(String::isNotEmpty)
        ?: launcher.agentType.takeUnless { it == PaseoAgent }?.agentLabel()
internal val permissionModes = listOf("" to R.string.agents_mode_follow, "default" to R.string.agents_mode_default,
    "acceptEdits" to R.string.agents_mode_accept_edits, "plan" to R.string.agents_mode_plan, "auto" to R.string.agents_mode_auto,
    "bypassPermissions" to R.string.agents_mode_bypass)
internal val effortLevels = listOf("" to R.string.agents_mode_follow, "low" to R.string.agents_effort_low, "medium" to R.string.agents_effort_medium,
    "high" to R.string.agents_effort_high, "xhigh" to R.string.agents_effort_xhigh, "max" to R.string.agents_effort_max)
internal val effortLabelRes: Map<String, Int> = mapOf(
    "" to R.string.agents_mode_follow,
    "minimal" to persona.feature.chat.R.string.chat_modes_effort_minimal,
    "low" to R.string.agents_effort_low,
    "medium" to R.string.agents_effort_medium,
    "high" to R.string.agents_effort_high,
    "xhigh" to R.string.agents_effort_xhigh,
    "max" to R.string.agents_effort_max,
    "ultra" to persona.feature.chat.R.string.chat_modes_effort_ultra,
)

internal fun resolvedPermissionModeLabel(res: Resources, id: String): String {
    val resId = permissionModes.firstOrNull { it.first == id }?.second
    return if (resId != null && resId != 0) res.getString(resId) else id
}

internal fun resolvedPermissionModeDetail(res: Resources, id: String): String = when (id) {
    "default" -> res.getString(persona.feature.chat.R.string.chat_modes_default_detail)
    "acceptEdits" -> res.getString(persona.feature.chat.R.string.chat_modes_accept_edits_detail)
    "plan" -> res.getString(persona.feature.chat.R.string.chat_modes_plan_detail)
    "auto" -> res.getString(persona.feature.chat.R.string.chat_modes_auto_detail)
    "bypassPermissions" -> res.getString(persona.feature.chat.R.string.chat_modes_bypass_detail_running)
    else -> ""
}

internal fun labeledPermissionChoices(
    res: Resources,
    options: List<Pair<String, Int>>,
    resolvedDefaultMode: String?,
): List<Pair<String, String>> = options.map { (id, labelRes) ->
    val label = when {
        id.isEmpty() && !resolvedDefaultMode.isNullOrBlank() ->
            res.getString(R.string.agents_mode_follow_resolved, resolvedPermissionModeLabel(res, resolvedDefaultMode))
        labelRes != 0 -> res.getString(labelRes)
        else -> id
    }
    id to label
}

@Composable
private fun PermissionModeHintLine(
    selectedMode: String,
    resolvedDefaultMode: String?,
    providerFallback: Boolean,
) {
    val resources = agentResources()
    val effectiveMode = selectedMode.ifEmpty { resolvedDefaultMode.orEmpty() }
    val caution = effectiveMode == "bypassPermissions"
    val text = when {
        selectedMode == "bypassPermissions" -> stringResource(R.string.agents_new_bypass_warning)
        selectedMode.isEmpty() && !resolvedDefaultMode.isNullOrBlank() -> {
            val modeLabel = resolvedPermissionModeLabel(resources, resolvedDefaultMode)
            val detail = resolvedPermissionModeDetail(resources, resolvedDefaultMode)
            if (detail.isNotEmpty()) {
                stringResource(R.string.agents_new_permission_mode_resolved, modeLabel, detail)
            } else {
                modeLabel
            }
        }
        providerFallback -> stringResource(R.string.agents_new_provider_mode_hint)
        else -> stringResource(R.string.agents_new_permission_mode_hint)
    }
    Text(
        text = text,
        modifier = Modifier.testTag("newAgent.permissionModeHint"),
        color = if (caution) PersonaTheme.palette.cautionText else PersonaTheme.palette.ink2,
        style = PersonaTheme.type.caption,
    )
}

@Composable
private fun LabeledChoiceMenu(
    title: String,
    value: String,
    options: List<Pair<String, String>>,
    enabled: Boolean,
    onSelect: (String) -> Unit,
    modifier: Modifier = Modifier,
) {
    var expanded by remember { mutableStateOf(false) }
    val display = options.firstOrNull { it.first == value }?.second ?: value
    val useSubtitle = display.length > 16
    JRow(
        title,
        modifier = modifier,
        subtitle = if (useSubtitle) display else null,
        subtitleLines = 2,
        value = if (useSubtitle) null else display,
        enabled = enabled,
        onClick = { expanded = true },
    )
    if (expanded) JActionSheet(
        options.map { (id, label) -> JAction(label, checked = id == value, onClick = { onSelect(id) }) },
        { expanded = false },
        title = title,
    )
}

@Composable
private fun ChoiceMenu(title: String, value: String, options: List<Pair<String, Int>>, enabled: Boolean, onSelect: (String) -> Unit) {
    var expanded by remember { mutableStateOf(false) }
    val display = options.firstOrNull { it.first == value }?.let { (id, resId) -> if (resId != 0) stringResource(resId) else id } ?: value
    JRow(title, value = display, enabled = enabled, onClick = { expanded = true })
    if (expanded) JActionSheet(options.map { (id, label) -> JAction(if (label != 0) stringResource(label) else id, checked = id == value, onClick = { onSelect(id) }) },
        { expanded = false }, title = title)
}
