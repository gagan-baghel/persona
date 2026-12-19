package persona.feature.settings

import android.content.res.Resources
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextOverflow
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import persona.core.contracts.api.DiscoveredMachineView
import persona.core.contracts.api.DiscoveredOptInUpdate
import persona.core.contracts.api.DiscoveredToolView
import persona.core.contracts.api.DiscoveredToolsResponse
import persona.core.contracts.api.ExecutionConfig
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JListPage
import persona.core.designsystem.JLoading
import persona.core.designsystem.JNotice
import persona.core.designsystem.JRow
import persona.core.designsystem.JSwitch
import persona.core.designsystem.JTag
import persona.core.designsystem.LocalAppFeedback
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.Tone
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.rowPadding
import persona.core.designsystem.failureReasonText

internal fun isCoreAutoEnabledTool(tool: DiscoveredToolView): Boolean {
    val launcher = tool.launcher.trim()
    val agent = tool.agent?.trim().orEmpty()
    val source = tool.source.trim()
    return launcher == "cursor" &&
        (agent.isEmpty() || agent == "cursor") &&
        (source.isEmpty() || source == "builtin" || source == "zshrc" || source == "path")
}

internal data class DiscoveredToolsUiState(
    val loading: Boolean = false,
    val unsupported: Boolean = false,
    val view: DiscoveredToolsResponse? = null,
    val error: ResText? = null,
    val busyKey: String? = null,
    val notice: ResText? = null,
) {
    val machinesWithTools: List<DiscoveredMachineView>
        get() = view?.machines.orEmpty()
            .map { m -> m.copy(tools = m.tools.filterNot(::isCoreAutoEnabledTool)) }
            .filter { it.tools.isNotEmpty() }
}

/**
 * State controller for Settings › Models › Discovered local tools (aligned with Web's `DiscoveredToolsCard.tsx`).
 * Handles 404 (older hubs) cleanly and updates opt-in state through `PUT /api/v1/execution/discovered`.
 */
internal class DiscoveredToolsModel(private val api: ExecutionConfig) {
    private val mutable = MutableStateFlow(DiscoveredToolsUiState())
    val state = mutable.asStateFlow()

    suspend fun load() {
        if (state.value.loading) return
        mutable.update { it.copy(loading = true) }
        try {
            val res = api.discovered()
            if (res == null) {
                mutable.update { it.copy(view = null, unsupported = true, error = null) }
            } else {
                mutable.update { it.copy(view = res, unsupported = false, error = null) }
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            mutable.update { it.copy(error = ResText.of(R.string.settings_providers_load_failed, failureReasonText(error))) }
        } finally {
            mutable.update { it.copy(loading = false) }
        }
    }

    suspend fun toggle(tool: DiscoveredToolView, enabled: Boolean): Boolean {
        if (tool.hidden || state.value.busyKey != null) return false
        val key = tool.rowKey
        mutable.update { it.copy(busyKey = key, notice = null) }
        return try {
            val updated = api.saveDiscovered(
                DiscoveredOptInUpdate(
                    machine = tool.machine,
                    source = tool.source,
                    launcher = tool.launcher,
                    enabled = enabled,
                ),
            )
            mutable.update {
                it.copy(
                    view = updated,
                    unsupported = false,
                    error = null,
                    notice = ResText.of(
                        if (enabled) R.string.settings_execution_discovered_enabled_toast
                        else R.string.settings_execution_discovered_disabled_toast,
                        tool.title,
                    ),
                )
            }
            true
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            mutable.update {
                it.copy(notice = ResText.of(R.string.settings_providers_change_failed, tool.title, failureReasonText(error)))
            }
            false
        } finally {
            mutable.update { it.copy(busyKey = null) }
        }
    }

    fun clearNotice() = mutable.update { it.copy(notice = null) }
}

/**
 * Settings › Models › Discovered local tools (aligned with Web's `DiscoveredToolsCard.tsx`):
 * lists auto-scanned external tools per computer (such as pi, runtime sockets, desktop apps)
 * and lets the user enable or disable them in Persona.
 */
@Composable
internal fun DiscoveredToolsPage(
    execution: ExecutionConfig?,
    onBack: () -> Unit,
    owner: String = "",
) {
    if (execution == null) {
        JListPage(title = stringResource(R.string.settings_execution_discovered_title), onBack = onBack) {
            item("demo") { JNotice(stringResource(R.string.settings_src_model_demo)) }
        }
        return
    }
    val model = remember(execution) { DiscoveredToolsModel(execution) }
    val state by model.state.collectAsState()
    val scope = rememberCoroutineScope()
    val res = LocalResources.current
    val feedback = LocalAppFeedback.current

    LaunchedEffect(model) { model.load() }
    LaunchedEffect(state.notice) {
        val notice = state.notice ?: return@LaunchedEffect
        if (feedback?.notice(notice.resolve(res)) == true) model.clearNotice()
    }

    val refreshing = state.loading && state.view != null
    fun refresh() {
        scope.launch { model.load() }
    }

    JListPage(
        title = stringResource(R.string.settings_execution_discovered_title),
        onBack = onBack,
        refreshing = refreshing,
        onRefresh = ::refresh,
        actions = {
            JIconButton(
                PersonaIcons.retry,
                stringResource(R.string.settings_src_refresh),
                ::refresh,
                enabled = !state.loading && state.busyKey == null,
            )
        },
    ) {
        if (owner.isNotBlank()) {
            item("manager") { ModelConfigurationOwner(owner) }
        }
        if (feedback == null) {
            state.notice?.let { notice ->
                item("notice") {
                    JNotice(notice.text(), Modifier.padding(top = Tokens.Space.s))
                }
            }
        }
        discoveredToolsSection(
            res = res,
            state = state,
            onRetry = ::refresh,
            onToggle = { tool, next -> scope.launch { model.toggle(tool, next) } },
        )
    }
}

internal fun LazyListScope.discoveredToolsSection(
    res: Resources,
    state: DiscoveredToolsUiState,
    onRetry: () -> Unit,
    onToggle: (DiscoveredToolView, Boolean) -> Unit,
) {
    when {
        state.unsupported -> item("discovered-unsupported") {
            JNotice(
                stringResource(R.string.settings_execution_discovered_unsupported),
                Modifier.padding(top = Tokens.Space.s),
            )
        }
        state.view == null && state.error != null -> item("discovered-error") {
            JNotice(
                state.error.text(),
                Modifier.padding(top = Tokens.Space.s),
                status = Status.NeedsYou,
                actionLabel = stringResource(R.string.settings_src_retry),
                onAction = onRetry,
            )
        }
        state.view == null && state.loading -> item("discovered-loading") { JLoading() }
        state.view != null && state.machinesWithTools.isEmpty() -> item("discovered-empty") {
            SettingsCaption(
                stringResource(R.string.settings_execution_discovered_empty),
                Modifier.padding(horizontal = rowPadding, vertical = Tokens.Space.s),
            )
        }
        state.view != null -> {
            state.machinesWithTools.forEach { machine ->
                val machineTitle = machine.name?.takeIf(String::isNotBlank) ?: machine.machine
                item("discovered-machine-${machine.machine}") {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(horizontal = rowPadding, vertical = Tokens.Space.s),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                    ) {
                        Text(
                            text = machineTitle,
                            modifier = Modifier.weight(1f),
                            style = PersonaTheme.type.labelSmall,
                            color = PersonaTheme.palette.ink2,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                        if (machine.name != null && machine.name != machine.machine) {
                            Text(
                                text = machine.machine,
                                style = PersonaTheme.type.code,
                                color = PersonaTheme.palette.ink3,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                        JTag(
                            text = stringResource(
                                if (machine.online) R.string.settings_execution_discovered_online
                                else R.string.settings_execution_discovered_offline,
                            ),
                            tone = if (machine.online) Tone.Positive else Tone.Caution,
                        )
                    }
                }
                itemsIndexed(
                    machine.tools,
                    key = { _, tool -> "discovered-${tool.rowKey}" },
                ) { index, tool ->
                    JGroupItem(GroupPosition.of(index, machine.tools.size)) {
                        DiscoveredToolRow(
                            res = res,
                            tool = tool,
                            busy = state.busyKey == tool.rowKey,
                            onToggle = { next -> onToggle(tool, next) },
                        )
                    }
                }
            }
        }
    }
    if (!state.unsupported) {
        item("discovered-footer") {
            SettingsCaption(
                stringResource(R.string.settings_execution_discovered_footer),
                Modifier.padding(horizontal = rowPadding, vertical = Tokens.Space.s),
            )
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun DiscoveredToolRow(
    res: Resources,
    tool: DiscoveredToolView,
    busy: Boolean,
    onToggle: (Boolean) -> Unit,
) {
    val palette = PersonaTheme.palette
    val enabled = !busy && !tool.hidden
    JRow(
        modifier = Modifier.testTag("discovered-tool-${tool.machine}-${tool.launcher}"),
        chevron = false,
        trailing = {
            JSwitch(
                checked = tool.enabled,
                onCheckedChange = onToggle,
                enabled = enabled,
            )
        },
    ) {
        Column(
            modifier = Modifier.weight(1f),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                Text(
                    text = tool.title,
                    style = PersonaTheme.type.callout,
                    color = palette.ink,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                if (!tool.displayName.isNullOrBlank() && tool.displayName != tool.launcher) {
                    Text(
                        text = tool.launcher,
                        style = PersonaTheme.type.code,
                        color = palette.ink3,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
                JTag(text = discoveredSourceKindLabel(res, tool.sourceKind), tone = Tone.Neutral)
                if (tool.source.isNotBlank()) {
                    Text(
                        text = tool.source,
                        style = PersonaTheme.type.code,
                        color = palette.ink3,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
                if (tool.autoGrandfathered) {
                    JTag(text = stringResource(R.string.settings_execution_discovered_grandfathered), tone = Tone.Caution)
                }
                if (tool.hidden) {
                    JTag(text = stringResource(R.string.settings_execution_discovered_hidden), tone = Tone.Caution)
                }
            }
            if (tool.references.isNotEmpty()) {
                Text(
                    text = stringResource(R.string.settings_execution_discovered_references, tool.references.joinToString(", ")),
                    style = PersonaTheme.type.caption,
                    color = palette.ink2,
                )
            }
            if (tool.autoGrandfathered) {
                Text(
                    text = stringResource(R.string.settings_execution_discovered_grandfathered_hint),
                    style = PersonaTheme.type.caption,
                    color = palette.ink3,
                )
            }
        }
    }
}

internal fun discoveredSourceKindLabel(res: Resources, sourceKind: String): String = when (sourceKind) {
    "runtime_socket" -> res.getString(R.string.settings_execution_discovered_source_runtime)
    "desktop_app" -> res.getString(R.string.settings_execution_discovered_source_desktop)
    else -> res.getString(R.string.settings_execution_discovered_source_shell)
}
