package persona.feature.settings

import android.content.res.Resources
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
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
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
import androidx.navigation3.runtime.NavKey
import kotlinx.coroutines.launch
import persona.core.contracts.api.AssistantModulesApi
import persona.core.contracts.api.CapabilitiesCatalogApi
import persona.core.contracts.api.HubManagers
import persona.core.contracts.api.SUBSCRIPTIONS_UI
import persona.core.contracts.generated.CapabilityCatalogItem
import persona.core.contracts.generated.CapabilityContribution
import persona.core.contracts.generated.CapabilityDetail
import persona.core.contracts.generated.CapabilityKind
import persona.core.contracts.generated.CapabilityOrigin
import persona.core.contracts.generated.CapabilityRef
import persona.core.contracts.generated.CapabilitySection
import persona.core.contracts.generated.CapabilitySectionEdit
import persona.core.contracts.generated.CapabilitySectionKind
import persona.core.contracts.generated.CapabilityState
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JCard
import persona.core.designsystem.JCollapsibleSectionHeader
import persona.core.designsystem.JDialog
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JListPage
import persona.core.designsystem.JLoading
import persona.core.designsystem.JNotice
import persona.core.designsystem.JRow
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.JStateLabel
import persona.core.designsystem.JSwitchRow
import persona.core.designsystem.JTag
import persona.core.designsystem.LocalManagerRoster
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.rowPadding
import persona.core.navigation.ChannelRoute
import persona.core.navigation.ConnectorRoute
import persona.core.navigation.ExtensionRoute
import persona.core.navigation.ExtensionUiRoute
import persona.core.navigation.SettingsPage
import persona.core.navigation.SettingsPageRoute

/**
 * Unified detail screen for an item from `GET /api/v1/assistant/capabilities/{kind}/{id}`.
 * Renders overview, per-manager built-in module lifecycle controls (live vs restart-required),
 * links to existing domain settings / extension management (preserving official extension uninstall),
 * local device configuration links, and collapsed-by-default declared Feature Contributions.
 */
@Composable
internal fun CapabilityDetailPage(
    capabilitiesApi: CapabilitiesCatalogApi?,
    modulesApi: AssistantModulesApi?,
    managersApi: HubManagers?,
    managerId: String,
    kind: String,
    id: String,
    onBack: () -> Unit,
    onNavigate: ((NavKey) -> Unit)? = null,
    onOpenPage: ((SettingsPage) -> Unit)? = null,
) {
    val res = LocalResources.current
    val scope = rememberCoroutineScope()
    val roster = LocalManagerRoster.current
    val assistantName = roster?.manager(managerId)?.name?.takeIf(String::isNotBlank) ?: managerId
    val model = remember(capabilitiesApi, modulesApi, managersApi, managerId, kind, id) {
        CapabilityDetailModel(capabilitiesApi, modulesApi, managersApi, managerId, kind, id)
    }
    val state by model.state.collectAsState()
    var confirmRestart by rememberSaveable(managerId, kind, id) { mutableStateOf(false) }
    var contributionsOpen by rememberSaveable(managerId, kind, id) { mutableStateOf(false) }

    LaunchedEffect(model) { model.load() }

    val detail = state.detail
    val title = remember(res, detail, id) {
        detail?.item?.let { resolvedCapabilityTitle(res, it) } ?: id
    }
    val inboxSourcesTitle = stringResource(R.string.settings_inbox_sources)
    val openDomainNav: (NavKey) -> Unit = { key ->
        when {
            onNavigate != null -> onNavigate(key)
            key is SettingsPageRoute && onOpenPage != null -> onOpenPage(key.page)
        }
    }

    JListPage(
        title = title,
        onBack = onBack,
        refreshing = state.loading && state.loadedOnce,
        onRefresh = { scope.launch { model.load() } },
    ) {
        if (state.loadError != null) {
            item("cap-detail-error") {
                JNotice(
                    text = capabilityErrorMessage(res, state.loadError!!, detail = true),
                    modifier = Modifier
                        .padding(top = Tokens.Space.m)
                        .testTag("capability-detail-error"),
                    status = Status.NeedsYou,
                    icon = PersonaIcons.error,
                    actionLabel = stringResource(R.string.settings_src_retry),
                    onAction = { scope.launch { model.load() } },
                )
            }
            return@JListPage
        }
        if (state.loading && detail == null) {
            item("cap-detail-loading") { JLoading() }
            return@JListPage
        }
        if (detail == null) return@JListPage

        capabilityOverviewContent(res, detail, state.effectiveLifecycle)
        capabilityLifecycleContent(
            res = res,
            state = state,
            assistantName = assistantName,
            canToggle = modulesApi != null,
            canRestart = managersApi != null,
            onToggle = { next -> scope.launch { model.toggleModule(next) } },
            onRequestRestart = { confirmRestart = true },
        )
        capabilitySettingsLinksContent(
            res = res,
            detail = detail,
            managerId = managerId,
            defaultManagerId = roster?.defaultManagerId,
            inboxSourcesTitle = inboxSourcesTitle,
            canNavigate = onNavigate != null || onOpenPage != null,
            onOpen = openDomainNav,
        )
        capabilityContributionsContent(
            res = res,
            detail = detail,
            lifecycle = state.effectiveLifecycle,
            open = contributionsOpen,
            onToggle = { contributionsOpen = !contributionsOpen },
        )
    }

    if (confirmRestart) {
        JDialog(
            onDismiss = { confirmRestart = false },
            title = stringResource(R.string.settings_cap_restart_confirm_title, assistantName),
            text = stringResource(R.string.settings_cap_restart_confirm_hint, assistantName),
            destructive = true,
            confirmEnabled = !state.isRestarting,
            confirm = stringResource(R.string.settings_cap_restart_confirm) to {
                confirmRestart = false
                scope.launch { model.restartManager() }
                Unit
            },
        )
    }
}

private fun resolvedCapabilityTitle(res: Resources, item: CapabilityCatalogItem): String {
    val isBuiltin = isBuiltinCapabilityOrigin(item.origin, item.ref, item.moduleLifecycle)
    val moduleId = item.moduleLifecycle?.moduleId?.raw
        ?: item.ref.id.raw.takeIf { item.ref.kind == CapabilityKind.BuiltinModule }
    val localized = if (isBuiltin) builtinModuleCopy(res, moduleId) else null
    return localized?.title ?: item.name.trim().ifBlank { item.ref.id.raw }
}

private fun resolvedCapabilityDescription(res: Resources, item: CapabilityCatalogItem): String? {
    val isBuiltin = isBuiltinCapabilityOrigin(item.origin, item.ref, item.moduleLifecycle)
    val moduleId = item.moduleLifecycle?.moduleId?.raw
        ?: item.ref.id.raw.takeIf { item.ref.kind == CapabilityKind.BuiltinModule }
    val localized = if (isBuiltin) builtinModuleCopy(res, moduleId) else null
    return localized?.description ?: item.description?.takeIf(String::isNotBlank)
}

private fun LazyListScope.capabilityOverviewContent(
    res: Resources,
    detail: CapabilityDetail,
    lifecycle: EffectiveModuleLifecycle?,
) {
    val item = detail.item
    val effectiveLifecycle = lifecycle?.let {
        item.moduleLifecycle?.copy(
            enabled = it.enabled,
            loaded = it.loaded,
            compiled = it.compiled,
            restartRequired = it.restartRequired,
            hotReload = it.hotReload,
        )
    } ?: item.moduleLifecycle
    val status = capabilityStatusDisplay(res, item.availability, item.ref, effectiveLifecycle, item.relationshipIssue)
    val description = resolvedCapabilityDescription(res, item)
    val originLabel = capabilityOriginLabel(res, item.origin)

    item("cap-overview") {
        JCard(Modifier.padding(top = Tokens.Space.m).testTag("capability-overview-card")) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                JTag(originLabel, Modifier.testTag("capability-origin-tag"))
                JStateLabel(
                    text = status.text,
                    status = when (status.tone) {
                        IntegrationStatusTone.Active -> Status.Unread
                        IntegrationStatusTone.Attention, IntegrationStatusTone.Error -> Status.NeedsYou
                        IntegrationStatusTone.Neutral -> Status.Offline
                    },
                    problem = status.tone == IntegrationStatusTone.Error || status.tone == IntegrationStatusTone.Attention,
                )
            }
            if (!description.isNullOrBlank()) {
                Spacer(Modifier.height(Tokens.Space.s))
                Text(
                    text = description,
                    style = PersonaTheme.type.callout,
                    color = PersonaTheme.palette.ink2,
                )
            }
        }
    }

    item.relationshipIssue?.let { issue ->
        item("cap-relationship-issue") {
            JNotice(
                text = capabilityRelationshipIssueText(res, issue),
                modifier = Modifier.padding(top = Tokens.Space.m),
                status = Status.NeedsYou,
                icon = PersonaIcons.error,
            )
        }
    }
}

private fun LazyListScope.capabilityLifecycleContent(
    res: Resources,
    state: CapabilityDetailUiState,
    assistantName: String,
    canToggle: Boolean,
    canRestart: Boolean,
    onToggle: (Boolean) -> Unit,
    onRequestRestart: () -> Unit,
) {
    val lifecycle = state.effectiveLifecycle ?: return

    item("cap-lifecycle-header") {
        JSectionHeader(stringResource(R.string.settings_cap_section_lifecycle))
    }

    item("cap-lifecycle-control") {
        val statusText = when {
            !lifecycle.compiled -> res.getString(R.string.settings_cap_module_uncompiled_badge)
            lifecycle.restartRequired -> res.getString(R.string.settings_cap_module_restart_pending)
            lifecycle.loaded -> res.getString(R.string.settings_cap_module_active)
            else -> res.getString(R.string.settings_cap_module_off)
        }
        val subtitle = when {
            !lifecycle.compiled -> lifecycle.reason ?: res.getString(R.string.settings_cap_module_uncompiled_hint)
            lifecycle.restartRequired -> res.getString(
                if (lifecycle.enabled) R.string.settings_cap_module_saved_on_restart
                else R.string.settings_cap_module_saved_off_restart,
                assistantName,
            )
            lifecycle.reason != null -> lifecycle.reason
            lifecycle.hotReload -> res.getString(R.string.settings_cap_module_hot_hint)
            else -> res.getString(R.string.settings_cap_module_cold_hint)
        }
        JGroupItem(GroupPosition.Single) {
            if (lifecycle.compiled) {
                JSwitchRow(
                    title = stringResource(R.string.settings_cap_section_lifecycle),
                    checked = lifecycle.enabled,
                    onCheckedChange = onToggle,
                    modifier = Modifier.testTag("capability-module-switch"),
                    subtitle = subtitle,
                    enabled = canToggle && !state.savingToggle && !state.isRestarting,
                    subtitleLines = Int.MAX_VALUE,
                )
            } else {
                JRow(
                    title = stringResource(R.string.settings_cap_section_lifecycle),
                    subtitle = subtitle,
                    subtitleLines = Int.MAX_VALUE,
                    trailing = { JTag(statusText, Modifier.testTag("capability-uncompiled-tag")) },
                )
            }
        }
    }

    state.liveToggleNotice?.let { notice ->
        item("cap-live-toggle-notice") {
            JNotice(
                text = stringResource(
                    if (notice == LiveToggleNotice.Enabled) R.string.settings_cap_module_hot_enabled
                    else R.string.settings_cap_module_hot_disabled,
                ),
                modifier = Modifier
                    .padding(top = Tokens.Space.s)
                    .testTag("capability-live-toggle-notice"),
                status = Status.Unread,
                icon = PersonaIcons.success,
            )
        }
    }

    if (state.conflictNotice) {
        item("cap-module-conflict") {
            JNotice(
                text = stringResource(R.string.settings_cap_module_conflict),
                modifier = Modifier.padding(top = Tokens.Space.s),
                status = Status.NeedsYou,
                icon = PersonaIcons.error,
            )
        }
    }

    state.toggleError?.let { error ->
        item("cap-toggle-error") {
            JNotice(
                text = capabilityErrorMessage(res, error, detail = true),
                modifier = Modifier.padding(top = Tokens.Space.s),
                status = Status.NeedsYou,
                icon = PersonaIcons.error,
            )
        }
    }

    // Never show restart banner for uncompiled modules.
    val showRestartStrip = lifecycle.compiled && (
        lifecycle.restartRequired ||
            state.isRestarting ||
            state.restartPhase == ModuleRestartPhase.Restarted ||
            state.restartPhase == ModuleRestartPhase.Timeout ||
            state.restartError != null
        )
    if (showRestartStrip) {
        item("cap-restart-strip") {
            CapabilityRestartBanner(
                res = res,
                lifecycle = lifecycle,
                restartPhase = state.restartPhase,
                restartError = state.restartError,
                assistantName = assistantName,
                canRestart = canRestart,
                onRequestRestart = onRequestRestart,
            )
        }
    }

    if (lifecycle.moduleId == "office") {
        item("cap-office-cli-note") {
            SettingsCaption(
                stringResource(R.string.settings_cap_module_office_cli_note),
                Modifier.padding(horizontal = rowPadding, vertical = Tokens.Space.xs),
            )
        }
    }
}

@Composable
private fun CapabilityRestartBanner(
    res: Resources,
    lifecycle: EffectiveModuleLifecycle,
    restartPhase: ModuleRestartPhase,
    restartError: Throwable?,
    assistantName: String,
    canRestart: Boolean,
    onRequestRestart: () -> Unit,
) {
    val isRestarting = restartPhase == ModuleRestartPhase.Requesting || restartPhase == ModuleRestartPhase.Restarting
    val isDone = !lifecycle.restartRequired && restartPhase == ModuleRestartPhase.Restarted
    val status = if (isDone) Status.Unread else Status.NeedsYou
    val badgeText = when {
        isRestarting -> stringResource(R.string.settings_cap_restart_restarting)
        isDone -> stringResource(R.string.settings_cap_restart_done)
        else -> stringResource(R.string.settings_cap_module_restart_pending)
    }
    val hintText = when {
        isRestarting -> stringResource(R.string.settings_cap_restart_waiting_hint, assistantName)
        isDone -> stringResource(R.string.settings_cap_restart_done_hint, assistantName)
        restartPhase == ModuleRestartPhase.Timeout -> stringResource(R.string.settings_cap_restart_timeout, assistantName)
        lifecycle.enabled && !lifecycle.loaded -> stringResource(R.string.settings_cap_module_saved_on_restart, assistantName)
        else -> stringResource(R.string.settings_cap_module_saved_off_restart, assistantName)
    }

    JCard(
        modifier = Modifier
            .padding(top = Tokens.Space.m)
            .testTag("capability-restart-banner"),
        status = status,
    ) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Text(
                text = stringResource(R.string.settings_cap_restart_title, assistantName),
                style = PersonaTheme.type.headline,
                color = PersonaTheme.palette.ink,
                modifier = Modifier.weight(1f),
            )
            JTag(badgeText, status = if (isDone) Status.Unread else Status.NeedsYou)
        }
        Spacer(Modifier.height(Tokens.Space.xs))
        Text(
            text = hintText,
            style = PersonaTheme.type.callout,
            color = PersonaTheme.palette.ink2,
        )
        restartError?.let { error ->
            Spacer(Modifier.height(Tokens.Space.xs))
            Text(
                text = managerRestartErrorMessage(res, error),
                style = PersonaTheme.type.caption,
                color = PersonaTheme.palette.danger.text,
            )
        }
        if (!isDone && canRestart) {
            Spacer(Modifier.height(Tokens.Space.m))
            JButton(
                text = stringResource(R.string.settings_cap_restart_action),
                onClick = onRequestRestart,
                modifier = Modifier.testTag("capability-restart-button"),
                kind = JButtonKind.Primary,
                size = JButtonSize.Medium,
                icon = PersonaIcons.retry,
                enabled = !isRestarting,
                loading = isRestarting,
                loadingText = stringResource(R.string.settings_cap_restart_restarting),
            )
        }
    }
}

private data class CapabilityLinkRow(
    val key: String,
    val title: String,
    val subtitle: String?,
    val icon: persona.core.designsystem.icons.PhIcon,
    val readOnlyBadge: String? = null,
    val destination: NavKey?,
)

private fun LazyListScope.capabilitySettingsLinksContent(
    res: Resources,
    detail: CapabilityDetail,
    managerId: String,
    defaultManagerId: String?,
    inboxSourcesTitle: String,
    canNavigate: Boolean,
    onOpen: (NavKey) -> Unit,
) {
    val item = detail.item
    val routeManager = managerId.takeIf { defaultManagerId == null || it != defaultManagerId }
    val rows = buildList {
        val seenTargets = hashSetOf<NavKey>()
        val isExternalExtension = item.origin == CapabilityOrigin.InstalledExtension ||
            item.origin == CapabilityOrigin.ConfiguredExtension
        if (item.ref.kind == CapabilityKind.Extension || isExternalExtension) {
            val extTarget = ExtensionRoute(item.ref.id.raw, manager = routeManager)
            seenTargets += extTarget
            add(
                CapabilityLinkRow(
                    key = "manage-extension-${item.ref.id.raw}",
                    title = res.getString(R.string.settings_cap_section_extension_manage),
                    subtitle = res.getString(R.string.settings_cap_section_extension_manage_hint),
                    icon = PersonaIcons.settings,
                    destination = extTarget,
                ),
            )
        }
        detail.sections.forEachIndexed { index, section ->
            val target = resolveSectionNavKey(section.ref, routeManager, inboxSourcesTitle)
            if (target != null && !seenTargets.add(target)) return@forEachIndexed
            val title = when (section.kind) {
                CapabilitySectionKind.Connection -> res.getString(R.string.settings_cap_section_connection)
                CapabilitySectionKind.Routing -> res.getString(R.string.settings_cap_section_routing)
                CapabilitySectionKind.Configuration -> res.getString(R.string.settings_cap_section_configuration)
                is CapabilitySectionKind.Unknown -> section.kind.raw.replace('_', ' ')
            }
            val readOnlyBadge = when {
                section.edit == CapabilitySectionEdit.ReadOnly -> res.getString(R.string.settings_cap_status_read_only)
                section.credentialsEdit == CapabilitySectionEdit.ReadOnly -> res.getString(R.string.settings_cap_section_credentials_read_only)
                else -> null
            }
            val subtitle = if (section.edit == CapabilitySectionEdit.ReadOnly) {
                res.getString(R.string.settings_cap_section_read_only_hint)
            } else {
                capabilityStatusDisplay(res, section.availability, section.ref, null, null).text
            }
            add(
                CapabilityLinkRow(
                    key = "section-$index-${section.kind.raw}-${section.ref.kind.raw}-${section.ref.id.raw}",
                    title = title,
                    subtitle = subtitle,
                    icon = when (section.kind) {
                        CapabilitySectionKind.Connection -> PersonaIcons.link
                        CapabilitySectionKind.Routing -> PersonaIcons.channels
                        else -> PersonaIcons.settings
                    },
                    readOnlyBadge = readOnlyBadge,
                    destination = target,
                ),
            )
        }
        // Local device configuration association for iPhone/phone-extra without granting device consent.
        val isPhoneCapability = (item.ref.kind == CapabilityKind.Extension && item.ref.id.raw == "iphone") ||
            item.moduleLifecycle?.moduleId?.raw == "phone-extra"
        if (isPhoneCapability) {
            val phoneTarget = SettingsPageRoute(SettingsPage.PhoneData)
            if (seenTargets.add(phoneTarget)) {
                add(
                    CapabilityLinkRow(
                        key = "device-local-phone",
                        title = res.getString(R.string.settings_cap_section_this_device),
                        subtitle = res.getString(R.string.settings_cap_section_this_device_hint),
                        icon = PersonaIcons.thisDevice,
                        destination = phoneTarget,
                    ),
                )
            }
        }
    }

    if (rows.isEmpty()) return

    item("cap-settings-header") {
        JSectionHeader(stringResource(R.string.settings_cap_section_settings))
    }
    itemsIndexed(rows, key = { _, row -> row.key }) { index, row ->
        JGroupItem(GroupPosition.of(index, rows.size)) {
            val click = if (canNavigate && row.destination != null) {
                { onOpen(row.destination) }
            } else null
            JRow(
                title = row.title,
                subtitle = row.subtitle,
                subtitleLines = Int.MAX_VALUE,
                leadingIcon = row.icon,
                trailing = row.readOnlyBadge?.let { badge -> { JTag(badge) } },
                chevron = click != null,
                onClick = click,
            )
        }
    }
}

private fun resolveSectionNavKey(
    ref: CapabilityRef,
    routeManager: String?,
    inboxSourcesTitle: String,
): NavKey? = when (ref.kind) {
    CapabilityKind.Extension -> ExtensionRoute(ref.id.raw, manager = routeManager)
    CapabilityKind.Connector -> ConnectorRoute(ref.id.raw, manager = routeManager)
    CapabilityKind.Channel -> ChannelRoute(ref.id.raw)
    CapabilityKind.Service -> when (ref.id.raw) {
        "mail" -> SettingsPageRoute(SettingsPage.Mail)
        "feishu-bot" -> SettingsPageRoute(SettingsPage.FeishuBot)
        "lark" -> SettingsPageRoute(SettingsPage.Feishu)
        else -> null
    }
    CapabilityKind.PushSource, CapabilityKind.Subscription ->
        ExtensionUiRoute(SUBSCRIPTIONS_UI, "pages", inboxSourcesTitle)
    CapabilityKind.BuiltinModule, is CapabilityKind.Unknown -> null
}

@OptIn(ExperimentalLayoutApi::class)
private fun LazyListScope.capabilityContributionsContent(
    res: Resources,
    detail: CapabilityDetail,
    lifecycle: EffectiveModuleLifecycle?,
    open: Boolean,
    onToggle: () -> Unit,
) {
    val contributions = detail.item.contributions.orEmpty()
    if (contributions.isEmpty()) return
    val totalCount = contributions.sumOf(CapabilityContribution::count)
    val inactive = detail.item.availability.state == CapabilityState.ModuleOff ||
        detail.item.availability.state == CapabilityState.Disabled ||
        (lifecycle != null && !lifecycle.loaded)

    item("cap-contributions-header") {
        JCollapsibleSectionHeader(
            title = stringResource(R.string.settings_cap_contributions_title),
            open = open,
            onToggle = onToggle,
            count = totalCount,
            toggleTestTag = "capability-contributions-toggle",
        )
    }

    item("cap-contributions-summary") {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = rowPadding, vertical = Tokens.Space.xs),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Text(
                text = stringResource(R.string.settings_cap_contributions_summary, totalCount, contributions.size),
                style = PersonaTheme.type.caption,
                color = PersonaTheme.palette.ink3,
                modifier = Modifier.weight(1f),
            )
            JTag(
                text = stringResource(
                    if (inactive) R.string.settings_cap_contributions_badge_inactive
                    else R.string.settings_cap_contributions_badge_declared,
                ),
            )
        }
    }

    if (!open) return

    item("cap-contributions-hint") {
        SettingsCaption(
            stringResource(
                if (inactive) R.string.settings_cap_contributions_hint_inactive
                else R.string.settings_cap_contributions_hint_declared,
            ),
            Modifier
                .padding(horizontal = rowPadding, vertical = Tokens.Space.xs)
                .testTag("capability-contributions-hint"),
        )
    }

    itemsIndexed(contributions, key = { _, entry -> "contrib-${entry.point.raw}" }) { index, entry ->
        val display = contributionPointDisplay(res, entry.point.raw)
        val names = entry.names.orEmpty().filter(String::isNotBlank)
        JGroupItem(GroupPosition.of(index, contributions.size)) {
            Column(Modifier.fillMaxWidth()) {
                JRow(
                    title = display.label,
                    leadingIcon = display.icon,
                    value = entry.count.toString(),
                    chevron = false,
                )
                if (names.isNotEmpty()) {
                    FlowRow(
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(
                                start = rowPadding,
                                end = rowPadding,
                                bottom = Tokens.Space.s,
                            ),
                        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    ) {
                        names.forEach { name ->
                            JTag(name)
                        }
                    }
                }
            }
        }
    }
}
