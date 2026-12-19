package persona.feature.settings

import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import persona.core.contracts.api.AssistantConfig
import persona.core.contracts.api.AssistantSnapshot
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.CurrentAssistant
import persona.core.contracts.api.ManagerRoster
import persona.core.designsystem.AppStyleStore
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JListPage
import persona.core.designsystem.JLoading
import persona.core.designsystem.JNotice
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.JSwitchRow
import persona.core.designsystem.LocalAppStyleStore
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.offline
import persona.core.designsystem.rowPadding
import persona.core.designsystem.shownName

/**
 * Settings › Labs (`SettingsPage.Labs`): reversible experimental trials split by scope —
 * selected assistant trials synced via `GET`/`PUT /api/v1/assistant` (with `expected_*` CAS),
 * plus device-local experiments owned by [AppStyleStore].
 */
@Composable
internal fun LabsPage(
    services: SettingsServices,
    assistant: CurrentAssistant,
    connection: ConnectionState,
    onBack: () -> Unit,
    footer: @Composable () -> Unit = {},
) {
    val owner = assistant.id.ifBlank { ManagerRoster.ASSISTANT_MANAGER }
    val snapshot = services.assistant?.assistant?.collectAsState()?.value
    val seededConfig = remember(owner, snapshot) { snapshot?.toSeededLabsConfig(owner) }
    val scopedApi = remember(services.assistantManagement, services.demo, owner) {
        if (services.demo) null else services.assistantManagement?.forManager(owner)?.labsApi()
    }
    val controller = remember(owner, scopedApi, services.assistant) {
        LabsController(
            owner = owner,
            api = scopedApi,
            onSynced = { config, fromWrite ->
                services.assistant?.applyAssistantConfig(owner, config)
                if (fromWrite) {
                    try {
                        services.assistant?.refresh()
                    } catch (e: CancellationException) {
                        throw e
                    } catch (_: Exception) {
                        // Confirmed Labs state was already applied to AssistantSnapshot.
                    }
                }
            },
            initialConfig = seededConfig,
        )
    }
    val uiState by controller.state.collectAsState()
    val scope = rememberCoroutineScope()
    val styleStore = LocalAppStyleStore.current
    val canLoad = !services.demo && assistant.offline == null && scopedApi != null && connection == ConnectionState.Online

    LaunchedEffect(controller, seededConfig?.collaborationRoles, snapshot?.managerId) {
        if (snapshot?.managerId == owner) {
            controller.syncCollaborationRoles(seededConfig ?: AssistantConfig(manager = owner))
        }
    }
    LaunchedEffect(controller, owner, canLoad) {
        if (canLoad) controller.load()
    }

    val pushGradingApi = rememberPushGradingApi(services)
    val requestManager = assistant.choice.manager
    val assistantName = assistant.manager?.shownName
        ?: stringResource(persona.core.designsystem.R.string.designsystem_brand_persona)
    LabsPageContent(
        assistantName = assistantName,
        assistantOffline = assistant.offline != null,
        demo = services.demo,
        apiAvailable = scopedApi != null,
        uiState = uiState,
        styleStore = styleStore,
        onToggle = { flag, value -> scope.launch { controller.toggle(flag, value) } },
        onRetry = { scope.launch { controller.load() } },
        onBack = onBack,
        footer = footer,
        todosV2Prefs = if (!services.demo && assistant.offline == null && scopedApi != null) {
            { cfg ->
                TodosV2AttentionPrefsSection(
                    shownManagerId = owner,
                    requestManager = requestManager,
                    assistantApi = scopedApi,
                    pushGradingApi = pushGradingApi,
                    config = cfg,
                    onConfigSaved = { updated ->
                        controller.syncAuthoritativeConfig(updated)
                        scope.launch { services.assistant?.applyAssistantConfig(owner, updated) }
                    },
                )
            }
        } else null,
    )
}

@Composable
internal fun LabsPageContent(
    assistantName: String,
    assistantOffline: Boolean,
    demo: Boolean,
    apiAvailable: Boolean,
    uiState: LabsUiState,
    styleStore: AppStyleStore?,
    onToggle: (AssistantLabFlag, Boolean) -> Unit,
    onRetry: () -> Unit,
    onBack: () -> Unit,
    footer: @Composable () -> Unit = {},
    todosV2Prefs: (@Composable (AssistantConfig) -> Unit)? = null,
) {
    JListPage(title = stringResource(R.string.settings_home_labs), onBack = onBack) {
        item("labs-intro") { LabsIntroSection() }
        labsAssistantSection(
            assistantName = assistantName,
            assistantOffline = assistantOffline,
            demo = demo,
            apiAvailable = apiAvailable,
            uiState = uiState,
            onToggle = onToggle,
            onRetry = onRetry,
            todosV2Prefs = todosV2Prefs,
        )
        if (styleStore != null) {
            labsDeviceSection(styleStore)
        }
        item("labs-footer") { footer() }
    }
}

@Composable
private fun LabsIntroSection() {
    Column(Modifier.testTag("labs-intro")) {
        JNotice(
            text = stringResource(R.string.settings_labs_intro),
            icon = PersonaIcons.ai,
        )
        SettingsCaption(
            text = stringResource(R.string.settings_labs_scope_note),
            modifier = Modifier.padding(horizontal = rowPadding, vertical = Tokens.Space.s),
        )
    }
}

private fun LazyListScope.labsAssistantSection(
    assistantName: String,
    assistantOffline: Boolean,
    demo: Boolean,
    apiAvailable: Boolean,
    uiState: LabsUiState,
    onToggle: (AssistantLabFlag, Boolean) -> Unit,
    onRetry: () -> Unit,
    todosV2Prefs: (@Composable (AssistantConfig) -> Unit)? = null,
) {
    item("labs-assistant-head") {
        JSectionHeader(stringResource(R.string.settings_labs_section_assistant, assistantName))
    }
    uiState.notice?.let { notice ->
        item("labs-notice") {
            LabsNoticeBanner(notice)
            Spacer(Modifier.height(Tokens.Space.s))
        }
    }
    when {
        demo -> {
            item("labs-demo-notice") {
                JNotice(
                    text = stringResource(R.string.settings_labs_demo_notice),
                    modifier = Modifier.testTag("labs-demo-notice"),
                )
                Spacer(Modifier.height(Tokens.Space.s))
            }
            assistantFlagRows(
                flags = AssistantLabFlag.entries,
                valueOf = { it.defaultValue },
                supportedOf = { true },
                enabledOf = { false },
                onToggle = { _, _ -> },
            )
        }
        assistantOffline -> {
            item("labs-assistant-offline") {
                JNotice(
                    text = stringResource(R.string.settings_labs_assistant_offline, assistantName),
                    status = Status.NeedsYou,
                    modifier = Modifier.testTag("labs-assistant-offline"),
                )
            }
        }
        !apiAvailable -> {
            assistantFlagRows(
                flags = AssistantLabFlag.entries,
                valueOf = { uiState.valueOf(it) == true },
                supportedOf = { uiState.valueOf(it) != null },
                enabledOf = { false },
                onToggle = { _, _ -> },
            )
        }
        uiState.loading && uiState.config == null -> {
            item("labs-assistant-loading") { JLoading() }
        }
        uiState.config == null && uiState.loadError != null -> {
            item("labs-assistant-error") {
                JNotice(
                    text = uiState.loadError.ifBlank { stringResource(R.string.settings_labs_load_failed) },
                    title = stringResource(R.string.settings_labs_load_failed),
                    status = Status.NeedsYou,
                    actionLabel = stringResource(R.string.settings_labs_retry),
                    onAction = onRetry,
                    modifier = Modifier.testTag("labs-load-error"),
                )
            }
        }
        else -> {
            val config = uiState.config ?: AssistantConfig()
            assistantFlagRows(
                flags = AssistantLabFlag.entries,
                valueOf = { config.labValue(it) == true },
                supportedOf = { config.labValue(it) != null },
                enabledOf = { config.labValue(it) != null && !uiState.isSaving(it) },
                onToggle = onToggle,
            )
            if (uiState.configAuthoritative && todosV2Prefs != null) {
                item("labs-todos-v2-attention-prefs") {
                    Spacer(Modifier.height(Tokens.Space.s))
                    todosV2Prefs(config)
                }
            }
            item("labs-assistant-caption") {
                SettingsCaption(
                    text = stringResource(R.string.settings_labs_assistant_scope_caption),
                    modifier = Modifier.padding(horizontal = rowPadding, vertical = Tokens.Space.s),
                )
            }
        }
    }
}

private fun LazyListScope.assistantFlagRows(
    flags: List<AssistantLabFlag>,
    valueOf: (AssistantLabFlag) -> Boolean,
    supportedOf: (AssistantLabFlag) -> Boolean,
    enabledOf: (AssistantLabFlag) -> Boolean,
    onToggle: (AssistantLabFlag, Boolean) -> Unit,
) {
    flags.forEachIndexed { index, flag ->
        item("labs-flag-${flag.wireKey}") {
            AssistantLabSwitchRow(
                flag = flag,
                checked = valueOf(flag),
                supported = supportedOf(flag),
                enabled = enabledOf(flag),
                position = GroupPosition.of(index, flags.size),
                onCheckedChange = { onToggle(flag, it) },
            )
        }
    }
}

@Composable
private fun AssistantLabSwitchRow(
    flag: AssistantLabFlag,
    checked: Boolean,
    supported: Boolean,
    enabled: Boolean,
    position: GroupPosition,
    onCheckedChange: (Boolean) -> Unit,
) {
    val subtitle = stringResource(if (supported) flag.subtitleRes else R.string.settings_labs_unsupported)
    JGroupItem(position) {
        JSwitchRow(
            title = stringResource(flag.titleRes),
            checked = checked,
            onCheckedChange = onCheckedChange,
            modifier = Modifier.testTag("labs-toggle-${flag.wireKey}"),
            subtitle = subtitle,
            enabled = enabled,
            subtitleLines = Int.MAX_VALUE,
            titleLines = 2,
        )
    }
}

@Composable
private fun LabsNoticeBanner(notice: LabsNotice) {
    val base = stringResource(notice.messageRes)
    val text = notice.detail?.takeIf { it.isNotBlank() && it != base }?.let { "$base\n$it" } ?: base
    val status = if (notice.kind == LabsNoticeKind.Error) Status.NeedsYou else Status.Unknown
    JNotice(
        text = text,
        status = status,
        modifier = Modifier.testTag("labs-notice"),
    )
}

private fun LazyListScope.labsDeviceSection(styleStore: AppStyleStore) {
    item("labs-device-head") {
        JSectionHeader(stringResource(R.string.settings_labs_section_device))
    }
    item("labs-native-inbox-chats") {
        DeviceNativeInboxRow(styleStore)
    }
    item("labs-terminal-native-vt") {
        DeviceTerminalNativeVtRow(styleStore)
    }
    item("labs-device-caption") {
        SettingsCaption(
            text = stringResource(R.string.settings_labs_device_scope_caption),
            modifier = Modifier.padding(horizontal = rowPadding, vertical = Tokens.Space.s),
        )
    }
}

@Composable
private fun DeviceNativeInboxRow(styleStore: AppStyleStore) {
    val native by styleStore.nativeInboxChats.collectAsState()
    JGroupItem(GroupPosition(first = true, last = false)) {
        JSwitchRow(
            title = stringResource(R.string.settings_update_v7_native_title),
            checked = native,
            onCheckedChange = styleStore::setNativeInboxChats,
            modifier = Modifier.testTag("labs-toggle-native_inbox_chats"),
            subtitle = stringResource(R.string.settings_update_v7_native_subtitle),
            subtitleLines = Int.MAX_VALUE,
            titleLines = 2,
        )
    }
}

@Composable
private fun DeviceTerminalNativeVtRow(styleStore: AppStyleStore) {
    val native by styleStore.terminalNativeVt.collectAsState()
    JGroupItem(GroupPosition(first = false, last = true)) {
        JSwitchRow(
            title = stringResource(R.string.settings_labs_terminal_native_vt_title),
            checked = native,
            onCheckedChange = styleStore::setTerminalNativeVt,
            modifier = Modifier.testTag("labs-toggle-terminal_native_vt"),
            subtitle = stringResource(R.string.settings_labs_terminal_native_vt_subtitle),
            subtitleLines = Int.MAX_VALUE,
            titleLines = 2,
        )
    }
}

internal fun AssistantSnapshot.toSeededLabsConfig(owner: String): AssistantConfig? {
    if (managerId != owner) return null
    if (timelineHighlights == null && agentsHighlights == null && collaborationRoles == null) return null
    return AssistantConfig(
        manager = owner,
        timelineHighlights = timelineHighlights,
        agentsHighlights = agentsHighlights,
        collaborationRoles = collaborationRoles,
    )
}
