package persona.feature.assistant.settings

import android.content.res.Resources
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.text.style.TextOverflow
import kotlinx.coroutines.launch
import persona.core.contracts.api.CapabilityBudgetClient
import persona.core.contracts.api.CapabilityBudgetProjection
import persona.core.contracts.api.CapabilityBudgetSource
import persona.core.contracts.api.CapabilityBudgetUnit
import persona.core.contracts.api.CapabilityLoadingReason
import persona.core.contracts.api.CapabilityLoadingState
import persona.core.contracts.api.CapabilityPinMode
import persona.core.contracts.api.CapabilityRecommendation
import persona.core.contracts.api.CapabilityScene
import persona.core.contracts.api.CapabilitySource
import persona.core.contracts.api.CapabilityUsage
import persona.core.contracts.api.CapabilityUsageEntry
import persona.core.contracts.api.CapabilityVisibility
import persona.core.contracts.api.CapabilityWindow
import persona.core.contracts.api.CustomMcpEnvEntry
import persona.core.contracts.api.CustomMcpFormInput
import persona.core.contracts.api.ManagedMcpServer
import persona.core.contracts.api.McpServerEnablement
import persona.core.contracts.api.McpServerSource
import persona.core.contracts.api.McpServerUpdate
import persona.core.contracts.api.McpTransport
import persona.core.contracts.api.ToolSurfaceMode
import persona.core.contracts.api.ToolSurfaceSource
import persona.core.contracts.api.ToolSurfaceStatus
import persona.core.contracts.api.buildCustomMcpServerUpdate
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JCard
import persona.core.designsystem.JChip
import persona.core.designsystem.JDialog
import persona.core.designsystem.JEmptyState
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JIcon
import persona.core.designsystem.JLinearProgress
import persona.core.designsystem.JListPage
import persona.core.designsystem.JLoading
import persona.core.designsystem.JNotice
import persona.core.designsystem.JRow
import persona.core.designsystem.JSearchField
import persona.core.designsystem.JSecretField
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.JSegment
import persona.core.designsystem.JSegmented
import persona.core.designsystem.JSheet
import persona.core.designsystem.JSwitch
import persona.core.designsystem.JSwitchRow
import persona.core.designsystem.JTag
import persona.core.designsystem.JTextField
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.Tone
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.stableAlpha
import persona.feature.assistant.R
import kotlin.math.min
import kotlin.math.roundToInt

private enum class CapabilitiesSectionTab { Tools, Mcp }

private data class McpEditorModal(
    val server: ManagedMcpServer?,
    val nonce: Int,
)

/**
 * Full Settings › Skills page combining Eager Context Budget, Tool Surface mode toggle,
 * scene/window-scoped Persona tool pinning & visibility, managed MCP server CRUD, and the
 * existing read-only local machine skills list (gracefully degrading on older hubs).
 */
@Composable
internal fun SkillsPart(
    skillsState: SkillsState,
    capState: SkillsCapabilitiesUiState,
    machineName: String,
    onBack: () -> Unit,
    onRefresh: () -> Unit,
    onWindowChange: (CapabilityWindow) -> Unit,
    onSceneChange: (CapabilityScene) -> Unit,
    onToolSurfaceChange: (ToolSurfaceMode) -> Unit,
    onToolPinChange: (CapabilityUsageEntry, CapabilityPinMode) -> Unit,
    onToolVisibilityToggle: (String, Boolean) -> Unit,
    onResetAllPins: () -> Unit,
    onSaveMcpServer: suspend (McpServerUpdate, Boolean) -> String?,
    onRetryUsage: () -> Unit,
    onRetrySurface: () -> Unit,
    onRetryMcp: () -> Unit,
    initialTabIsMcp: Boolean = false,
    initialOpenMcpEditor: Boolean = false,
    initialEditMcpServer: ManagedMcpServer? = null,
) {
    val resources = LocalResources.current
    val scope = rememberCoroutineScope()
    val skills = skillsState.list?.skills.orEmpty()
    val machine = skillsState.list?.machine?.takeIf { it.isNotBlank() } ?: machineName

    var activeTab by rememberSaveable { mutableStateOf(if (initialTabIsMcp) CapabilitiesSectionTab.Mcp else CapabilitiesSectionTab.Tools) }
    var toolQuery by rememberSaveable { mutableStateOf("") }
    var mcpQuery by rememberSaveable { mutableStateOf("") }
    var expandedTool by rememberSaveable { mutableStateOf<String?>(null) }
    var projectionExpanded by rememberSaveable { mutableStateOf(false) }

    var pendingSurfaceMode by remember { mutableStateOf<ToolSurfaceMode?>(null) }
    var confirmResetOpen by remember { mutableStateOf(false) }
    var deletingServer by remember { mutableStateOf<ManagedMcpServer?>(null) }
    var editorModal by remember {
        mutableStateOf(
            if (initialOpenMcpEditor || initialEditMcpServer != null) {
                McpEditorModal(server = initialEditMcpServer, nonce = 1)
            } else {
                null
            },
        )
    }

    val filteredTools = remember(capState.toolEntries, toolQuery) {
        val q = toolQuery.trim().lowercase()
        val list = if (q.isEmpty()) capState.toolEntries else capState.toolEntries.filter { entry ->
            entry.name.lowercase().contains(q) ||
                entry.source.wire.contains(q) ||
                (entry.description?.lowercase()?.contains(q) == true)
        }
        list.sortedWith(
            compareByDescending<CapabilityUsageEntry> { it.counts.callsTotal }
                .thenByDescending { it.schemaBytes }
                .thenBy { it.name },
        )
    }

    val allMcpServers = capState.mcpServers?.servers.orEmpty()
    val filteredMcp = remember(allMcpServers, mcpQuery) {
        val q = mcpQuery.trim().lowercase()
        if (q.isEmpty()) allMcpServers else allMcpServers.filter { srv ->
            srv.name.lowercase().contains(q) ||
                (srv.extensionId?.lowercase()?.contains(q) == true) ||
                (srv.command?.lowercase()?.contains(q) == true) ||
                (srv.urlHost?.lowercase()?.contains(q) == true)
        }
    }

    val refreshing = (skillsState.loading && skillsState.list != null) ||
        (capState.usageLoading && capState.usage != null) ||
        (capState.mcpLoading && capState.mcpServers != null)

    JListPage(
        title = stringResource(R.string.assistant_settings_skills),
        onBack = onBack,
        refreshing = refreshing,
        onRefresh = onRefresh,
    ) {
        capState.notice?.let { notice ->
            item("cap-notice") {
                JNotice(
                    text = notice.text.resolve(resources),
                    modifier = Modifier.testTag("cap-notice"),
                    status = if (notice.error) Status.NeedsYou else Status.Unread,
                )
            }
        }

        // Only render capability management sections when the hub supports at least one endpoint.
        if (!capState.isLegacyHub) {
            if (!capState.surfaceUnsupported && !capState.surfaceForbidden) {
                if (capState.toolSurface != null && capState.toolSurface.isKnownModes) {
                    item("cap-tool-surface") {
                        ToolSurfaceCard(
                            status = capState.toolSurface,
                            saving = capState.surfaceSaving,
                            onRequestMode = { next -> pendingSurfaceMode = next },
                        )
                    }
                } else if (capState.surfaceError != null) {
                    item("cap-surface-error") {
                        JNotice(
                            text = capState.surfaceError.ifBlank { stringResource(R.string.assistant_cap_surface_save_failed) },
                            status = Status.NeedsYou,
                            actionLabel = stringResource(R.string.assistant_settings_retry),
                            onAction = onRetrySurface,
                        )
                    }
                }
            }

            if (!capState.usageUnsupported) {
                item("cap-budget-header") {
                    JSectionHeader(stringResource(R.string.assistant_cap_budget_title))
                }
                item("cap-budget-card") {
                    CapabilitiesBudgetCard(
                        state = capState,
                        projectionExpanded = projectionExpanded,
                        onToggleProjection = { projectionExpanded = !projectionExpanded },
                        onWindowChange = onWindowChange,
                        onSceneChange = onSceneChange,
                        onRequestResetAll = { confirmResetOpen = true },
                        onRetry = onRetryUsage,
                    )
                }
            }

            if (!capState.usageUnsupported || !capState.mcpUnsupported) {
                item("cap-tabs") {
                    val tabOptions = listOf(
                        JSegment(
                            stringResource(R.string.assistant_cap_tab_tools),
                            count = if (capState.usageUnsupported || capState.usageForbidden) null else capState.toolEntries.size,
                        ),
                        JSegment(
                            stringResource(R.string.assistant_cap_tab_mcp),
                            count = if (capState.mcpUnsupported || capState.mcpForbidden) null else allMcpServers.size,
                        ),
                    )
                    JSegmented(
                        options = tabOptions,
                        selected = if (activeTab == CapabilitiesSectionTab.Tools) 0 else 1,
                        onSelect = { index ->
                            activeTab = if (index == 0) CapabilitiesSectionTab.Tools else CapabilitiesSectionTab.Mcp
                        },
                        modifier = Modifier.fillMaxWidth().padding(top = Tokens.Space.m).testTag("cap-section-tabs"),
                        compact = true,
                    )
                }

                if (activeTab == CapabilitiesSectionTab.Tools) {
                    toolsSectionItems(
                        state = capState,
                        tools = filteredTools,
                        query = toolQuery,
                        expandedTool = expandedTool,
                        onQueryChange = { toolQuery = it },
                        onToggleExpand = { name -> expandedTool = if (expandedTool == name) null else name },
                        onSelectMainScene = { onSceneChange(CapabilityScene.MAIN) },
                        onToolPinChange = onToolPinChange,
                        onToolVisibilityToggle = onToolVisibilityToggle,
                        onRetry = onRetryUsage,
                    )
                } else {
                    mcpSectionItems(
                        state = capState,
                        servers = filteredMcp,
                        query = mcpQuery,
                        onQueryChange = { mcpQuery = it },
                        onAdd = { editorModal = McpEditorModal(server = null, nonce = (editorModal?.nonce ?: 0) + 1) },
                        onEdit = { srv -> editorModal = McpEditorModal(server = srv, nonce = (editorModal?.nonce ?: 0) + 1) },
                        onDelete = { srv -> deletingServer = srv },
                        onToggleEnabled = { srv, nextOn ->
                            scope.launch {
                                val _ = onSaveMcpServer(
                                    McpServerUpdate(
                                        name = srv.name,
                                        source = McpServerSource.CUSTOM,
                                        enabled = McpServerEnablement.fromBoolean(nextOn),
                                    ),
                                    false,
                                )
                            }
                        },
                        onPinChange = { srv, nextMode ->
                            val update = if (srv.source == McpServerSource.CUSTOM) {
                                McpServerUpdate(name = srv.name, source = McpServerSource.CUSTOM, pinMode = nextMode)
                            } else {
                                McpServerUpdate(
                                    name = srv.name,
                                    source = McpServerSource.EXTENSION,
                                    extensionId = srv.extensionId,
                                    pinMode = nextMode,
                                )
                            }
                            scope.launch { val _ = onSaveMcpServer(update, srv.pinOverride != null) }
                        },
                        onRetry = onRetryMcp,
                    )
                }
            }
        }

        // Preserve existing read-only local machine skills list below (zero regression for legacy hubs & tests).
        if (!capState.isLegacyHub) {
            item("local-skills-header") {
                JSectionHeader(
                    title = stringResource(R.string.assistant_cap_local_skills_header),
                    count = skills.size.takeIf { it > 0 },
                )
            }
        }
        if (skillsState.list == null && skillsState.loading) {
            item("loading") { JLoading(text = stringResource(R.string.assistant_settings_loading)) }
        }
        if (skillsState.empty) {
            item("empty") {
                if (skillsState.failed) {
                    JEmptyState(
                        stringResource(R.string.assistant_settings_skills_failed_title),
                        skillsState.reason ?: stringResource(R.string.assistant_settings_skills_failed_text),
                        icon = PersonaIcons.skills,
                        action = { JButton(stringResource(R.string.assistant_settings_retry), onRefresh, kind = JButtonKind.Secondary) },
                    )
                } else {
                    JEmptyState(
                        stringResource(R.string.assistant_settings_skills_empty_title),
                        stringResource(R.string.assistant_settings_skills_empty_text, machine),
                        icon = PersonaIcons.skills,
                    )
                }
            }
        }
        itemsIndexed(skills, key = { _, skill -> "skill-${skill.name}" }) { index, skill ->
            JGroupItem(GroupPosition.of(index, skills.size)) {
                JRow(
                    skill.name,
                    subtitle = skill.description?.takeIf { it.isNotBlank() },
                    subtitleLines = 3,
                    leadingIcon = PersonaIcons.skills,
                    trailing = {
                        JTag(
                            stringResource(
                                if (skill.builtin) R.string.assistant_settings_skills_builtin
                                else R.string.assistant_settings_skills_user,
                            ),
                        )
                    },
                )
            }
        }
        if (skills.isNotEmpty()) {
            item("caption") { Caption(stringResource(R.string.assistant_settings_skills_caption, machine)) }
        }
    }

    // Tool Surface confirmation dialog
    pendingSurfaceMode?.let { target ->
        val scopeText = stringResource(
            if (capState.toolSurface?.includesDirections == true) R.string.assistant_cap_surface_scope_directions
            else R.string.assistant_cap_surface_scope_main,
        )
        val bodyText = stringResource(
            if (target == ToolSurfaceMode.COMPACT) R.string.assistant_cap_surface_confirm_compact
            else R.string.assistant_cap_surface_confirm_legacy,
        )
        JDialog(
            onDismiss = { if (!capState.surfaceSaving) pendingSurfaceMode = null },
            title = stringResource(R.string.assistant_cap_surface_confirm_title),
            text = "$scopeText $bodyText",
            confirm = stringResource(R.string.assistant_cap_surface_confirm_action) to {
                pendingSurfaceMode = null
                onToolSurfaceChange(target)
            },
            dismiss = stringResource(R.string.assistant_settings_cancel) to { pendingSurfaceMode = null },
            confirmEnabled = !capState.surfaceSaving,
            confirmLoading = capState.surfaceSaving,
        )
    }

    // Reset-all pinning confirmation dialog
    if (confirmResetOpen) {
        JDialog(
            onDismiss = { if (!capState.resetting) confirmResetOpen = false },
            title = stringResource(R.string.assistant_cap_reset_title),
            text = stringResource(R.string.assistant_cap_reset_text),
            confirm = stringResource(R.string.assistant_cap_reset_confirm) to {
                confirmResetOpen = false
                onResetAllPins()
            },
            dismiss = stringResource(R.string.assistant_settings_cancel) to { confirmResetOpen = false },
            destructive = true,
            confirmEnabled = !capState.resetting,
            confirmLoading = capState.resetting,
        )
    }

    // Delete custom MCP server confirmation dialog
    deletingServer?.let { target ->
        val deleteBusy = capState.busyKey == "mcp:${target.source.wire}:${target.name}"
        JDialog(
            onDismiss = { if (!deleteBusy) deletingServer = null },
            title = stringResource(R.string.assistant_cap_mcp_delete_title, target.name),
            text = stringResource(R.string.assistant_cap_mcp_delete_text),
            confirm = stringResource(R.string.assistant_cap_mcp_delete_confirm) to {
                scope.launch {
                    val err = onSaveMcpServer(
                        McpServerUpdate(name = target.name, source = McpServerSource.CUSTOM, delete = true),
                        false,
                    )
                    if (err == null) deletingServer = null
                }
            },
            dismiss = stringResource(R.string.assistant_settings_cancel) to { deletingServer = null },
            destructive = true,
            confirmEnabled = !deleteBusy,
            confirmLoading = deleteBusy,
        )
    }

    // Add / Edit custom MCP server bottom sheet
    editorModal?.let { modal ->
        ManagedMcpEditorSheet(
            keyNonce = modal.nonce,
            existing = modal.server,
            onDismiss = { editorModal = null },
            onSubmit = { update ->
                val err = onSaveMcpServer(update, false)
                if (err == null) editorModal = null
                err
            },
        )
    }
}

@Composable
private fun ToolSurfaceCard(
    status: ToolSurfaceStatus,
    saving: Boolean,
    onRequestMode: (ToolSurfaceMode) -> Unit,
) {
    val locked = status.isLockedByFile
    val scopeText = stringResource(
        if (status.includesDirections) R.string.assistant_cap_surface_scope_directions
        else R.string.assistant_cap_surface_scope_main,
    )
    val activeModeLabel = stringResource(
        if (status.effectiveMode == ToolSurfaceMode.COMPACT) R.string.assistant_cap_surface_compact
        else R.string.assistant_cap_surface_legacy,
    )
    val detailHint = buildString {
        append(scopeText)
        append(" ")
        append(stringResource(R.string.assistant_cap_surface_active, activeModeLabel))
        append(" ")
        append(
            stringResource(
                if (status.source == ToolSurfaceSource.LOAD_ALL_TOOLS) R.string.assistant_cap_surface_paused
                else R.string.assistant_cap_surface_hint,
            ),
        )
        if (locked) {
            append(" ")
            append(stringResource(R.string.assistant_cap_surface_file))
        }
    }
    JGroupItem(GroupPosition.Single) {
        JSwitchRow(
            title = stringResource(R.string.assistant_cap_surface_title),
            checked = status.displayMode == ToolSurfaceMode.COMPACT,
            onCheckedChange = { compactOn ->
                onRequestMode(if (compactOn) ToolSurfaceMode.COMPACT else ToolSurfaceMode.LEGACY)
            },
            modifier = Modifier.testTag("cap-tool-surface-switch"),
            subtitle = detailHint,
            leadingIcon = PersonaIcons.options,
            enabled = !locked && !saving,
            titleLines = Int.MAX_VALUE,
            subtitleLines = Int.MAX_VALUE,
        )
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun CapabilitiesBudgetCard(
    state: SkillsCapabilitiesUiState,
    projectionExpanded: Boolean,
    onToggleProjection: () -> Unit,
    onWindowChange: (CapabilityWindow) -> Unit,
    onSceneChange: (CapabilityScene) -> Unit,
    onRequestResetAll: () -> Unit,
    onRetry: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val resources = LocalResources.current
    val usage = state.usage
    val aggregate = state.scene == CapabilityScene.ALL
    val eagerBytes = usage?.eagerContextBytes ?: 0
    val budgetBytes = usage?.recommendedBudgetBytes ?: 0
    val ratio = if (budgetBytes > 0) eagerBytes.toFloat() / budgetBytes.toFloat() else 0f
    val pct = if (budgetBytes > 0) (ratio * 100f).roundToInt() else 0
    val overBudget = !aggregate && budgetBytes > 0 && eagerBytes > budgetBytes
    val nearBudget = !overBudget && !aggregate && ratio >= 0.85f
    val projection = if (aggregate) null else usage?.budgetProjection?.takeIf {
        it.unit == CapabilityBudgetUnit.WEIGHTED_BYTES && it.profiles.isNotEmpty()
    }

    JCard(Modifier.fillMaxWidth().testTag("cap-budget-card")) {
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.m)) {
            when {
                state.usageForbidden -> {
                    JNotice(
                        text = stringResource(R.string.assistant_cap_forbidden),
                        status = Status.NeedsYou,
                    )
                }
                state.usageLoading && usage == null -> {
                    JLoading(text = stringResource(R.string.assistant_settings_loading))
                }
                state.usageError != null && usage == null -> {
                    JNotice(
                        text = state.usageError.ifBlank { stringResource(R.string.assistant_cap_tools_load_failed) },
                        status = Status.NeedsYou,
                        actionLabel = stringResource(R.string.assistant_settings_retry),
                        onAction = onRetry,
                    )
                }
                aggregate -> {
                    AggregateBudgetContent(
                        usage = usage,
                        resources = resources,
                        onEditMain = { onSceneChange(CapabilityScene.MAIN) },
                    )
                }
                else -> {
                    ConcreteBudgetContent(
                        eagerBytes = eagerBytes,
                        budgetBytes = budgetBytes,
                        pct = pct,
                        ratio = ratio,
                        overBudget = overBudget,
                        nearBudget = nearBudget,
                        usage = usage,
                        projection = projection,
                        projectionExpanded = projectionExpanded,
                        onToggleProjection = onToggleProjection,
                        resources = resources,
                    )
                }
            }

            // Window toggle (7d / 30d)
            val windowOptions = listOf(
                JSegment(stringResource(R.string.assistant_cap_window_7d)),
                JSegment(stringResource(R.string.assistant_cap_window_30d)),
            )
            JSegmented(
                options = windowOptions,
                selected = if (state.window == CapabilityWindow.DAYS_30) 1 else 0,
                onSelect = { idx ->
                    onWindowChange(if (idx == 1) CapabilityWindow.DAYS_30 else CapabilityWindow.DAYS_7)
                },
                modifier = Modifier.fillMaxWidth().testTag("cap-window-selector"),
                compact = true,
            )

            // Scene selector chips (wrap cleanly at 360dp)
            FlowRow(
                modifier = Modifier.fillMaxWidth().testTag("cap-scene-selector"),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                CapabilityScene.CHOICES.forEach { sceneOption ->
                    JChip(
                        text = sceneLabel(sceneOption),
                        selected = state.scene == sceneOption,
                        onClick = { onSceneChange(sceneOption) },
                        modifier = Modifier.testTag("cap-scene-${sceneOption.wire}"),
                        role = Role.Tab,
                    )
                }
            }

            if (!aggregate && !state.usageForbidden) {
                val count = state.overrideCount
                JButton(
                    text = if (count > 0) {
                        stringResource(R.string.assistant_cap_reset_defaults_count, count)
                    } else {
                        stringResource(R.string.assistant_cap_reset_defaults)
                    },
                    onClick = onRequestResetAll,
                    modifier = Modifier.fillMaxWidth().testTag("cap-reset-all-button"),
                    kind = JButtonKind.Secondary,
                    size = JButtonSize.Small,
                    icon = PersonaIcons.undo,
                    enabled = count > 0 && !state.resetting,
                    loading = state.resetting,
                )
            }

            if (state.usageError != null && usage != null) {
                JNotice(
                    text = state.usageError.ifBlank { stringResource(R.string.assistant_cap_tools_load_failed) },
                    status = Status.NeedsYou,
                    actionLabel = stringResource(R.string.assistant_settings_retry),
                    onAction = onRetry,
                )
            }
        }
    }
}

@Composable
private fun AggregateBudgetContent(
    usage: CapabilityUsage?,
    resources: Resources,
    onEditMain: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val totals = usage?.totals
    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.SpaceBetween,
        ) {
            Text(
                text = stringResource(R.string.assistant_cap_aggregate_title),
                style = PersonaTheme.type.label,
                color = palette.ink,
                modifier = Modifier.weight(1f),
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
            JTag(stringResource(R.string.assistant_cap_aggregate_badge))
        }
        Text(
            text = stringResource(R.string.assistant_cap_aggregate_caption),
            style = PersonaTheme.type.caption,
            color = palette.ink3,
        )
        if (totals != null) {
            Text(
                text = stringResource(
                    R.string.assistant_cap_aggregate_stats,
                    totals.callsTotal,
                    totals.callsDirect,
                    totals.callsFolded,
                    formatRatePercent(totals.errorRate),
                    formatDuration(resources, totals.avgDurationMs),
                ),
                style = PersonaTheme.type.caption,
                color = if (totals.callsError > 0) palette.danger.text else palette.ink2,
            )
        }
        JNotice(
            text = stringResource(R.string.assistant_cap_aggregate_hint),
            modifier = Modifier.testTag("cap-aggregate-readonly-notice"),
            status = Status.Unknown,
            actionLabel = stringResource(R.string.assistant_cap_aggregate_edit_main),
            onAction = onEditMain,
        )
    }
}

@Composable
private fun ConcreteBudgetContent(
    eagerBytes: Int,
    budgetBytes: Int,
    pct: Int,
    ratio: Float,
    overBudget: Boolean,
    nearBudget: Boolean,
    usage: CapabilityUsage?,
    projection: CapabilityBudgetProjection?,
    projectionExpanded: Boolean,
    onToggleProjection: () -> Unit,
    resources: Resources,
) {
    val palette = PersonaTheme.palette
    val barTone = when {
        overBudget -> Tone.Danger
        nearBudget -> Tone.Caution
        else -> null
    }
    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.SpaceBetween,
        ) {
            val usedLabel = formatBytes(resources, eagerBytes)
            val limitLabel = if (budgetBytes > 0) formatBytes(resources, budgetBytes) else "—"
            Text(
                text = "$usedLabel / $limitLabel",
                style = PersonaTheme.type.title,
                color = if (overBudget) palette.danger.text else palette.ink,
                modifier = Modifier.weight(1f).testTag("cap-budget-figures"),
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
            JTag(
                text = stringResource(R.string.assistant_cap_budget_pct, pct),
                tone = when {
                    overBudget -> Tone.Danger
                    nearBudget -> Tone.Caution
                    else -> Tone.Neutral
                },
            )
        }

        JLinearProgress(
            progress = ratio.coerceIn(0f, 1f),
            modifier = Modifier.fillMaxWidth().testTag("cap-budget-progress"),
            tone = barTone,
        )

        Text(
            text = when {
                overBudget -> stringResource(R.string.assistant_cap_budget_over)
                projection != null -> stringResource(R.string.assistant_cap_budget_weighted)
                else -> stringResource(R.string.assistant_cap_budget_caption)
            },
            style = PersonaTheme.type.caption,
            color = if (overBudget) palette.cautionText else palette.ink3,
        )

        usage?.totals?.let { totals ->
            Text(
                text = stringResource(
                    R.string.assistant_cap_totals_calls,
                    totals.callsTotal,
                    totals.callsDirect,
                    totals.callsFolded,
                ),
                style = PersonaTheme.type.caption,
                color = palette.ink2,
            )
        }

        if (projection != null) {
            Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .clickable(role = Role.Button, onClick = onToggleProjection)
                        .padding(vertical = Tokens.Space.xxs)
                        .testTag("cap-budget-projection-toggle"),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.SpaceBetween,
                ) {
                    Text(
                        text = stringResource(R.string.assistant_cap_budget_projection_title),
                        style = PersonaTheme.type.labelSmall,
                        color = palette.ink2,
                    )
                    JIcon(
                        icon = if (projectionExpanded) PersonaIcons.collapse else PersonaIcons.expand,
                        contentDescription = null,
                        tint = palette.ink3,
                    )
                }
                if (projectionExpanded) {
                    Text(
                        text = stringResource(
                            if (projection.source == CapabilityBudgetSource.SESSION) R.string.assistant_cap_budget_live
                            else R.string.assistant_cap_budget_reference,
                        ),
                        style = PersonaTheme.type.caption,
                        color = palette.ink3,
                    )
                    projection.profiles.forEach { profile ->
                        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
                            Text(
                                text = stringResource(
                                    R.string.assistant_cap_budget_profile,
                                    budgetClientLabel(profile.client),
                                    formatBytes(resources, profile.eagerContextBytes),
                                    formatBytes(resources, profile.startupBudgetBytes),
                                    formatBytes(resources, profile.discoveryBudgetBytes),
                                ),
                                style = PersonaTheme.type.caption,
                                color = palette.ink2,
                            )
                            val lastAdv = profile.lastAdvertised
                            val sub = if (projection.source == CapabilityBudgetSource.SESSION && lastAdv != null) {
                                stringResource(
                                    R.string.assistant_cap_budget_last_advertised,
                                    formatBytes(resources, lastAdv.usedBytes),
                                    formatBytes(resources, lastAdv.remainingBytes),
                                    lastAdv.promotedCount,
                                )
                            } else {
                                stringResource(
                                    R.string.assistant_cap_budget_projected_spare,
                                    formatBytes(resources, profile.discoverySpareBytes),
                                )
                            }
                            Text(text = sub, style = PersonaTheme.type.caption, color = palette.ink3)
                        }
                    }
                }
            }
        }
    }
}

private fun LazyListScope.toolsSectionItems(
    state: SkillsCapabilitiesUiState,
    tools: List<CapabilityUsageEntry>,
    query: String,
    expandedTool: String?,
    onQueryChange: (String) -> Unit,
    onToggleExpand: (String) -> Unit,
    onSelectMainScene: () -> Unit,
    onToolPinChange: (CapabilityUsageEntry, CapabilityPinMode) -> Unit,
    onToolVisibilityToggle: (String, Boolean) -> Unit,
    onRetry: () -> Unit,
) {
    if (state.usageUnsupported) {
        item("tools-unsupported") {
            JNotice(
                text = stringResource(R.string.assistant_cap_tools_unsupported),
                modifier = Modifier.padding(top = Tokens.Space.s).testTag("cap-tools-unsupported-notice"),
                status = Status.Unknown,
            )
        }
        return
    }
    if (state.usageForbidden) {
        item("tools-forbidden") {
            JNotice(stringResource(R.string.assistant_cap_forbidden), status = Status.NeedsYou)
        }
        return
    }
    if (state.usageLoading && tools.isEmpty()) {
        item("tools-loading") { JLoading(text = stringResource(R.string.assistant_settings_loading)) }
        return
    }
    if (state.usageError != null && tools.isEmpty()) {
        item("tools-error") {
            JNotice(
                text = state.usageError.ifBlank { stringResource(R.string.assistant_cap_tools_load_failed) },
                status = Status.NeedsYou,
                actionLabel = stringResource(R.string.assistant_settings_retry),
                onAction = onRetry,
            )
        }
        return
    }

    item("tools-search") {
        JSearchField(
            query = query,
            onQueryChange = onQueryChange,
            placeholder = stringResource(R.string.assistant_cap_tools_search_placeholder),
            modifier = Modifier.fillMaxWidth().padding(top = Tokens.Space.s),
        )
    }

    if (state.isReadOnly) {
        item("tools-readonly-banner") {
            JNotice(
                text = stringResource(R.string.assistant_cap_aggregate_hint),
                modifier = Modifier.padding(top = Tokens.Space.s).testTag("cap-tools-readonly-notice"),
                status = Status.Unknown,
                actionLabel = stringResource(R.string.assistant_cap_aggregate_edit_main),
                onAction = onSelectMainScene,
            )
        }
    }

    if (tools.isEmpty()) {
        item("tools-empty") {
            JEmptyState(
                title = stringResource(R.string.assistant_cap_tools_empty),
                description = "",
                icon = PersonaIcons.options,
            )
        }
        return
    }

    itemsIndexed(tools, key = { _, entry -> "cap-tool-${entry.name}" }) { index, entry ->
        JGroupItem(GroupPosition.of(index, tools.size)) {
            CapabilityToolRow(
                entry = entry,
                readOnly = state.isReadOnly,
                expanded = expandedTool == entry.name,
                pinBusy = state.busyKey == "pin:tool:${entry.name}",
                visBusy = state.busyKey == "vis:${entry.name}",
                onToggleExpand = { onToggleExpand(entry.name) },
                onPinChange = { mode -> onToolPinChange(entry, mode) },
                onVisibilityToggle = { enabled -> onToolVisibilityToggle(entry.name, enabled) },
            )
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun CapabilityToolRow(
    entry: CapabilityUsageEntry,
    readOnly: Boolean,
    expanded: Boolean,
    pinBusy: Boolean,
    visBusy: Boolean,
    onToggleExpand: () -> Unit,
    onPinChange: (CapabilityPinMode) -> Unit,
    onVisibilityToggle: (Boolean) -> Unit,
) {
    val palette = PersonaTheme.palette
    val resources = LocalResources.current
    val isDisabled = entry.visibility == CapabilityVisibility.DISABLED

    Column(
        modifier = Modifier
            .fillMaxWidth()
            .padding(horizontal = Tokens.Space.m, vertical = Tokens.Space.s)
            .testTag("cap-tool-row-${entry.name}"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
    ) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .clickable(role = Role.Button, onClick = onToggleExpand),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            Text(
                text = entry.name,
                style = PersonaTheme.type.label,
                color = if (isDisabled) palette.ink3 else palette.ink,
                modifier = Modifier.weight(1f),
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
            JIcon(
                icon = if (expanded) PersonaIcons.collapse else PersonaIcons.expand,
                contentDescription = null,
                tint = palette.ink3,
            )
        }

        FlowRow(
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
        ) {
            JTag(capabilitySourceLabel(entry.source))
            JTag(
                text = loadingStateLabel(entry.effectiveState),
                tone = when (entry.effectiveState) {
                    CapabilityLoadingState.EAGER -> Tone.Positive
                    else -> Tone.Neutral
                },
            )
            if (entry.recommendation == CapabilityRecommendation.PIN) {
                JTag(stringResource(R.string.assistant_cap_recommend_pin), tone = Tone.Positive)
            } else if (entry.recommendation == CapabilityRecommendation.FOLD) {
                JTag(stringResource(R.string.assistant_cap_recommend_fold), tone = Tone.Caution)
            }
            if (isDisabled) {
                JTag(stringResource(R.string.assistant_cap_disabled_badge), tone = Tone.Danger)
            }
        }

        Text(
            text = stringResource(
                R.string.assistant_cap_metric_calls,
                entry.counts.callsTotal,
                entry.counts.callsDirect,
                entry.counts.callsFolded,
            ),
            style = PersonaTheme.type.caption,
            color = palette.ink2,
        )
        Text(
            text = stringResource(
                R.string.assistant_cap_metric_rates,
                formatRatePercent(entry.counts.foldRate),
                formatRatePercent(entry.counts.errorRate),
                formatBytes(resources, entry.schemaBytes),
            ),
            style = PersonaTheme.type.caption,
            color = if (entry.counts.errorRate > 0.0) palette.danger.text else palette.ink3,
        )

        if (entry.sensitiveLocked) {
            Row(
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                modifier = Modifier.testTag("cap-tool-locked-${entry.name}"),
            ) {
                JIcon(PersonaIcons.locked, contentDescription = null, size = Tokens.Size.iconXS, tint = palette.cautionText)
                Text(
                    text = stringResource(R.string.assistant_cap_sensitive_locked_hint),
                    style = PersonaTheme.type.caption,
                    color = palette.cautionText,
                )
            }
        }

        if (expanded) {
            Column(
                modifier = Modifier.padding(top = Tokens.Space.xxs),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
            ) {
                entry.description?.let { desc ->
                    Text(text = desc, style = PersonaTheme.type.caption, color = palette.ink2)
                }
                Text(
                    text = stringResource(R.string.assistant_cap_detail_default_policy, loadingStateLabel(entry.defaultState)),
                    style = PersonaTheme.type.caption,
                    color = palette.ink3,
                )
                Text(
                    text = stringResource(
                        R.string.assistant_cap_detail_avg_duration,
                        formatDuration(resources, entry.counts.avgDurationMs),
                    ),
                    style = PersonaTheme.type.caption,
                    color = palette.ink3,
                )
                entry.loadingReason?.takeIf { it != CapabilityLoadingReason.UNKNOWN }?.let { reason ->
                    Text(text = loadingReasonLabel(reason), style = PersonaTheme.type.caption, color = palette.ink3)
                }
            }
        }

        if (!readOnly) {
            if (entry.visibility != null && entry.visibility != CapabilityVisibility.UNKNOWN) {
                Row(
                    modifier = Modifier.fillMaxWidth().padding(top = Tokens.Space.xxs),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.SpaceBetween,
                ) {
                    Text(
                        text = stringResource(R.string.assistant_cap_tool_enabled_label),
                        style = PersonaTheme.type.caption,
                        color = palette.ink2,
                        modifier = Modifier.weight(1f),
                    )
                    JSwitch(
                        checked = !isDisabled,
                        onCheckedChange = onVisibilityToggle,
                        enabled = !visBusy,
                        modifier = Modifier.testTag("cap-tool-vis-${entry.name}"),
                    )
                }
            }

            PinModeChipRow(
                itemKey = "tool-${entry.name}",
                selected = entry.pinOverride,
                sensitiveLocked = entry.sensitiveLocked,
                disabled = pinBusy,
                onSelect = onPinChange,
            )
        }
    }
}

private fun LazyListScope.mcpSectionItems(
    state: SkillsCapabilitiesUiState,
    servers: List<ManagedMcpServer>,
    query: String,
    onQueryChange: (String) -> Unit,
    onAdd: () -> Unit,
    onEdit: (ManagedMcpServer) -> Unit,
    onDelete: (ManagedMcpServer) -> Unit,
    onToggleEnabled: (ManagedMcpServer, Boolean) -> Unit,
    onPinChange: (ManagedMcpServer, CapabilityPinMode) -> Unit,
    onRetry: () -> Unit,
) {
    if (state.mcpUnsupported) {
        item("mcp-unsupported") {
            JNotice(
                text = stringResource(R.string.assistant_cap_mcp_unsupported),
                modifier = Modifier.padding(top = Tokens.Space.s).testTag("cap-mcp-unsupported-notice"),
                status = Status.Unknown,
            )
        }
        return
    }
    if (state.mcpForbidden) {
        item("mcp-forbidden") {
            JNotice(stringResource(R.string.assistant_cap_forbidden), status = Status.NeedsYou)
        }
        return
    }
    if (state.mcpLoading && state.mcpServers == null) {
        item("mcp-loading") { JLoading(text = stringResource(R.string.assistant_settings_loading)) }
        return
    }
    if (state.mcpError != null && state.mcpServers == null) {
        item("mcp-error") {
            JNotice(
                text = state.mcpError.ifBlank { stringResource(R.string.assistant_cap_mcp_load_failed) },
                status = Status.NeedsYou,
                actionLabel = stringResource(R.string.assistant_settings_retry),
                onAction = onRetry,
            )
        }
        return
    }

    item("mcp-toolbar") {
        Column(
            modifier = Modifier.fillMaxWidth().padding(top = Tokens.Space.s),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            JSearchField(
                query = query,
                onQueryChange = onQueryChange,
                placeholder = stringResource(R.string.assistant_cap_mcp_search_placeholder),
                modifier = Modifier.fillMaxWidth(),
            )
            if (!state.isReadOnly) {
                JButton(
                    text = stringResource(R.string.assistant_cap_mcp_add),
                    onClick = onAdd,
                    modifier = Modifier.fillMaxWidth().testTag("cap-mcp-add-button"),
                    kind = JButtonKind.Secondary,
                    size = JButtonSize.Medium,
                    icon = PersonaIcons.add,
                )
            }
            if (state.mcpServers != null && !state.mcpServers.extensionsAvailable) {
                JNotice(
                    text = stringResource(R.string.assistant_cap_mcp_extensions_unavailable),
                    status = Status.NeedsYou,
                )
            }
        }
    }

    if (servers.isEmpty()) {
        item("mcp-empty") {
            JEmptyState(
                title = stringResource(R.string.assistant_cap_mcp_empty),
                description = "",
                icon = PersonaIcons.plugins,
            )
        }
        return
    }

    itemsIndexed(servers, key = { _, srv -> "cap-mcp-${srv.source.wire}-${srv.extensionId.orEmpty()}-${srv.name}" }) { index, srv ->
        val stats = state.mcpUsageByName[srv.name]
        val busy = state.busyKey == "mcp:${srv.source.wire}:${srv.name}"
        JGroupItem(GroupPosition.of(index, servers.size)) {
            ManagedMcpServerRow(
                server = srv,
                stats = stats,
                readOnly = state.isReadOnly,
                busy = busy,
                onToggleEnabled = { onToggleEnabled(srv, it) },
                onPinChange = { onPinChange(srv, it) },
                onEdit = { onEdit(srv) },
                onDelete = { onDelete(srv) },
            )
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun ManagedMcpServerRow(
    server: ManagedMcpServer,
    stats: CapabilityUsageEntry?,
    readOnly: Boolean,
    busy: Boolean,
    onToggleEnabled: (Boolean) -> Unit,
    onPinChange: (CapabilityPinMode) -> Unit,
    onEdit: () -> Unit,
    onDelete: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val isCustom = server.source == McpServerSource.CUSTOM
    val endpoint = if (server.transport == McpTransport.HTTP) server.urlHost else server.command

    Column(
        modifier = Modifier
            .fillMaxWidth()
            .padding(horizontal = Tokens.Space.m, vertical = Tokens.Space.s)
            .testTag("cap-mcp-row-${server.name}"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
    ) {
        Text(
            text = server.name,
            style = PersonaTheme.type.label,
            color = if (server.enabled) palette.ink else palette.ink3,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )

        FlowRow(
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
        ) {
            val extId = server.extensionId?.takeIf { it.isNotBlank() }
            JTag(
                text = when {
                    isCustom -> stringResource(R.string.assistant_cap_mcp_source_custom)
                    extId != null -> stringResource(R.string.assistant_cap_mcp_source_extension_id, extId)
                    else -> stringResource(R.string.assistant_cap_mcp_source_extension)
                },
            )
            JTag(transportLabel(server.transport))
            if (server.hasSecrets) {
                JTag(stringResource(R.string.assistant_cap_mcp_secrets_saved), tone = Tone.Positive)
            }
            if (!server.enabled) {
                JTag(stringResource(R.string.assistant_cap_disabled_badge), tone = Tone.Danger)
            }
        }

        if (!endpoint.isNullOrBlank()) {
            Text(
                text = endpoint,
                style = PersonaTheme.type.code,
                color = palette.ink2,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
        }

        if (stats != null) {
            Row(horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                Text(
                    text = stringResource(R.string.assistant_cap_metric_calls_short, stats.counts.callsTotal),
                    style = PersonaTheme.type.caption,
                    color = palette.ink3,
                )
                if (stats.counts.callsError > 0) {
                    Text(
                        text = stringResource(
                            R.string.assistant_cap_metric_error_rate,
                            formatRatePercent(stats.counts.errorRate),
                        ),
                        style = PersonaTheme.type.caption,
                        color = palette.danger.text,
                    )
                }
            }
        }

        if (!isCustom) {
            Text(
                text = stringResource(R.string.assistant_cap_mcp_extension_readonly_note),
                style = PersonaTheme.type.caption,
                color = palette.ink3,
            )
        }

        if (server.envKeys.isNotEmpty()) {
            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
            ) {
                server.envKeys.forEach { keyName ->
                    JTag(keyName)
                }
            }
        }

        if (!readOnly) {
            PinModeChipRow(
                itemKey = "mcp-${server.name}",
                selected = server.effectivePinMode,
                sensitiveLocked = false,
                disabled = busy,
                onSelect = onPinChange,
            )

            if (isCustom) {
                Row(
                    modifier = Modifier.fillMaxWidth().padding(top = Tokens.Space.xxs),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.SpaceBetween,
                ) {
                    Text(
                        text = stringResource(R.string.assistant_cap_mcp_enabled_label),
                        style = PersonaTheme.type.caption,
                        color = palette.ink2,
                    )
                    JSwitch(
                        checked = server.enabled,
                        onCheckedChange = onToggleEnabled,
                        enabled = !busy,
                        modifier = Modifier.testTag("cap-mcp-enabled-${server.name}"),
                    )
                }
                FlowRow(
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                ) {
                    JButton(
                        text = stringResource(R.string.assistant_cap_mcp_edit),
                        onClick = onEdit,
                        modifier = Modifier.testTag("cap-mcp-edit-${server.name}"),
                        kind = JButtonKind.Secondary,
                        size = JButtonSize.Small,
                        icon = PersonaIcons.edit,
                        enabled = !busy,
                    )
                    JButton(
                        text = stringResource(R.string.assistant_cap_mcp_delete),
                        onClick = onDelete,
                        modifier = Modifier.testTag("cap-mcp-delete-${server.name}"),
                        kind = JButtonKind.Destructive,
                        size = JButtonSize.Small,
                        icon = PersonaIcons.delete,
                        enabled = !busy,
                    )
                }
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun PinModeChipRow(
    itemKey: String,
    selected: CapabilityPinMode,
    sensitiveLocked: Boolean,
    disabled: Boolean,
    onSelect: (CapabilityPinMode) -> Unit,
) {
    FlowRow(
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        modifier = Modifier.fillMaxWidth().stableAlpha(if (disabled) 0.55f else 1f),
    ) {
        CapabilityPinMode.CHOICES.forEach { mode ->
            val lockedOut = mode == CapabilityPinMode.PINNED && sensitiveLocked
            val isSelected = selected == mode
            JChip(
                text = pinModeLabel(mode),
                selected = isSelected,
                muted = lockedOut,
                icon = if (lockedOut) PersonaIcons.locked else null,
                onClick = if (disabled) {
                    null
                } else {
                    { if (!isSelected) onSelect(mode) }
                },
                modifier = Modifier.testTag("cap-pin-$itemKey-${mode.wire}"),
                role = Role.RadioButton,
            )
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun ManagedMcpEditorSheet(
    keyNonce: Int,
    existing: ManagedMcpServer?,
    onDismiss: () -> Unit,
    onSubmit: suspend (McpServerUpdate) -> String?,
) {
    val resources = LocalResources.current
    val palette = PersonaTheme.palette
    val scope = rememberCoroutineScope()
    val isEdit = existing != null

    var name by remember(keyNonce) { mutableStateOf(existing?.name.orEmpty()) }
    var transport by remember(keyNonce) {
        mutableStateOf(
            existing?.transport?.takeIf { it != McpTransport.UNKNOWN } ?: McpTransport.STDIO,
        )
    }
    var command by remember(keyNonce) { mutableStateOf("") }
    var argsText by remember(keyNonce) { mutableStateOf("") }
    var url by remember(keyNonce) { mutableStateOf("") }
    var enabled by remember(keyNonce) { mutableStateOf(existing?.enabled ?: true) }
    var pinMode by remember(keyNonce) {
        mutableStateOf(
            existing?.pinMode?.takeIf { it != CapabilityPinMode.UNKNOWN } ?: CapabilityPinMode.DEFAULT,
        )
    }
    val existingEnvValues = remember(keyNonce) {
        mutableStateListOf<Pair<String, String>>().apply {
            existing?.envKeys?.forEach { add(it to "") }
        }
    }
    val removedEnvKeys = remember(keyNonce) { mutableStateListOf<String>() }
    val newEnvRows = remember(keyNonce) { mutableStateListOf<Pair<String, String>>() }
    var formError by remember(keyNonce) { mutableStateOf<String?>(null) }
    var saving by remember(keyNonce) { mutableStateOf(false) }

    JSheet(
        onDismiss = { if (!saving) onDismiss() },
        title = if (isEdit) {
            stringResource(R.string.assistant_cap_mcp_dialog_edit, existing?.name.orEmpty())
        } else {
            stringResource(R.string.assistant_cap_mcp_dialog_add)
        },
        dismissible = !saving,
        scrollable = true,
        modifier = Modifier.testTag("cap-mcp-editor-sheet"),
    ) {
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.m)) {
            formError?.let { err ->
                JNotice(
                    text = err,
                    modifier = Modifier.testTag("cap-mcp-editor-error"),
                    status = Status.NeedsYou,
                )
            }

            JTextField(
                value = name,
                onValueChange = { name = it },
                modifier = Modifier.fillMaxWidth().testTag("cap-mcp-field-name"),
                label = stringResource(R.string.assistant_cap_mcp_field_name),
                placeholder = stringResource(R.string.assistant_cap_mcp_name_placeholder),
                singleLine = true,
                enabled = !isEdit && !saving,
                monospace = true,
            )

            Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                Text(
                    text = stringResource(R.string.assistant_cap_mcp_field_transport),
                    style = PersonaTheme.type.caption,
                    color = palette.ink2,
                )
                FlowRow(
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                ) {
                    McpTransport.CHOICES.forEach { option ->
                        JChip(
                            text = transportLabel(option),
                            selected = transport == option,
                            onClick = if (saving) null else { { transport = option } },
                            modifier = Modifier.testTag("cap-mcp-transport-${option.wire}"),
                            role = Role.RadioButton,
                        )
                    }
                }
            }

            if (transport == McpTransport.STDIO) {
                JTextField(
                    value = command,
                    onValueChange = { command = it },
                    modifier = Modifier.fillMaxWidth().testTag("cap-mcp-field-command"),
                    label = stringResource(R.string.assistant_cap_mcp_field_command),
                    placeholder = if (isEdit && !existing?.command.isNullOrBlank()) {
                        stringResource(R.string.assistant_cap_mcp_keep_current, existing?.command.orEmpty())
                    } else {
                        stringResource(R.string.assistant_cap_mcp_command_placeholder)
                    },
                    singleLine = true,
                    enabled = !saving,
                    monospace = true,
                )

                JTextField(
                    value = argsText,
                    onValueChange = { argsText = it },
                    modifier = Modifier.fillMaxWidth().testTag("cap-mcp-field-args"),
                    label = stringResource(R.string.assistant_cap_mcp_field_args),
                    placeholder = stringResource(
                        if (isEdit) R.string.assistant_cap_mcp_args_keep_placeholder
                        else R.string.assistant_cap_mcp_args_placeholder,
                    ),
                    minLines = 2,
                    maxLines = 4,
                    enabled = !saving,
                    monospace = true,
                )

                Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.SpaceBetween,
                    ) {
                        Text(
                            text = stringResource(R.string.assistant_cap_mcp_field_env),
                            style = PersonaTheme.type.caption,
                            color = palette.ink2,
                            modifier = Modifier.weight(1f),
                        )
                        JButton(
                            text = stringResource(R.string.assistant_cap_mcp_env_add),
                            onClick = { newEnvRows.add("" to "") },
                            modifier = Modifier.testTag("cap-mcp-env-add"),
                            kind = JButtonKind.Quiet,
                            size = JButtonSize.Small,
                            icon = PersonaIcons.add,
                            enabled = !saving,
                        )
                    }
                    Text(
                        text = stringResource(R.string.assistant_cap_mcp_env_hint),
                        style = PersonaTheme.type.caption,
                        color = palette.ink3,
                    )

                    existingEnvValues.forEachIndexed { idx, (envKey, envVal) ->
                        val markedDelete = envKey in removedEnvKeys
                        Column(
                            modifier = Modifier.fillMaxWidth().testTag("cap-mcp-existing-env-$envKey"),
                            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                        ) {
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.SpaceBetween,
                            ) {
                                Text(
                                    text = envKey,
                                    style = PersonaTheme.type.code.copy(
                                        fontWeight = FontWeight.Medium,
                                        textDecoration = if (markedDelete) TextDecoration.LineThrough else null,
                                    ),
                                    color = if (markedDelete) palette.ink3 else palette.ink,
                                    modifier = Modifier.weight(1f),
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                                JButton(
                                    text = stringResource(
                                        if (markedDelete) R.string.assistant_cap_mcp_env_keep
                                        else R.string.assistant_cap_mcp_delete,
                                    ),
                                    onClick = {
                                        if (markedDelete) removedEnvKeys.remove(envKey) else removedEnvKeys.add(envKey)
                                    },
                                    modifier = Modifier.testTag("cap-mcp-env-remove-$envKey"),
                                    kind = JButtonKind.Quiet,
                                    size = JButtonSize.Small,
                                    enabled = !saving,
                                )
                            }
                            JSecretField(
                                value = envVal,
                                onValueChange = { next -> existingEnvValues[idx] = envKey to next },
                                label = stringResource(
                                    if (markedDelete) R.string.assistant_cap_mcp_env_will_delete
                                    else R.string.assistant_cap_mcp_env_leave_blank,
                                ),
                                enabled = !markedDelete && !saving,
                                modifier = Modifier.fillMaxWidth(),
                            )
                        }
                    }

                    newEnvRows.forEachIndexed { idx, (rowKey, rowVal) ->
                        Column(
                            modifier = Modifier.fillMaxWidth().testTag("cap-mcp-new-env-$idx"),
                            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                        ) {
                            JTextField(
                                value = rowKey,
                                onValueChange = { next -> newEnvRows[idx] = next to rowVal },
                                modifier = Modifier.fillMaxWidth().testTag("cap-mcp-new-env-key-$idx"),
                                label = stringResource(R.string.assistant_cap_mcp_env_key_label),
                                placeholder = stringResource(R.string.assistant_cap_mcp_env_key_placeholder),
                                singleLine = true,
                                enabled = !saving,
                                monospace = true,
                            )
                            JSecretField(
                                value = rowVal,
                                onValueChange = { next -> newEnvRows[idx] = rowKey to next },
                                label = stringResource(R.string.assistant_cap_mcp_env_value_label),
                                enabled = !saving,
                                modifier = Modifier.fillMaxWidth().testTag("cap-mcp-new-env-val-$idx"),
                            )
                            JButton(
                                text = stringResource(R.string.assistant_cap_mcp_delete),
                                onClick = { newEnvRows.removeAt(idx) },
                                kind = JButtonKind.Quiet,
                                size = JButtonSize.Small,
                                icon = PersonaIcons.close,
                                enabled = !saving,
                            )
                        }
                    }
                }
            } else {
                JTextField(
                    value = url,
                    onValueChange = { url = it },
                    modifier = Modifier.fillMaxWidth().testTag("cap-mcp-field-url"),
                    label = stringResource(R.string.assistant_cap_mcp_field_url),
                    placeholder = if (isEdit && !existing?.urlHost.isNullOrBlank()) {
                        stringResource(R.string.assistant_cap_mcp_keep_current, existing?.urlHost.orEmpty())
                    } else {
                        stringResource(R.string.assistant_cap_mcp_url_placeholder)
                    },
                    supportingText = stringResource(R.string.assistant_cap_mcp_http_hint),
                    singleLine = true,
                    enabled = !saving,
                    monospace = true,
                )
            }

            JGroupItem(GroupPosition.Single) {
                JSwitchRow(
                    title = stringResource(R.string.assistant_cap_mcp_enabled_label),
                    checked = enabled,
                    onCheckedChange = { enabled = it },
                    enabled = !saving,
                )
            }

            Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                Text(
                    text = stringResource(R.string.assistant_cap_mcp_field_pin),
                    style = PersonaTheme.type.caption,
                    color = palette.ink2,
                )
                PinModeChipRow(
                    itemKey = "editor",
                    selected = pinMode,
                    sensitiveLocked = false,
                    disabled = saving,
                    onSelect = { pinMode = it },
                )
            }

            Row(
                modifier = Modifier.fillMaxWidth().padding(top = Tokens.Space.s),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                JButton(
                    text = stringResource(R.string.assistant_settings_cancel),
                    onClick = onDismiss,
                    modifier = Modifier.weight(1f),
                    kind = JButtonKind.Secondary,
                    size = JButtonSize.Medium,
                    enabled = !saving,
                )
                JButton(
                    text = stringResource(
                        if (isEdit) R.string.assistant_cap_mcp_save
                        else R.string.assistant_cap_mcp_create,
                    ),
                    onClick = {
                        val envEntries = buildList {
                            existingEnvValues.forEach { (k, v) ->
                                if (k !in removedEnvKeys && v.isNotEmpty()) add(CustomMcpEnvEntry(k, v))
                            }
                            newEnvRows.forEach { (k, v) ->
                                add(CustomMcpEnvEntry(k, v))
                            }
                        }
                        val input = CustomMcpFormInput(
                            name = name,
                            transport = transport,
                            command = command,
                            argsText = argsText,
                            url = url,
                            enabled = enabled,
                            pinMode = pinMode,
                            envEntries = envEntries,
                            removedEnvKeys = removedEnvKeys.toList(),
                        )
                        val validationErr = validateCustomMcpForm(input, existing)
                        if (validationErr != null) {
                            formError = validationErr.resolve(resources)
                            return@JButton
                        }
                        formError = null
                        val payload = buildCustomMcpServerUpdate(input, existing)
                        scope.launch {
                            saving = true
                            val submitErr = onSubmit(payload)
                            saving = false
                            if (submitErr != null) {
                                formError = submitErr.ifBlank { resources.getString(R.string.assistant_cap_mcp_save_failed) }
                            }
                        }
                    },
                    modifier = Modifier.weight(1f).testTag("cap-mcp-editor-submit"),
                    kind = JButtonKind.Primary,
                    size = JButtonSize.Medium,
                    enabled = !saving,
                    loading = saving,
                )
            }
            Spacer(Modifier.height(Tokens.Space.s))
        }
    }
}

@Composable
private fun sceneLabel(scene: CapabilityScene): String = stringResource(
    when (scene) {
        CapabilityScene.MAIN -> R.string.assistant_cap_scene_main
        CapabilityScene.LEADER -> R.string.assistant_cap_scene_leader
        CapabilityScene.ORDINARY -> R.string.assistant_cap_scene_ordinary
        CapabilityScene.SPACE -> R.string.assistant_cap_scene_space
        CapabilityScene.ALL, CapabilityScene.UNKNOWN -> R.string.assistant_cap_scene_all
    },
)

@Composable
private fun budgetClientLabel(client: CapabilityBudgetClient): String = stringResource(
    when (client) {
        CapabilityBudgetClient.ANTIGRAVITY -> R.string.assistant_cap_budget_client_antigravity
        CapabilityBudgetClient.CLAUDE_CODE -> R.string.assistant_cap_budget_client_claude_code
        CapabilityBudgetClient.CODEX -> R.string.assistant_cap_budget_client_codex
        CapabilityBudgetClient.UNKNOWN -> R.string.assistant_cap_budget_client_unknown
    },
)

@Composable
private fun capabilitySourceLabel(source: CapabilitySource): String = stringResource(
    when (source) {
        CapabilitySource.PERSONA -> R.string.assistant_cap_source_persona
        CapabilitySource.EXTENSION -> R.string.assistant_cap_source_extension
        CapabilitySource.PHONE -> R.string.assistant_cap_source_phone
        CapabilitySource.EXTERNAL_MCP -> R.string.assistant_cap_source_external_mcp
        CapabilitySource.SKILL -> R.string.assistant_cap_source_skill
        CapabilitySource.CLI -> R.string.assistant_cap_source_cli
        CapabilitySource.UNKNOWN -> R.string.assistant_cap_source_unknown
    },
)

@Composable
private fun loadingStateLabel(state: CapabilityLoadingState): String = stringResource(
    when (state) {
        CapabilityLoadingState.EAGER -> R.string.assistant_cap_state_eager
        CapabilityLoadingState.FOLDED -> R.string.assistant_cap_state_folded
        CapabilityLoadingState.EXCLUDED -> R.string.assistant_cap_state_excluded
        CapabilityLoadingState.AGGREGATE -> R.string.assistant_cap_state_aggregate
        CapabilityLoadingState.UNKNOWN -> R.string.assistant_cap_state_unknown
    },
)

@Composable
private fun loadingReasonLabel(reason: CapabilityLoadingReason): String = stringResource(
    when (reason) {
        CapabilityLoadingReason.DEFAULT, CapabilityLoadingReason.UNKNOWN -> R.string.assistant_cap_reason_default
        CapabilityLoadingReason.REQUIRED -> R.string.assistant_cap_reason_required
        CapabilityLoadingReason.PINNED -> R.string.assistant_cap_reason_pinned
        CapabilityLoadingReason.FOLDED -> R.string.assistant_cap_reason_folded
        CapabilityLoadingReason.BUDGET -> R.string.assistant_cap_reason_budget
        CapabilityLoadingReason.LOCKED -> R.string.assistant_cap_reason_locked
        CapabilityLoadingReason.VISIBILITY -> R.string.assistant_cap_reason_visibility
    },
)

@Composable
private fun pinModeLabel(mode: CapabilityPinMode): String = stringResource(
    when (mode) {
        CapabilityPinMode.PINNED -> R.string.assistant_cap_pin_pinned
        CapabilityPinMode.FOLDED -> R.string.assistant_cap_pin_folded
        CapabilityPinMode.DEFAULT, CapabilityPinMode.UNKNOWN -> R.string.assistant_cap_pin_default
    },
)

@Composable
private fun transportLabel(transport: McpTransport): String = stringResource(
    when (transport) {
        McpTransport.STDIO -> R.string.assistant_cap_mcp_transport_stdio
        McpTransport.HTTP -> R.string.assistant_cap_mcp_transport_http
        McpTransport.UNKNOWN -> R.string.assistant_cap_mcp_transport_unknown
    },
)

internal fun formatRatePercent(rate: Double): String {
    if (!rate.isFinite() || rate <= 0.0) return "0%"
    val pct = min(100, (rate * 100.0).roundToInt())
    return "$pct%"
}

internal fun formatBytes(resources: Resources, bytes: Int): String {
    val safe = bytes.coerceAtLeast(0)
    return when {
        safe >= 1024 * 1024 -> resources.getString(R.string.assistant_cap_bytes_mb, safe / (1024.0 * 1024.0))
        safe >= 1024 -> resources.getString(R.string.assistant_cap_bytes_kb, safe / 1024.0)
        else -> resources.getString(R.string.assistant_cap_bytes_b, safe)
    }
}

internal fun formatDuration(resources: Resources, ms: Double): String {
    if (!ms.isFinite() || ms <= 0.0) return resources.getString(R.string.assistant_cap_duration_none)
    return if (ms < 1000.0) {
        resources.getString(R.string.assistant_cap_duration_ms, ms.roundToInt())
    } else {
        resources.getString(R.string.assistant_cap_duration_s, ms / 1000.0)
    }
}
