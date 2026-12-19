package persona.feature.settings

import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.rememberScrollState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.navigation3.runtime.NavKey
import kotlinx.coroutines.launch
import persona.core.contracts.api.ChannelManagement
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.CurrentAssistant
import persona.core.contracts.api.ExtensionManagement
import persona.core.contracts.api.SUBSCRIPTIONS_UI
import persona.core.contracts.api.supportsCapabilitiesCatalog
import persona.core.contracts.api.supportsIntegrationsProjection
import persona.core.contracts.generated.IntegrationCategoryID
import persona.core.contracts.generated.IntegrationCategoryMeta
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JChannelMark
import persona.core.designsystem.JChip
import persona.core.designsystem.JCollapsibleSectionHeader
import persona.core.designsystem.JEmptyState
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JListPage
import persona.core.designsystem.JLoading
import persona.core.designsystem.JNotice
import persona.core.designsystem.JRow
import persona.core.designsystem.JSearchField
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.JStateLabel
import persona.core.designsystem.LocalLarkFeatures
import persona.core.designsystem.LocalManagerRoster
import persona.core.designsystem.MailAccess
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.rowPadding
import persona.core.navigation.CapabilityDetailRoute
import persona.core.navigation.ChannelRoute
import persona.core.navigation.ConnectorRoute
import persona.core.navigation.ExtensionCatalogRoute
import persona.core.navigation.ExtensionMarketRoute
import persona.core.navigation.ExtensionRoute
import persona.core.navigation.ExtensionUiRoute
import persona.core.navigation.SettingsPage
import persona.core.navigation.SettingsPageRoute

/**
 * Settings › Integrations & Extensions (#28870 / #28451 / #18024 / #14802):
 * consumes `/api/v1/assistant/capabilities` with server-driven open categories and collapsible
 * advanced built-ins whenever the target Manager advertises `capabilities_catalog_v1`, while
 * preserving the legacy local-assembly fallback for older Managers.
 */
@Composable
internal fun IntegrationsPage(
    services: SettingsServices,
    mine: SettingsServices,
    assistant: CurrentAssistant,
    owner: String?,
    channelService: ChannelManagement?,
    mailAccess: MailAccess,
    channelsAvailable: Boolean,
    extensionsAvailable: Boolean,
    inboxSources: Boolean,
    phonePermissionsOn: Int,
    connection: ConnectionState,
    slots: ExtensionSlots?,
    slotsState: ExtensionSlotsState,
    slotCards: List<ExtensionCardSlot>,
    detailKey: NavKey?,
    onBack: () -> Unit,
    onOpenDestination: (IntegrationDestination) -> Unit,
    onNavigate: ((NavKey) -> Unit)?,
    onOpenPage: (SettingsPage) -> Unit,
    onOpenExternalSources: (() -> Unit)? = null,
) {
    val res = LocalResources.current
    val scope = rememberCoroutineScope()
    val larkChats = LocalLarkFeatures.current.chats
    val connectorsService = mine.connectors.takeUnless { services.demo }
    val extensionService = mine.extensions.takeUnless { services.demo }
    val assistantRepo = services.assistant.takeUnless { services.demo }
    val capabilitiesApi = services.capabilitiesCatalog.takeUnless { services.demo }
    val projectionApi = services.integrationsProjection.takeUnless { services.demo }
    val supportsServerCatalog = !services.demo && capabilitiesApi != null && assistant.manager.supportsCapabilitiesCatalog()
    val supportsProjectionCatalog = !services.demo && !supportsServerCatalog && projectionApi != null && assistant.manager.supportsIntegrationsProjection()
    val model = remember(channelService, extensionService, connectorsService, assistantRepo, capabilitiesApi, projectionApi, assistant.id) {
        IntegrationsListModel(channelService, extensionService, connectorsService, assistantRepo, capabilitiesApi, projectionApi)
    }
    val state by model.state.collectAsState()

    var legacyFilterName by rememberSaveable { mutableStateOf(IntegrationFilter.All.name) }
    val activeLegacyFilter = IntegrationFilter.entries.firstOrNull { it.name == legacyFilterName } ?: IntegrationFilter.All

    var sourceFilterName by rememberSaveable(assistant.id) { mutableStateOf(CapabilitySourceFilter.All.name) }
    val activeSourceFilter = CapabilitySourceFilter.entries.firstOrNull { it.name == sourceFilterName } ?: CapabilitySourceFilter.All
    var selectedCategoryRaw by rememberSaveable(assistant.id) { mutableStateOf<String?>(null) }
    var searchQuery by rememberSaveable(assistant.id) { mutableStateOf("") }
    var advancedExpanded by rememberSaveable(assistant.id) { mutableStateOf(false) }

    val loadAll: (Boolean) -> Unit = { refreshAssistant ->
        if (!services.demo) {
            scope.launch {
                model.load(
                    channelsAvailable = channelsAvailable,
                    extensionsAvailable = extensionsAvailable,
                    mailAccess = mailAccess,
                    larkChats = larkChats,
                    refreshAssistant = refreshAssistant,
                    assistant = assistant,
                )
            }
            if (slots != null && connection == ConnectionState.Online) {
                scope.launch { slots.load() }
            }
        }
    }

    IntegrationsLoadEffects(
        model = model,
        demo = services.demo,
        connection = connection,
        channelsAvailable = channelsAvailable,
        extensionsAvailable = extensionsAvailable,
        mailAccess = mailAccess,
        larkChats = larkChats,
        assistant = assistant,
        supportsServerCatalog = supportsServerCatalog,
        supportsProjectionCatalog = supportsProjectionCatalog,
        extensionService = extensionService,
    )

    val logoApi = extensionService?.let { rememberPinned(it, listOf(listOf("extensions"), listOf("plugins")), assistant.id) }
    val logoLoader = rememberExtensionLogoLoader(logoApi)
    val subscriptionCounts = rememberSubscriptionCounts(extensionService.takeIf { inboxSources }) { true }
    val failingSubscriptions = subscriptionCounts?.second ?: 0

    val useServerUi = supportsServerCatalog || state.usesServerCapabilities
    val useProjectionUi = !useServerUi && (supportsProjectionCatalog || state.usesIntegrationsProjection)
    val serverSnapshot = remember(res, state.serverCatalog, assistant.id, phonePermissionsOn) {
        state.serverCatalog?.let { raw ->
            buildServerCapabilityCatalog(
                res = res,
                catalog = raw,
                managerId = state.serverCatalogManager ?: assistant.id,
                includePhone = true,
                phonePermissionsOn = phonePermissionsOn,
            )
        }
    }
    val projectionSnapshot = remember(res, state.projectionCatalog, state.projectionManager, assistant.id, assistant.roster?.defaultManagerId) {
        state.projectionCatalog?.let { raw ->
            buildIntegrationProjectionCatalog(
                res = res,
                catalog = raw,
                managerId = state.projectionManager ?: assistant.id,
                defaultManagerId = assistant.roster?.defaultManagerId,
            )
        }
    }
    val legacyCatalog = remember(
        res,
        useServerUi,
        useProjectionUi,
        state.channels,
        state.extensions,
        state.connectors,
        state.mailAccounts,
        state.larkStatus,
        mailAccess,
        larkChats,
        phonePermissionsOn,
        assistant,
        owner,
        services.demo,
    ) {
        if (useServerUi || useProjectionUi) IntegrationCatalogSnapshot()
        else buildIntegrationCatalog(
            res = res,
            input = IntegrationCatalogInput(
                channels = if (services.demo) emptyList() else state.channels,
                extensions = if (services.demo) emptyList() else state.extensions,
                connectors = if (services.demo) emptyList() else state.connectors,
                mailAccounts = if (services.demo) null else state.mailAccounts,
                larkStatus = if (services.demo) null else state.larkStatus,
                mailAccess = if (services.demo) MailAccess.StoredOnly else mailAccess,
                larkChats = if (services.demo) false else larkChats,
                phonePermissionsOn = phonePermissionsOn,
                assistant = assistant,
                owner = owner,
                includePhone = true,
            ),
        )
    }

    val selectedCategory = selectedCategoryRaw?.takeIf { raw ->
        serverSnapshot?.visibleCategories?.any { it.id.raw == raw } == true
    }?.let(::IntegrationCategoryID)
    val serverAttention = (serverSnapshot?.attentionCount ?: 0) + if (inboxSources && failingSubscriptions > 0) 1 else 0
    val effectiveSourceFilter = if (activeSourceFilter == CapabilitySourceFilter.Attention && serverAttention == 0) {
        CapabilitySourceFilter.All
    } else activeSourceFilter
    val serverPartition = remember(serverSnapshot, effectiveSourceFilter, selectedCategory, searchQuery) {
        serverSnapshot?.partition(effectiveSourceFilter, selectedCategory, searchQuery)
            ?: CapabilityCatalogPartition(emptyList(), emptyList())
    }

    val activeAttention = if (useProjectionUi) {
        (projectionSnapshot?.attentionCount ?: 0) + if (inboxSources && failingSubscriptions > 0) 1 else 0
    } else {
        legacyCatalog.attentionCount + if (inboxSources && failingSubscriptions > 0) 1 else 0
    }
    val effectiveLegacyFilter = if (activeLegacyFilter == IntegrationFilter.Attention && activeAttention == 0) {
        IntegrationFilter.All
    } else activeLegacyFilter
    val projectionSections = remember(projectionSnapshot, effectiveLegacyFilter) {
        projectionSnapshot?.sections(effectiveLegacyFilter).orEmpty()
    }
    val legacySections = remember(legacyCatalog, effectiveLegacyFilter) { legacyCatalog.sections(effectiveLegacyFilter) }

    val showInboxShortcut = !services.demo && inboxSources && onNavigate != null && if (useServerUi) {
        searchQuery.isBlank() && (
            selectedCategory == null || selectedCategory.raw == "data"
            ) && (
            effectiveSourceFilter == CapabilitySourceFilter.All ||
                (effectiveSourceFilter == CapabilitySourceFilter.Attention && failingSubscriptions > 0)
            )
    } else {
        effectiveLegacyFilter == IntegrationFilter.All ||
            effectiveLegacyFilter == IntegrationFilter.Data ||
            (effectiveLegacyFilter == IntegrationFilter.Attention && failingSubscriptions > 0)
    }
    val showMarketShortcut = !services.demo && state.marketsAvailable && onNavigate != null &&
        (!useServerUi || searchQuery.isBlank())
    val showSlots = !services.demo && onNavigate != null &&
        (assistant.roster == null || assistant.id == assistant.roster?.defaultManagerId) &&
        if (useServerUi) {
            searchQuery.isBlank() && selectedCategory == null && effectiveSourceFilter == CapabilitySourceFilter.All
        } else {
            effectiveLegacyFilter == IntegrationFilter.All || effectiveLegacyFilter == IntegrationFilter.Tools
        }
    val showExternalSourcesRow = onOpenExternalSources != null && !services.demo && if (useServerUi) {
        searchQuery.isBlank() && (selectedCategory == null || selectedCategory.raw == "data") &&
            effectiveSourceFilter != CapabilitySourceFilter.Attention
    } else {
        effectiveLegacyFilter == IntegrationFilter.All || effectiveLegacyFilter == IntegrationFilter.Data
    }
    val showSentRow = services.sent != null && !services.demo && if (useServerUi) {
        searchQuery.isBlank() && (selectedCategory == null || selectedCategory.raw == "data") &&
            effectiveSourceFilter != CapabilitySourceFilter.Attention
    } else {
        effectiveLegacyFilter == IntegrationFilter.All || effectiveLegacyFilter == IntegrationFilter.Data
    }
    val inboxSourcesTitle = stringResource(R.string.settings_inbox_sources)
    val roster = LocalManagerRoster.current

    JListPage(
        title = stringResource(R.string.settings_home_integrations),
        onBack = onBack,
        refreshing = state.loading && state.loadedOnce,
        onRefresh = { loadAll(true) },
    ) {
        if (services.demo) {
            item("integrations-demo") {
                JNotice(stringResource(R.string.settings_integrations_demo_notice))
            }
        }
        if (!useServerUi && !useProjectionUi && state.partialError) {
            item("integrations-partial-error") {
                JNotice(
                    stringResource(R.string.settings_integrations_partial_error),
                    Modifier.padding(top = Tokens.Space.m),
                    status = Status.NeedsYou,
                    actionLabel = stringResource(R.string.settings_src_retry),
                    onAction = { loadAll(false) },
                )
            }
        }
        item("integrations-intro") {
            SettingsCaption(
                stringResource(R.string.settings_integrations_intro),
                Modifier.padding(horizontal = rowPadding, vertical = Tokens.Space.s),
            )
        }
        integrationsQuickShortcuts(
            showInboxSources = showInboxShortcut,
            inboxSourcesTitle = inboxSourcesTitle,
            subscriptionCounts = subscriptionCounts,
            showMarket = showMarketShortcut,
            detailKey = detailKey,
            onOpenInboxSources = {
                onNavigate?.invoke(ExtensionUiRoute(SUBSCRIPTIONS_UI, "pages", inboxSourcesTitle))
            },
            onOpenMarket = { onNavigate?.invoke(ExtensionMarketRoute) },
        )
        if (showSlots) {
            extensionSlotItems(
                state = slotsState,
                cards = slotCards,
                selected = { place ->
                    detailKey == ExtensionUiRoute(place.extension, place.id, place.title.ifBlank { place.id })
                },
                onOpen = { place ->
                    onNavigate?.invoke(ExtensionUiRoute(place.extension, place.id, place.title.ifBlank { place.id }))
                },
            )
        }
        if (useServerUi) {
            serverCapabilitiesContent(
                state = state,
                snapshot = serverSnapshot,
                partition = serverPartition,
                sourceFilter = effectiveSourceFilter,
                attentionCount = serverAttention,
                selectedCategory = selectedCategory,
                searchQuery = searchQuery,
                advancedExpanded = advancedExpanded,
                detailKey = detailKey,
                roster = roster,
                logoApi = logoApi,
                logoLoader = logoLoader,
                errorText = state.serverCatalogError?.let { capabilityErrorMessage(res, it, detail = false) },
                onSourceFilter = { sourceFilterName = it.name },
                onSelectCategory = { next -> selectedCategoryRaw = next?.raw },
                onSearchChange = { searchQuery = it },
                onToggleAdvanced = { advancedExpanded = !advancedExpanded },
                onResetFilters = {
                    sourceFilterName = CapabilitySourceFilter.All.name
                    selectedCategoryRaw = null
                    searchQuery = ""
                },
                onRetry = { loadAll(false) },
                onOpenDestination = onOpenDestination,
            )
        } else if (useProjectionUi) {
            integrationsProjectionContent(
                state = state,
                snapshot = projectionSnapshot,
                sections = projectionSections,
                activeFilter = effectiveLegacyFilter,
                attentionCount = activeAttention,
                detailKey = detailKey,
                roster = roster,
                logoApi = logoApi,
                logoLoader = logoLoader,
                errorText = state.projectionError?.let { projectionErrorMessage(res, it) },
                onSelectFilter = { legacyFilterName = it.name },
                onRetry = { loadAll(false) },
                onOpenDestination = onOpenDestination,
            )
        } else {
            legacyIntegrationsContent(
                demo = services.demo,
                state = state,
                catalog = legacyCatalog,
                sections = legacySections,
                activeFilter = effectiveLegacyFilter,
                attentionCount = activeAttention,
                detailKey = detailKey,
                roster = roster,
                logoApi = logoApi,
                logoLoader = logoLoader,
                onSelectFilter = { legacyFilterName = it.name },
                onOpenDestination = onOpenDestination,
            )
        }
        integrationsFooterRows(
            showExternalSourcesRow = showExternalSourcesRow,
            showSentRow = showSentRow,
            detailKey = detailKey,
            onOpenExternalSources = onOpenExternalSources,
            onOpenPage = onOpenPage,
        )
    }
}

@Composable
private fun IntegrationsLoadEffects(
    model: IntegrationsListModel,
    demo: Boolean,
    connection: ConnectionState,
    channelsAvailable: Boolean,
    extensionsAvailable: Boolean,
    mailAccess: MailAccess,
    larkChats: Boolean,
    assistant: CurrentAssistant,
    supportsServerCatalog: Boolean,
    supportsProjectionCatalog: Boolean,
    extensionService: ExtensionManagement?,
) {
    LaunchedEffect(
        model,
        demo,
        channelsAvailable,
        extensionsAvailable,
        mailAccess,
        larkChats,
        connection,
        assistant.id,
        supportsServerCatalog,
        supportsProjectionCatalog,
    ) {
        if (!demo && connection == ConnectionState.Online) {
            model.load(
                channelsAvailable = channelsAvailable,
                extensionsAvailable = extensionsAvailable,
                mailAccess = mailAccess,
                larkChats = larkChats,
                refreshAssistant = false,
                assistant = assistant,
            )
        }
    }
    LaunchedEffect(extensionService, model, assistant.id, supportsServerCatalog, supportsProjectionCatalog) {
        if (extensionService != null) {
            ExtensionChanges.of(extensionService).collect {
                model.load(
                    channelsAvailable = channelsAvailable,
                    extensionsAvailable = extensionsAvailable,
                    mailAccess = mailAccess,
                    larkChats = larkChats,
                    refreshAssistant = false,
                    assistant = assistant,
                )
            }
        }
    }
    LaunchedEffect(model, assistant.id, supportsServerCatalog) {
        if (supportsServerCatalog) {
            CapabilityChanges.updates.collect { changedManager ->
                if (changedManager == assistant.id) {
                    model.load(
                        channelsAvailable = channelsAvailable,
                        extensionsAvailable = extensionsAvailable,
                        mailAccess = mailAccess,
                        larkChats = larkChats,
                        refreshAssistant = false,
                        assistant = assistant,
                    )
                }
            }
        }
    }
}

private fun LazyListScope.serverCapabilitiesContent(
    state: IntegrationsUiState,
    snapshot: ServerCapabilityCatalogSnapshot?,
    partition: CapabilityCatalogPartition,
    sourceFilter: CapabilitySourceFilter,
    attentionCount: Int,
    selectedCategory: IntegrationCategoryID?,
    searchQuery: String,
    advancedExpanded: Boolean,
    detailKey: NavKey?,
    roster: persona.core.contracts.api.ManagerRoster?,
    logoApi: ExtensionManagement?,
    logoLoader: coil3.ImageLoader?,
    errorText: String?,
    onSourceFilter: (CapabilitySourceFilter) -> Unit,
    onSelectCategory: (IntegrationCategoryID?) -> Unit,
    onSearchChange: (String) -> Unit,
    onToggleAdvanced: () -> Unit,
    onResetFilters: () -> Unit,
    onRetry: () -> Unit,
    onOpenDestination: (IntegrationDestination) -> Unit,
) {
    if (errorText != null) {
        item("capabilities-error") {
            JNotice(
                text = errorText,
                modifier = Modifier
                    .padding(top = Tokens.Space.m)
                    .testTag("capabilities-error-notice"),
                status = Status.NeedsYou,
                icon = PersonaIcons.error,
                actionLabel = stringResource(R.string.settings_src_retry),
                onAction = onRetry,
            )
        }
        return
    }
    if (state.loading && snapshot == null) {
        item("capabilities-loading") { JLoading() }
        return
    }
    if (snapshot == null) return

    item("capabilities-controls") {
        CapabilitiesFilterControls(
            snapshot = snapshot,
            sourceFilter = sourceFilter,
            attentionCount = attentionCount,
            selectedCategory = selectedCategory,
            searchQuery = searchQuery,
            onSourceFilter = onSourceFilter,
            onSelectCategory = onSelectCategory,
            onSearchChange = onSearchChange,
        )
    }

    if (partition.isEmpty) {
        item("capabilities-empty") {
            val filtered = sourceFilter != CapabilitySourceFilter.All || selectedCategory != null || searchQuery.isNotBlank()
            JEmptyState(
                title = stringResource(
                    if (filtered) R.string.settings_cap_empty_search_title
                    else R.string.settings_integrations_empty_all_title,
                ),
                description = stringResource(
                    if (filtered) R.string.settings_cap_empty_search_detail
                    else R.string.settings_integrations_empty_all_detail,
                ),
                icon = PersonaIcons.skills,
                action = if (filtered) {
                    {
                        JButton(
                            stringResource(R.string.settings_cap_reset_filters),
                            onClick = onResetFilters,
                            kind = JButtonKind.Secondary,
                            size = JButtonSize.Small,
                        )
                    }
                } else null,
            )
        }
        return
    }

    partition.primarySections.forEach { section ->
        item("cap-section-${section.group.name}") {
            JSectionHeader(
                stringResource(section.group.titleRes()),
                count = section.items.size.takeIf { section.items.size > 1 },
            )
        }
        itemsIndexed(section.items, key = { _, item -> item.key }) { index, item ->
            JGroupItem(GroupPosition.of(index, section.items.size)) {
                IntegrationCatalogRow(
                    item = item,
                    selected = isIntegrationItemSelected(item, detailKey, roster),
                    logoApi = logoApi,
                    logoLoader = logoLoader,
                    onClick = item.destination?.let { dest -> { onOpenDestination(dest) } },
                )
            }
        }
    }

    if (partition.advancedBuiltin.isNotEmpty()) {
        item("cap-advanced-header") {
            JCollapsibleSectionHeader(
                title = stringResource(R.string.settings_cap_group_advanced_builtin),
                open = advancedExpanded,
                onToggle = onToggleAdvanced,
                count = partition.advancedBuiltin.size,
                toggleTestTag = "capabilities-advanced-toggle",
            )
        }
        if (!advancedExpanded) {
            item("cap-advanced-hint") {
                SettingsCaption(
                    stringResource(R.string.settings_cap_group_advanced_builtin_hint),
                    Modifier.padding(horizontal = rowPadding, vertical = Tokens.Space.xs),
                )
            }
        } else {
            itemsIndexed(partition.advancedBuiltin, key = { _, item -> item.key }) { index, item ->
                JGroupItem(GroupPosition.of(index, partition.advancedBuiltin.size)) {
                    IntegrationCatalogRow(
                        item = item,
                        selected = isIntegrationItemSelected(item, detailKey, roster),
                        logoApi = logoApi,
                        logoLoader = logoLoader,
                        onClick = item.destination?.let { dest -> { onOpenDestination(dest) } },
                    )
                }
            }
        }
    }
}

@Composable
private fun CapabilitiesFilterControls(
    snapshot: ServerCapabilityCatalogSnapshot,
    sourceFilter: CapabilitySourceFilter,
    attentionCount: Int,
    selectedCategory: IntegrationCategoryID?,
    searchQuery: String,
    onSourceFilter: (CapabilitySourceFilter) -> Unit,
    onSelectCategory: (IntegrationCategoryID?) -> Unit,
    onSearchChange: (String) -> Unit,
) {
    Column(
        modifier = Modifier
            .fillMaxWidth()
            .padding(top = Tokens.Space.s, bottom = Tokens.Space.xs),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        JSearchField(
            query = searchQuery,
            onQueryChange = onSearchChange,
            placeholder = stringResource(R.string.settings_cap_search_placeholder),
            modifier = Modifier
                .fillMaxWidth()
                .testTag("capabilities-search-field"),
        )
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .horizontalScroll(rememberScrollState())
                .testTag("capabilities-source-bar"),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            JChip(
                text = stringResource(R.string.settings_cap_source_all),
                selected = sourceFilter == CapabilitySourceFilter.All,
                count = snapshot.sourceCount(CapabilitySourceFilter.All).takeIf { it > 0 },
                onClick = { onSourceFilter(CapabilitySourceFilter.All) },
            )
            JChip(
                text = stringResource(R.string.settings_cap_source_installed),
                selected = sourceFilter == CapabilitySourceFilter.Installed,
                count = snapshot.sourceCount(CapabilitySourceFilter.Installed).takeIf { it > 0 },
                onClick = { onSourceFilter(CapabilitySourceFilter.Installed) },
            )
            JChip(
                text = stringResource(R.string.settings_cap_source_builtin),
                selected = sourceFilter == CapabilitySourceFilter.Builtin,
                count = snapshot.sourceCount(CapabilitySourceFilter.Builtin).takeIf { it > 0 },
                onClick = { onSourceFilter(CapabilitySourceFilter.Builtin) },
            )
            if (attentionCount > 0 || sourceFilter == CapabilitySourceFilter.Attention) {
                JChip(
                    text = stringResource(R.string.settings_integrations_filter_attention),
                    selected = sourceFilter == CapabilitySourceFilter.Attention,
                    status = Status.NeedsYou,
                    count = attentionCount.takeIf { it > 0 },
                    onClick = { onSourceFilter(CapabilitySourceFilter.Attention) },
                )
            }
        }
        val categories = snapshot.visibleCategories
        if (categories.isNotEmpty()) {
            CapabilitiesCategoryBar(
                categories = categories,
                selectedCategory = selectedCategory,
                onSelectCategory = onSelectCategory,
            )
        }
    }
}

@Composable
private fun CapabilitiesCategoryBar(
    categories: List<IntegrationCategoryMeta>,
    selectedCategory: IntegrationCategoryID?,
    onSelectCategory: (IntegrationCategoryID?) -> Unit,
) {
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .horizontalScroll(rememberScrollState())
            .testTag("capabilities-category-bar"),
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        JChip(
            text = stringResource(R.string.settings_cap_categories_all),
            selected = selectedCategory == null,
            onClick = { onSelectCategory(null) },
        )
        categories.forEach { category ->
            val active = selectedCategory == category.id
            JChip(
                text = category.label,
                selected = active,
                icon = resolveCategoryIcon(category.icon),
                count = category.count,
                onClick = { onSelectCategory(if (active) null else category.id) },
                modifier = Modifier.testTag("capability-category-${category.id.raw}"),
            )
        }
    }
}

private fun LazyListScope.integrationsProjectionContent(
    state: IntegrationsUiState,
    snapshot: IntegrationProjectionSnapshot?,
    sections: List<IntegrationCatalogSection>,
    activeFilter: IntegrationFilter,
    attentionCount: Int,
    detailKey: NavKey?,
    roster: persona.core.contracts.api.ManagerRoster?,
    logoApi: ExtensionManagement?,
    logoLoader: coil3.ImageLoader?,
    errorText: String?,
    onSelectFilter: (IntegrationFilter) -> Unit,
    onRetry: () -> Unit,
    onOpenDestination: (IntegrationDestination) -> Unit,
) {
    if (errorText != null) {
        item("projection-error") {
            JNotice(
                text = errorText,
                modifier = Modifier
                    .padding(top = Tokens.Space.m)
                    .testTag("integrations-projection-error"),
                status = Status.NeedsYou,
                icon = PersonaIcons.error,
                actionLabel = stringResource(R.string.settings_src_retry),
                onAction = onRetry,
            )
        }
        return
    }
    if (state.loading && snapshot == null) {
        item("projection-loading") { JLoading() }
        return
    }
    if (snapshot == null) return

    if (snapshot.degradedSources.isNotEmpty()) {
        item("projection-degraded") {
            JNotice(
                text = stringResource(R.string.settings_integ_v2_projection_degraded),
                modifier = Modifier
                    .padding(top = Tokens.Space.m)
                    .testTag("integrations-projection-degraded"),
                status = Status.NeedsYou,
                actionLabel = stringResource(R.string.settings_src_retry),
                onAction = onRetry,
            )
        }
    }
    item("projection-filters") {
        IntegrationsFilterBar(
            selected = activeFilter,
            countOf = snapshot::count,
            attentionCount = attentionCount,
            onSelect = onSelectFilter,
        )
    }
    if (sections.isEmpty()) {
        item("projection-empty") {
            val filtered = activeFilter != IntegrationFilter.All
            JEmptyState(
                title = stringResource(
                    if (filtered) R.string.settings_integrations_empty_filtered_title
                    else R.string.settings_integrations_empty_all_title,
                ),
                description = stringResource(
                    if (filtered) R.string.settings_integrations_empty_filtered_detail
                    else R.string.settings_integrations_empty_all_detail,
                ),
                icon = PersonaIcons.skills,
                action = if (filtered) {
                    {
                        JButton(
                            stringResource(R.string.settings_integrations_show_all),
                            onClick = { onSelectFilter(IntegrationFilter.All) },
                            kind = JButtonKind.Secondary,
                            size = JButtonSize.Small,
                        )
                    }
                } else null,
            )
        }
        return
    }
    sections.forEach { section ->
        item("proj-section-${section.group.name}") {
            JSectionHeader(
                stringResource(section.group.titleRes()),
                count = section.items.size.takeIf { section.items.size > 1 },
            )
        }
        itemsIndexed(section.items, key = { _, item -> item.key }) { index, item ->
            JGroupItem(GroupPosition.of(index, section.items.size)) {
                IntegrationCatalogRow(
                    item = item,
                    selected = isIntegrationItemSelected(item, detailKey, roster),
                    logoApi = logoApi,
                    logoLoader = logoLoader,
                    onClick = item.destination?.let { dest -> { onOpenDestination(dest) } },
                )
            }
        }
    }
}

private fun LazyListScope.legacyIntegrationsContent(
    demo: Boolean,
    state: IntegrationsUiState,
    catalog: IntegrationCatalogSnapshot,
    sections: List<IntegrationCatalogSection>,
    activeFilter: IntegrationFilter,
    attentionCount: Int,
    detailKey: NavKey?,
    roster: persona.core.contracts.api.ManagerRoster?,
    logoApi: ExtensionManagement?,
    logoLoader: coil3.ImageLoader?,
    onSelectFilter: (IntegrationFilter) -> Unit,
    onOpenDestination: (IntegrationDestination) -> Unit,
) {
    item("integrations-filters") {
        IntegrationsFilterBar(
            selected = activeFilter,
            countOf = catalog::count,
            attentionCount = attentionCount,
            onSelect = onSelectFilter,
        )
    }
    if (!demo && state.loading && !state.loadedOnce) {
        item("integrations-loading") { JLoading() }
    }
    if (sections.isEmpty() && (!state.loading || state.loadedOnce || demo)) {
        item("integrations-empty") {
            val filtered = activeFilter != IntegrationFilter.All
            JEmptyState(
                title = stringResource(
                    if (filtered) R.string.settings_integrations_empty_filtered_title
                    else R.string.settings_integrations_empty_all_title,
                ),
                description = stringResource(
                    if (filtered) R.string.settings_integrations_empty_filtered_detail
                    else R.string.settings_integrations_empty_all_detail,
                ),
                icon = PersonaIcons.skills,
                action = if (filtered) {
                    {
                        JButton(
                            stringResource(R.string.settings_integrations_show_all),
                            onClick = { onSelectFilter(IntegrationFilter.All) },
                            kind = JButtonKind.Secondary,
                            size = JButtonSize.Small,
                        )
                    }
                } else null,
            )
        }
    }
    sections.forEach { section ->
        item("section-${section.group.name}") {
            JSectionHeader(
                stringResource(section.group.titleRes()),
                count = section.items.size.takeIf { section.items.size > 1 },
            )
        }
        itemsIndexed(section.items, key = { _, item -> item.key }) { index, item ->
            JGroupItem(GroupPosition.of(index, section.items.size)) {
                IntegrationCatalogRow(
                    item = item,
                    selected = isIntegrationItemSelected(item, detailKey, roster),
                    logoApi = logoApi,
                    logoLoader = logoLoader,
                    onClick = item.destination?.let { dest -> { onOpenDestination(dest) } },
                )
            }
        }
    }
}

private fun LazyListScope.integrationsFooterRows(
    showExternalSourcesRow: Boolean,
    showSentRow: Boolean,
    detailKey: NavKey?,
    onOpenExternalSources: (() -> Unit)?,
    onOpenPage: (SettingsPage) -> Unit,
) {
    if (!showExternalSourcesRow && !showSentRow) return
    val footerCount = (if (showExternalSourcesRow) 1 else 0) + (if (showSentRow) 1 else 0)
    var footerIndex = 0
    if (showExternalSourcesRow) {
        val pos = GroupPosition.of(footerIndex++, footerCount)
        item("integrations-external-sources") {
            JGroupItem(pos, Modifier.padding(top = Tokens.Space.l)) {
                JRow(
                    title = stringResource(R.string.settings_ext_src_section),
                    leadingIcon = PersonaIcons.link,
                    subtitle = stringResource(R.string.settings_ext_src_subtitle),
                    onClick = onOpenExternalSources,
                )
            }
        }
    }
    if (showSentRow) {
        val pos = GroupPosition.of(footerIndex, footerCount)
        val topPad = if (showExternalSourcesRow) Modifier else Modifier.padding(top = Tokens.Space.l)
        item("integrations-sent") {
            JGroupItem(pos, topPad) {
                JRow(
                    selected = detailKey == SettingsPageRoute(SettingsPage.Sent),
                    title = stringResource(R.string.settings_sent_title),
                    leadingIcon = PersonaIcons.sentAsYou,
                    subtitle = stringResource(R.string.settings_sent_subtitle),
                    onClick = { onOpenPage(SettingsPage.Sent) },
                )
            }
        }
    }
}

private fun IntegrationGroup.titleRes(): Int = when (this) {
    IntegrationGroup.Attention -> R.string.settings_integrations_group_attention
    IntegrationGroup.InUse -> R.string.settings_integrations_group_in_use
    IntegrationGroup.Available -> R.string.settings_integrations_group_available
}

private fun LazyListScope.integrationsQuickShortcuts(
    showInboxSources: Boolean,
    inboxSourcesTitle: String,
    subscriptionCounts: Pair<Int, Int>?,
    showMarket: Boolean,
    detailKey: NavKey?,
    onOpenInboxSources: () -> Unit,
    onOpenMarket: () -> Unit,
) {
    val entries = buildList {
        if (showInboxSources) add("inbox-sources")
        if (showMarket) add("market")
    }
    if (entries.isEmpty()) return
    entries.forEachIndexed { index, kind ->
        val position = GroupPosition.of(index, entries.size)
        val topPadding = if (index == 0) Modifier.padding(top = Tokens.Space.s) else Modifier
        if (kind == "inbox-sources") {
            item("integrations-shortcut-sources") {
                val failing = subscriptionCounts?.second ?: 0
                val active = subscriptionCounts?.first ?: 0
                val subtitle = when {
                    failing > 0 -> stringResource(R.string.settings_subscriptions_counts_failing, active, failing)
                    active > 0 -> stringResource(R.string.settings_subscriptions_counts_on, active)
                    else -> stringResource(R.string.settings_inbox_sources_detail)
                }
                JGroupItem(position, topPadding) {
                    JRow(
                        title = inboxSourcesTitle,
                        subtitle = subtitle,
                        leadingIcon = PersonaIcons.inProgress,
                        trailing = if (failing > 0) {
                            {
                                JStateLabel(
                                    stringResource(R.string.settings_integrations_filter_attention),
                                    Status.NeedsYou,
                                    problem = true,
                                )
                            }
                        } else null,
                        chevron = true,
                        selected = (detailKey as? ExtensionUiRoute)?.extensionId == SUBSCRIPTIONS_UI,
                        onClick = onOpenInboxSources,
                    )
                }
            }
        } else {
            item("integrations-shortcut-market") {
                JGroupItem(position, topPadding) {
                    JRow(
                        title = stringResource(R.string.settings_ext_market),
                        subtitle = stringResource(R.string.settings_ext_market_subtitle),
                        leadingIcon = PersonaIcons.skills,
                        selected = detailKey == ExtensionMarketRoute,
                        onClick = onOpenMarket,
                    )
                }
            }
        }
    }
}

@Composable
private fun IntegrationsFilterBar(
    selected: IntegrationFilter,
    countOf: (IntegrationFilter) -> Int,
    attentionCount: Int,
    onSelect: (IntegrationFilter) -> Unit,
) {
    val scroll = rememberScrollState()
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .horizontalScroll(scroll)
            .padding(vertical = Tokens.Space.m)
            .testTag("integrations-filter-bar"),
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        JChip(
            text = stringResource(R.string.settings_integrations_filter_all),
            selected = selected == IntegrationFilter.All,
            count = countOf(IntegrationFilter.All).takeIf { it > 0 },
            onClick = { onSelect(IntegrationFilter.All) },
        )
        if (attentionCount > 0) {
            JChip(
                text = stringResource(R.string.settings_integrations_filter_attention),
                selected = selected == IntegrationFilter.Attention,
                status = Status.NeedsYou,
                count = attentionCount,
                onClick = { onSelect(IntegrationFilter.Attention) },
            )
        }
        JChip(
            text = stringResource(R.string.settings_integrations_filter_channels),
            selected = selected == IntegrationFilter.Channels,
            count = countOf(IntegrationFilter.Channels).takeIf { it > 0 },
            onClick = { onSelect(IntegrationFilter.Channels) },
        )
        JChip(
            text = stringResource(R.string.settings_integrations_filter_data),
            selected = selected == IntegrationFilter.Data,
            count = countOf(IntegrationFilter.Data).takeIf { it > 0 },
            onClick = { onSelect(IntegrationFilter.Data) },
        )
        JChip(
            text = stringResource(R.string.settings_integrations_filter_tools),
            selected = selected == IntegrationFilter.Tools,
            count = countOf(IntegrationFilter.Tools).takeIf { it > 0 },
            onClick = { onSelect(IntegrationFilter.Tools) },
        )
    }
}

@Composable
private fun IntegrationCatalogRow(
    item: IntegrationCatalogEntry,
    selected: Boolean,
    logoApi: ExtensionManagement?,
    logoLoader: coil3.ImageLoader?,
    onClick: (() -> Unit)?,
) {
    val trailing: @Composable () -> Unit = {
        JStateLabel(item.statusText, item.dotStatus, problem = item.isProblem)
    }
    when (val visual = item.visual) {
        is IntegrationVisual.Channel -> JRow(
            title = item.title,
            subtitle = item.subtitle,
            leading = { JChannelMark(visual.channel) },
            trailing = trailing,
            chevron = onClick != null,
            selected = selected,
            onClick = onClick,
        )
        is IntegrationVisual.Extension -> JRow(
            title = item.title,
            subtitle = item.subtitle,
            leading = { ExtensionLogo(visual.iconUrl, logoApi, logoLoader) },
            trailing = trailing,
            chevron = onClick != null,
            selected = selected,
            onClick = onClick,
        )
        is IntegrationVisual.Capability -> JRow(
            title = item.title,
            subtitle = item.subtitle,
            leadingIcon = visual.icon,
            trailing = trailing,
            chevron = onClick != null,
            selected = selected,
            onClick = onClick,
        )
        IntegrationVisual.Phone -> JRow(
            title = item.title,
            subtitle = item.subtitle,
            leadingIcon = PersonaIcons.thisDevice,
            trailing = trailing,
            chevron = onClick != null,
            selected = selected,
            onClick = onClick,
        )
        IntegrationVisual.Mail -> JRow(
            title = item.title,
            subtitle = item.subtitle,
            leadingIcon = PersonaIcons.mail,
            trailing = trailing,
            chevron = onClick != null,
            selected = selected,
            onClick = onClick,
        )
        IntegrationVisual.Lark -> JRow(
            title = item.title,
            subtitle = item.subtitle,
            leadingIcon = PersonaIcons.message,
            trailing = trailing,
            chevron = onClick != null,
            selected = selected,
            onClick = onClick,
        )
        IntegrationVisual.Connector -> JRow(
            title = item.title,
            subtitle = item.subtitle,
            leadingIcon = PersonaIcons.plugins,
            trailing = trailing,
            chevron = onClick != null,
            selected = selected,
            onClick = onClick,
        )
    }
}

internal fun isIntegrationItemSelected(
    item: IntegrationCatalogEntry,
    detailKey: NavKey?,
    roster: persona.core.contracts.api.ManagerRoster?,
): Boolean = when (val dest = item.destination) {
    is IntegrationDestination.Channel -> detailKey == ChannelRoute(dest.channelId)
    is IntegrationDestination.MarketExtension ->
        detailKey is ExtensionCatalogRoute && detailKey.marketId == dest.marketId && detailKey.extensionId == dest.extensionId
    is IntegrationDestination.Extension ->
        detailKey is ExtensionRoute && detailKey.extensionId == dest.extensionId &&
            roster.ownerOrDefault(detailKey.manager) == roster.ownerOrDefault(dest.manager)
    is IntegrationDestination.Connector ->
        detailKey is ConnectorRoute && detailKey.connectorId == dest.connectorId &&
            roster.ownerOrDefault(detailKey.manager) == roster.ownerOrDefault(dest.manager)
    is IntegrationDestination.Capability ->
        detailKey is CapabilityDetailRoute && detailKey.kind == dest.kind && detailKey.id == dest.id &&
            roster.ownerOrDefault(detailKey.manager) == roster.ownerOrDefault(dest.manager)
    is IntegrationDestination.Page -> detailKey == SettingsPageRoute(dest.page)
    null -> false
}
