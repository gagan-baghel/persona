package persona.feature.settings

import android.content.res.Resources
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import persona.core.contracts.ClientLanguage
import persona.core.contracts.api.AssistantRepository
import persona.core.contracts.api.CapabilitiesCatalogApi
import persona.core.contracts.api.ChannelManagement
import persona.core.contracts.api.ConnectorsManagement
import persona.core.contracts.api.CurrentAssistant
import persona.core.contracts.api.ExtensionAuth
import persona.core.contracts.api.ExtensionManagement
import persona.core.contracts.api.HubChannel
import persona.core.contracts.api.HubConnector
import persona.core.contracts.api.HubExtension
import persona.core.contracts.api.IntegrationsProjectionApi
import persona.core.contracts.api.LarkStatus
import persona.core.contracts.api.MailAccount
import persona.core.contracts.api.supportsCapabilitiesCatalog
import persona.core.contracts.api.supportsIntegrationsProjection
import persona.core.contracts.generated.CapabilityCatalog
import persona.core.contracts.generated.CapabilityCatalogItem
import persona.core.contracts.generated.CapabilityKind
import persona.core.contracts.generated.CapabilityModuleLifecycle
import persona.core.contracts.generated.CapabilityOrigin
import persona.core.contracts.generated.CapabilityTier
import persona.core.contracts.generated.IntegrationCatalog
import persona.core.contracts.generated.IntegrationCategoryID
import persona.core.contracts.generated.IntegrationCategoryMeta
import persona.core.contracts.generated.TaskManagerID
import persona.core.designsystem.MailAccess
import persona.core.designsystem.Status
import persona.core.designsystem.icons.PhIcon
import persona.core.navigation.SettingsPage

internal enum class IntegrationCapability(val sortRank: Int) {
    Channels(0),
    Data(1),
    Tools(2),
}

internal enum class IntegrationFilter {
    All,
    Attention,
    Channels,
    Data,
    Tools,
}

internal enum class CapabilitySourceFilter {
    All,
    Installed,
    Builtin,
    Attention,
}

internal enum class IntegrationGroup {
    Attention,
    InUse,
    Available,
}

internal enum class IntegrationStatusTone(val severityRank: Int) {
    Error(0),
    Attention(1),
    Active(2),
    Neutral(3),
}

internal sealed interface IntegrationDestination {
    data class Channel(val channelId: String) : IntegrationDestination
    data class MarketExtension(val marketId: String, val extensionId: String, val manager: String?) : IntegrationDestination
    data class Extension(val extensionId: String, val manager: String?) : IntegrationDestination
    data class Connector(val connectorId: String, val manager: String?) : IntegrationDestination
    data class Capability(val kind: String, val id: String, val manager: String) : IntegrationDestination
    data class Page(val page: SettingsPage) : IntegrationDestination
}

internal sealed interface IntegrationVisual {
    data object Phone : IntegrationVisual
    data object Mail : IntegrationVisual
    data object Lark : IntegrationVisual
    data object Connector : IntegrationVisual
    data class Channel(val channel: HubChannel) : IntegrationVisual
    data class Extension(val iconUrl: String?) : IntegrationVisual
    data class Capability(val icon: PhIcon) : IntegrationVisual
}

internal data class IntegrationCatalogEntry(
    val key: String,
    val title: String,
    val subtitle: String?,
    val statusText: String,
    val statusTone: IntegrationStatusTone,
    val group: IntegrationGroup,
    val capabilities: Set<IntegrationCapability>,
    val visual: IntegrationVisual,
    val destination: IntegrationDestination?,
    val isMarket: Boolean = false,
    val rawName: String? = null,
    val description: String? = null,
    val categoryIds: List<IntegrationCategoryID> = emptyList(),
    val tier: CapabilityTier = CapabilityTier.Featured,
    val isBuiltin: Boolean = false,
    val isInstalled: Boolean = false,
    val moduleLifecycle: CapabilityModuleLifecycle? = null,
    val capabilityOrigin: CapabilityOrigin? = null,
) {
    val primaryCapabilityRank: Int
        get() = capabilities.minOfOrNull(IntegrationCapability::sortRank) ?: IntegrationCapability.Tools.sortRank

    val dotStatus: Status
        get() = when (statusTone) {
            IntegrationStatusTone.Active -> Status.Unread
            IntegrationStatusTone.Attention -> Status.NeedsYou
            IntegrationStatusTone.Error -> Status.NeedsYou
            IntegrationStatusTone.Neutral -> Status.Offline
        }

    val isProblem: Boolean
        get() = statusTone == IntegrationStatusTone.Error || statusTone == IntegrationStatusTone.Attention

    val isAdvancedBuiltin: Boolean
        get() = tier == CapabilityTier.Advanced && isBuiltin
}

internal data class IntegrationCatalogSection(
    val group: IntegrationGroup,
    val items: List<IntegrationCatalogEntry>,
)

internal data class IntegrationCatalogSnapshot(
    val items: List<IntegrationCatalogEntry> = emptyList(),
) {
    val attentionCount: Int get() = items.count { it.group == IntegrationGroup.Attention }

    fun count(filter: IntegrationFilter): Int = filteredItems(filter).size

    fun filteredItems(filter: IntegrationFilter): List<IntegrationCatalogEntry> = when (filter) {
        IntegrationFilter.All -> items
        IntegrationFilter.Attention -> items.filter { it.group == IntegrationGroup.Attention }
        IntegrationFilter.Channels -> items.filter { IntegrationCapability.Channels in it.capabilities }
        IntegrationFilter.Data -> items.filter { IntegrationCapability.Data in it.capabilities }
        IntegrationFilter.Tools -> items.filter { IntegrationCapability.Tools in it.capabilities }
    }

    fun sections(filter: IntegrationFilter): List<IntegrationCatalogSection> {
        val visible = filteredItems(filter)
        return listOf(IntegrationGroup.Attention, IntegrationGroup.InUse, IntegrationGroup.Available).mapNotNull { group ->
            val groupItems = visible.filter { it.group == group }
            if (groupItems.isEmpty()) null else IntegrationCatalogSection(group, groupItems)
        }
    }
}

internal data class CapabilityCatalogPartition(
    val primarySections: List<IntegrationCatalogSection>,
    val advancedBuiltin: List<IntegrationCatalogEntry>,
) {
    val isEmpty: Boolean get() = primarySections.isEmpty() && advancedBuiltin.isEmpty()
}

internal data class ServerCapabilityCatalogSnapshot(
    val managerId: String,
    val categories: List<IntegrationCategoryMeta> = emptyList(),
    val items: List<IntegrationCatalogEntry> = emptyList(),
    val total: Int = items.size,
) {
    /** Only non-empty server categories are shown as filter chips. */
    val visibleCategories: List<IntegrationCategoryMeta>
        get() = categories.filter { it.count > 0 }

    private val categoryLabelMap: Map<IntegrationCategoryID, String> by lazy {
        categories.associate { it.id to it.label }
    }

    val attentionCount: Int get() = items.count { it.group == IntegrationGroup.Attention }

    fun sourceCount(filter: CapabilitySourceFilter): Int = when (filter) {
        CapabilitySourceFilter.All -> items.size
        CapabilitySourceFilter.Installed -> items.count { it.isInstalled }
        CapabilitySourceFilter.Builtin -> items.count { it.isBuiltin }
        CapabilitySourceFilter.Attention -> attentionCount
    }

    fun filteredItems(
        source: CapabilitySourceFilter,
        categoryId: IntegrationCategoryID?,
        query: String,
    ): List<IntegrationCatalogEntry> = items.filter { item ->
        val matchesSource = when (source) {
            CapabilitySourceFilter.All -> true
            CapabilitySourceFilter.Installed -> item.isInstalled
            CapabilitySourceFilter.Builtin -> item.isBuiltin
            CapabilitySourceFilter.Attention -> item.group == IntegrationGroup.Attention
        }
        val matchesCategory = categoryId == null || categoryId in item.categoryIds
        val matchesQuery = query.isBlank() || matchesCapabilitySearch(item, query)
        matchesSource && matchesCategory && matchesQuery
    }

    fun partition(
        source: CapabilitySourceFilter,
        categoryId: IntegrationCategoryID?,
        query: String,
    ): CapabilityCatalogPartition {
        val filtered = filteredItems(source, categoryId, query)
        val collapseAdvanced = source == CapabilitySourceFilter.All && categoryId == null && query.isBlank()
        val primary = mutableListOf<IntegrationCatalogEntry>()
        val advanced = mutableListOf<IntegrationCatalogEntry>()
        for (item in filtered) {
            // Keep items needing attention visible inline; fold calm advanced built-ins at the bottom in default All view.
            if (collapseAdvanced && item.isAdvancedBuiltin && item.group != IntegrationGroup.Attention) {
                advanced += item
            } else {
                primary += item
            }
        }
        val sections = listOf(IntegrationGroup.Attention, IntegrationGroup.InUse, IntegrationGroup.Available).mapNotNull { group ->
            val groupItems = primary.filter { it.group == group }
            if (groupItems.isEmpty()) null else IntegrationCatalogSection(group, groupItems)
        }
        return CapabilityCatalogPartition(primarySections = sections, advancedBuiltin = advanced)
    }

    private fun matchesCapabilitySearch(item: IntegrationCatalogEntry, query: String): Boolean {
        val categoryText = item.categoryIds.flatMap { id ->
            listOfNotNull(id.raw, categoryLabelMap[id])
        }.joinToString(" ")
        val aliases = listOfNotNull(
            item.rawName,
            item.description,
            item.moduleLifecycle?.moduleId?.raw,
            categoryText,
        ).joinToString(" ")
        return settingsSearchMatches(query, item.title, item.subtitle, aliases)
    }
}

private fun legacyCapabilitiesFromOpenCategories(categories: List<IntegrationCategoryID>): Set<IntegrationCapability> {
    val out = linkedSetOf<IntegrationCapability>()
    for (cat in categories) {
        when (cat.raw) {
            "channels", "voice_media" -> out += IntegrationCapability.Channels
            "data" -> out += IntegrationCapability.Data
            else -> out += IntegrationCapability.Tools
        }
    }
    if (out.isEmpty()) out += IntegrationCapability.Tools
    return out
}

internal fun buildServerCapabilityCatalog(
    res: Resources,
    catalog: CapabilityCatalog,
    managerId: String,
    includePhone: Boolean = true,
    phonePermissionsOn: Int = 0,
): ServerCapabilityCatalogSnapshot {
    val categoryIcons = catalog.categories.associate { it.id to it.icon }
    val entries = mutableListOf<IntegrationCatalogEntry>()

    // Keep Android's local device settings entry associated under devices_infra without conflating with
    // connector:iphone or granting device consent on the device's behalf.
    if (includePhone) {
        val active = phonePermissionsOn > 0
        entries += IntegrationCatalogEntry(
            key = "builtin:phone",
            title = res.getString(R.string.settings_diag_phone),
            subtitle = res.getString(R.string.settings_row_phone_subtitle),
            statusText = ConnectorText.device(res, phonePermissionsOn),
            statusTone = if (active) IntegrationStatusTone.Active else IntegrationStatusTone.Neutral,
            group = if (active) IntegrationGroup.InUse else IntegrationGroup.Available,
            capabilities = setOf(IntegrationCapability.Data),
            visual = IntegrationVisual.Phone,
            destination = IntegrationDestination.Page(SettingsPage.PhoneData),
            description = res.getString(R.string.settings_row_phone_subtitle),
            categoryIds = listOf(IntegrationCategoryID("devices_infra")),
            tier = CapabilityTier.Featured,
            isBuiltin = true,
            isInstalled = false,
            capabilityOrigin = CapabilityOrigin.BuiltinService,
        )
    }

    catalog.items.forEach { item ->
        entries += capabilityCatalogEntry(res, item, managerId, categoryIcons)
    }

    val sorted = entries.sortedWith(
        compareBy<IntegrationCatalogEntry>(
            { it.group.ordinal },
            { if (it.group == IntegrationGroup.Attention) it.statusTone.severityRank else 0 },
            { it.primaryCapabilityRank },
            { it.title.lowercase(java.util.Locale.ROOT) },
            { it.key },
        ),
    )

    return ServerCapabilityCatalogSnapshot(
        managerId = managerId,
        categories = catalog.categories,
        items = sorted,
        total = catalog.total,
    )
}

private fun capabilityCatalogEntry(
    res: Resources,
    item: CapabilityCatalogItem,
    managerId: String,
    categoryIcons: Map<IntegrationCategoryID, String?>,
): IntegrationCatalogEntry {
    val lifecycle = item.moduleLifecycle
    val isBuiltin = isBuiltinCapabilityOrigin(item.origin, item.ref, lifecycle)
    val isInstalled = isInstalledCapabilityOrigin(item.origin)
    val moduleId = lifecycle?.moduleId?.raw ?: item.ref.id.raw.takeIf { item.ref.kind == CapabilityKind.BuiltinModule }
    val localized = if (isBuiltin) builtinModuleCopy(res, moduleId) else null
    val title = localized?.title ?: item.name.trim().ifBlank { item.ref.id.raw }
    val description = localized?.description ?: item.description?.takeIf(String::isNotBlank)
    val status = capabilityStatusDisplay(res, item.availability, item.ref, lifecycle, item.relationshipIssue)
    val lifecycleNote = when {
        lifecycle?.compiled == true && lifecycle.restartRequired ->
            res.getString(R.string.settings_cap_module_restart_pending_hint)
        !lifecycle?.reason?.raw.isNullOrBlank() -> lifecycle?.reason?.raw
        item.relationshipIssue != null -> capabilityRelationshipIssueText(res, item.relationshipIssue!!)
        else -> null
    }
    val subtitle = lifecycleNote
        ?: description
        ?: if (isPersonaAppCapability(item.ref)) res.getString(R.string.settings_cap_persona_auto_subtitle) else null
    val primaryCatIcon = item.categories.firstOrNull()?.let { categoryIcons[it] }
    val icon = capabilityItemIcon(item.ref, moduleId, primaryCatIcon)
    return IntegrationCatalogEntry(
        key = "cap:${item.ref.manager.raw}:${item.ref.kind.raw}:${item.ref.id.raw}",
        title = title,
        subtitle = subtitle,
        statusText = status.text,
        statusTone = status.tone,
        group = status.group,
        capabilities = legacyCapabilitiesFromOpenCategories(item.categories),
        visual = IntegrationVisual.Capability(icon),
        destination = IntegrationDestination.Capability(item.ref.kind.raw, item.ref.id.raw, managerId),
        rawName = item.name,
        description = description,
        categoryIds = item.categories,
        tier = item.tier,
        isBuiltin = isBuiltin,
        isInstalled = isInstalled,
        moduleLifecycle = lifecycle,
        capabilityOrigin = item.origin,
    )
}

internal data class IntegrationCatalogInput(
    val channels: List<HubChannel> = emptyList(),
    val extensions: List<HubExtension> = emptyList(),
    val connectors: List<HubConnector> = emptyList(),
    val mailAccounts: List<MailAccount>? = null,
    val larkStatus: LarkStatus? = null,
    val mailAccess: MailAccess = MailAccess.Live,
    val larkChats: Boolean = false,
    val phonePermissionsOn: Int = 0,
    val assistant: CurrentAssistant = CurrentAssistant(),
    val owner: String? = null,
    val includePhone: Boolean = true,
)

private val CHANNEL_POINTS = setOf("channel", "channels", "voice")
private val DATA_POINTS = setOf("connectors", "connector", "messaging", "inbox", "knowledge", "sources", "sync")

internal fun classifyExtensionCapabilities(
    extension: HubExtension,
    matchedChannels: List<HubChannel> = emptyList(),
    matchedConnectors: List<HubConnector> = emptyList(),
): Set<IntegrationCapability> {
    val caps = linkedSetOf<IntegrationCapability>()
    val points = extension.contributes.orEmpty()
        .filterValues { it.isNotEmpty() }
        .keys
        .ifEmpty { setOfNotNull(extension.kind.takeIf(String::isNotBlank)) }

    if (matchedChannels.isNotEmpty() || points.any { it in CHANNEL_POINTS }) {
        caps += IntegrationCapability.Channels
    }
    if (matchedConnectors.isNotEmpty() || points.any { it in DATA_POINTS }) {
        caps += IntegrationCapability.Data
    }
    if (points.any { it !in CHANNEL_POINTS && it !in DATA_POINTS } || caps.isEmpty()) {
        caps += IntegrationCapability.Tools
    }
    return caps
}

private fun worstTone(vararg tones: IntegrationStatusTone): IntegrationStatusTone =
    tones.minByOrNull(IntegrationStatusTone::severityRank) ?: IntegrationStatusTone.Neutral

private fun channelToneAndGroup(channel: HubChannel): Pair<IntegrationStatusTone, IntegrationGroup> = when {
    channel.source == "market" || channel.state == "not_installed" ->
        IntegrationStatusTone.Neutral to IntegrationGroup.Available
    channel.state == "error" ->
        IntegrationStatusTone.Error to IntegrationGroup.Attention
    channel.kind == "app" ->
        IntegrationStatusTone.Active to IntegrationGroup.Available
    channel.state == "connected" ->
        IntegrationStatusTone.Active to IntegrationGroup.InUse
    else ->
        IntegrationStatusTone.Neutral to IntegrationGroup.Available
}

private fun connectorToneAndGroup(connector: HubConnector): Pair<IntegrationStatusTone, IntegrationGroup> = when (connector.status) {
    "error" -> IntegrationStatusTone.Error to IntegrationGroup.Attention
    "no_permission", "rate_limited" -> IntegrationStatusTone.Attention to IntegrationGroup.Attention
    "not_signed_in" ->
        if (connector.enabled == true) IntegrationStatusTone.Attention to IntegrationGroup.Attention
        else IntegrationStatusTone.Neutral to IntegrationGroup.Available
    "ok", "starting" -> IntegrationStatusTone.Active to IntegrationGroup.InUse
    else -> IntegrationStatusTone.Neutral to IntegrationGroup.Available
}

private fun extensionToneAndGroup(extension: HubExtension): Pair<IntegrationStatusTone, IntegrationGroup> {
    val disabledOrUnconfigured = extension.enabled == false || extension.status == "disabled" || extension.status == "needs_setup"
    val nodeAbnormal = (extension.nodeStatus?.abnormal ?: 0) > 0
    return when {
        extension.status == "error" || extension.status == "incompatible" ||
            extension.auth?.state == ExtensionAuth.Error || nodeAbnormal ->
            IntegrationStatusTone.Error to IntegrationGroup.Attention
        extension.upgrade?.state == "needs_permission" ->
            IntegrationStatusTone.Attention to IntegrationGroup.Attention
        !disabledOrUnconfigured && extension.auth?.state in setOf(ExtensionAuth.Expired, ExtensionAuth.SignedOut) ->
            IntegrationStatusTone.Attention to IntegrationGroup.Attention
        !disabledOrUnconfigured && extension.status in setOf("running", "starting", "stopped") ->
            if (extension.source == "builtin") IntegrationStatusTone.Active to IntegrationGroup.Available
            else IntegrationStatusTone.Active to IntegrationGroup.InUse
        else -> IntegrationStatusTone.Neutral to IntegrationGroup.Available
    }
}

private fun extensionStatusLabel(res: Resources, extension: HubExtension, tone: IntegrationStatusTone): String = when {
    extension.upgrade?.state == "needs_permission" && tone == IntegrationStatusTone.Attention ->
        res.getString(R.string.settings_integrations_status_needs_permission)
    extension.auth?.state == ExtensionAuth.SignedOut && tone == IntegrationStatusTone.Attention ->
        res.getString(R.string.settings_src_state_signed_out)
    extension.auth?.state == ExtensionAuth.Expired && tone == IntegrationStatusTone.Attention ->
        res.getString(R.string.settings_src_state_signed_out)
    else -> ExtensionText.state(res, extension)
}

internal fun connectorMatchesExtension(connector: HubConnector, extension: HubExtension): Boolean {
    // The hub names the hosting extension when it knows it (#24954); an extension's connector may have another id.
    connector.extensionId?.trim()?.takeIf { it.isNotEmpty() }?.let { return it == extension.id }
    if (connector.id == extension.id) return true
    val contributed = extension.contributes?.get("connectors").orEmpty() + extension.contributes?.get("connector").orEmpty()
    return connector.id in contributed
}

internal fun buildIntegrationCatalog(res: Resources, input: IntegrationCatalogInput): IntegrationCatalogSnapshot {
    val ownedExtensions = input.extensions.filter { input.assistant.owns(it.manager) }
    val ownedConnectors = input.connectors.filter { it.id != "mail" && it.id != "lark" && input.assistant.owns(it.manager) }
    val roster = input.assistant.roster
    val items = mutableListOf<IntegrationCatalogEntry>()

    val claimedChannelIds = hashSetOf<String>()
    val claimedConnectorIds = hashSetOf<String>()

    if (input.includePhone) {
        val active = input.phonePermissionsOn > 0
        items += IntegrationCatalogEntry(
            key = "builtin:phone",
            title = res.getString(R.string.settings_diag_phone),
            subtitle = res.getString(R.string.settings_row_phone_subtitle),
            statusText = ConnectorText.device(res, input.phonePermissionsOn),
            statusTone = if (active) IntegrationStatusTone.Active else IntegrationStatusTone.Neutral,
            group = if (active) IntegrationGroup.InUse else IntegrationGroup.Available,
            capabilities = setOf(IntegrationCapability.Data),
            visual = IntegrationVisual.Phone,
            destination = IntegrationDestination.Page(SettingsPage.PhoneData),
        )
    }

    if (input.mailAccess == MailAccess.Live) {
        val accounts = input.mailAccounts
        val hasError = accounts?.any { it.isError } == true
        val hasAccounts = !accounts.isNullOrEmpty()
        val tone = when {
            hasError -> IntegrationStatusTone.Error
            hasAccounts -> IntegrationStatusTone.Active
            else -> IntegrationStatusTone.Neutral
        }
        val group = when {
            hasError -> IntegrationGroup.Attention
            hasAccounts -> IntegrationGroup.InUse
            else -> IntegrationGroup.Available
        }
        items += IntegrationCatalogEntry(
            key = "builtin:mail",
            title = res.getString(R.string.settings_row_mail),
            subtitle = res.getString(R.string.settings_row_mail_subtitle),
            statusText = ConnectorText.mail(res, accounts).ifBlank { res.getString(R.string.settings_integrations_status_available) },
            statusTone = tone,
            group = group,
            capabilities = setOf(IntegrationCapability.Data),
            visual = IntegrationVisual.Mail,
            destination = IntegrationDestination.Page(SettingsPage.Mail),
        )
    }

    if (input.larkChats) {
        val lark = input.larkStatus
        val hasError = lark?.configured == true && !lark.connected
        val connected = lark?.connected == true
        val tone = when {
            hasError -> IntegrationStatusTone.Error
            connected -> IntegrationStatusTone.Active
            else -> IntegrationStatusTone.Neutral
        }
        val group = when {
            hasError -> IntegrationGroup.Attention
            connected -> IntegrationGroup.InUse
            else -> IntegrationGroup.Available
        }
        items += IntegrationCatalogEntry(
            key = "builtin:lark",
            title = res.getString(R.string.settings_row_lark),
            subtitle = lark?.error?.takeIf { hasError && it.isNotBlank() } ?: res.getString(R.string.settings_row_lark_subtitle),
            statusText = ConnectorText.lark(res, lark).ifBlank { res.getString(R.string.settings_integrations_status_available) },
            statusTone = tone,
            group = group,
            capabilities = setOf(IntegrationCapability.Data),
            visual = IntegrationVisual.Lark,
            destination = IntegrationDestination.Page(SettingsPage.Feishu),
        )
    }

    val repeatedExt = ownedExtensions.groupingBy { it.manager.orEmpty() to it.id }.eachCount().filterValues { it > 1 }.keys
    ownedExtensions.forEachIndexed { index, ext ->
        val matchedChannels = input.channels.filter { ch ->
            ch.source != "market" && ch.extension == ext.id
        }
        val matchedConnectors = ownedConnectors.filter { conn ->
            connectorMatchesExtension(conn, ext)
        }
        matchedChannels.forEach { claimedChannelIds += it.id }
        matchedConnectors.forEach { claimedConnectorIds += it.id }

        val capabilities = classifyExtensionCapabilities(ext, matchedChannels, matchedConnectors)
        val (extTone, extGroup) = extensionToneAndGroup(ext)
        val channelStates = matchedChannels.map(::channelToneAndGroup)
        val connectorStates = matchedConnectors.map(::connectorToneAndGroup)

        val combinedTone = worstTone(
            extTone,
            *(channelStates.map { it.first } + connectorStates.map { it.first }).toTypedArray(),
        )
        val combinedGroup = when {
            combinedTone == IntegrationStatusTone.Error || combinedTone == IntegrationStatusTone.Attention ->
                IntegrationGroup.Attention
            extGroup == IntegrationGroup.InUse ||
                channelStates.any { it.second == IntegrationGroup.InUse } ||
                connectorStates.any { it.second == IntegrationGroup.InUse } ->
                IntegrationGroup.InUse
            else -> IntegrationGroup.Available
        }

        val primaryChannel = matchedChannels.firstOrNull()
        val primaryConnector = matchedConnectors.firstOrNull()
        val channelOnly = primaryChannel != null && matchedChannels.size == 1 &&
            matchedConnectors.isEmpty() && capabilities == setOf(IntegrationCapability.Channels)

        val statusText = when {
            primaryChannel != null && channelToneAndGroup(primaryChannel).first == combinedTone &&
                (combinedTone == IntegrationStatusTone.Error || channelOnly) ->
                ChannelText.state(res, primaryChannel)
            primaryConnector != null && connectorToneAndGroup(primaryConnector).first == combinedTone &&
                combinedTone in setOf(IntegrationStatusTone.Error, IntegrationStatusTone.Attention) ->
                ConnectorText.state(res, primaryConnector)
            else -> extensionStatusLabel(res, ext, combinedTone)
        }
        val subtitle = primaryChannel?.error?.takeIf { primaryChannel.state == "error" && it.isNotBlank() }
            ?: primaryConnector?.error?.takeIf { primaryConnector.status == "error" && it.isNotBlank() }
            ?: ext.error?.takeIf { ext.status == "error" && it.isNotBlank() }
            ?: primaryChannel?.let(ChannelText::subtitle)?.takeIf { channelOnly }
            ?: ExtensionText.listLine(res, ext).takeIf { it.isNotBlank() }
            ?: ext.description?.takeIf { it.isNotBlank() }

        val resolvedOwner = ext.manager?.takeIf(String::isNotBlank) ?: input.owner?.takeIf(String::isNotBlank)
        val targetManager = resolvedOwner?.takeIf { it != roster?.defaultManagerId }
        val destination = if (channelOnly) {
            IntegrationDestination.Channel(primaryChannel!!.id)
        } else {
            IntegrationDestination.Extension(ext.id, targetManager)
        }
        val visual = if (channelOnly) {
            IntegrationVisual.Channel(primaryChannel!!)
        } else {
            IntegrationVisual.Extension(ext.iconUrl)
        }
        val duplicateSuffix = if ((ext.manager.orEmpty() to ext.id) in repeatedExt) "-$index" else ""
        items += IntegrationCatalogEntry(
            key = "ext:${ext.manager.orEmpty()}:${ext.id}$duplicateSuffix",
            title = ext.name.ifBlank { primaryChannel?.label ?: ext.id },
            subtitle = subtitle,
            statusText = statusText,
            statusTone = combinedTone,
            group = combinedGroup,
            capabilities = capabilities,
            visual = visual,
            destination = destination,
        )
    }

    input.channels.filter { it.id !in claimedChannelIds }.forEach { ch ->
        val market = ch.source == "market"
        val (tone, group) = channelToneAndGroup(ch)
        val destination = if (!market) {
            IntegrationDestination.Channel(ch.id)
        } else {
            val marketId = ch.market?.takeIf(String::isNotBlank)
            val extId = ch.extension?.takeIf(String::isNotBlank)
            if (marketId != null && extId != null) {
                IntegrationDestination.MarketExtension(marketId, extId, input.owner)
            } else null
        }
        items += IntegrationCatalogEntry(
            key = "channel:${ch.source}:${ch.id}",
            title = ch.label,
            subtitle = ChannelText.subtitle(ch),
            statusText = ChannelText.state(res, ch),
            statusTone = tone,
            group = group,
            capabilities = setOf(IntegrationCapability.Channels),
            visual = IntegrationVisual.Channel(ch),
            destination = destination,
            isMarket = market,
        )
    }

    ownedConnectors.filter { it.id !in claimedConnectorIds }.forEach { conn ->
        val (tone, group) = connectorToneAndGroup(conn)
        val subtitle = conn.error?.takeIf { conn.status == "error" && it.isNotBlank() }
            ?: listOfNotNull(conn.account, conn.via).joinToString(" · ").ifEmpty { ConnectorText.state(res, conn) }
        val connOwner = conn.manager?.takeIf(String::isNotBlank) ?: input.owner?.takeIf(String::isNotBlank)
        items += IntegrationCatalogEntry(
            key = "connector:${conn.manager.orEmpty()}:${conn.id}",
            title = connectorTitle(conn, ownedConnectors, roster),
            subtitle = subtitle,
            statusText = ConnectorText.summary(res, conn).ifBlank { ConnectorText.state(res, conn) },
            statusTone = tone,
            group = group,
            capabilities = setOf(IntegrationCapability.Data),
            visual = IntegrationVisual.Connector,
            destination = IntegrationDestination.Connector(conn.id, connOwner?.takeIf { it != roster?.defaultManagerId }),
        )
    }

    val sorted = items.sortedWith(
        compareBy<IntegrationCatalogEntry>(
            { it.group.ordinal },
            { if (it.group == IntegrationGroup.Attention) it.statusTone.severityRank else 0 },
            { if (it.group == IntegrationGroup.Available && it.isMarket) 1 else 0 },
            { it.primaryCapabilityRank },
            { it.title.lowercase(java.util.Locale.ROOT) },
            { it.key },
        ),
    )
    return IntegrationCatalogSnapshot(sorted)
}

internal data class IntegrationsUiState(
    val loading: Boolean = false,
    val loadedOnce: Boolean = false,
    val usesServerCapabilities: Boolean = false,
    val serverCatalog: CapabilityCatalog? = null,
    val serverCatalogManager: String? = null,
    val serverCatalogError: Throwable? = null,
    val usesIntegrationsProjection: Boolean = false,
    val projectionCatalog: IntegrationCatalog? = null,
    val projectionManager: String? = null,
    val projectionError: Throwable? = null,
    val channels: List<HubChannel> = emptyList(),
    val extensions: List<HubExtension> = emptyList(),
    val marketsAvailable: Boolean = false,
    val connectors: List<HubConnector> = emptyList(),
    val mailAccounts: List<MailAccount>? = null,
    val larkStatus: LarkStatus? = null,
    val partialError: Boolean = false,
)

internal class IntegrationsListModel(
    private val channelsApi: ChannelManagement?,
    private val extensionsApi: ExtensionManagement?,
    private val connectorsApi: ConnectorsManagement?,
    private val assistantRepo: AssistantRepository?,
    private val capabilitiesApi: CapabilitiesCatalogApi? = null,
    private val projectionApi: IntegrationsProjectionApi? = null,
) {
    private val mutable = MutableStateFlow(IntegrationsUiState())
    val state = mutable.asStateFlow()

    suspend fun load(
        channelsAvailable: Boolean,
        extensionsAvailable: Boolean,
        mailAccess: MailAccess,
        larkChats: Boolean,
        refreshAssistant: Boolean = false,
        assistant: CurrentAssistant = CurrentAssistant(),
        lang: String = ClientLanguage.tag,
    ) {
        val useServer = capabilitiesApi != null && assistant.manager.supportsCapabilitiesCatalog()
        if (useServer) {
            loadServerCapabilities(
                managerId = assistant.id,
                lang = lang,
                extensionsAvailable = extensionsAvailable,
                refreshAssistant = refreshAssistant,
            )
            return
        }
        val useProjection = projectionApi != null && assistant.manager.supportsIntegrationsProjection()
        if (useProjection) {
            loadIntegrationsProjection(
                managerId = assistant.id,
                extensionsAvailable = extensionsAvailable,
                refreshAssistant = refreshAssistant,
            )
            return
        }
        loadLegacyCatalog(
            channelsAvailable = channelsAvailable,
            extensionsAvailable = extensionsAvailable,
            mailAccess = mailAccess,
            larkChats = larkChats,
            refreshAssistant = refreshAssistant,
        )
    }

    private suspend fun loadIntegrationsProjection(
        managerId: String,
        extensionsAvailable: Boolean,
        refreshAssistant: Boolean,
    ) {
        val api = projectionApi ?: return
        mutable.update { prev ->
            val sameManager = prev.projectionManager == managerId && prev.usesIntegrationsProjection
            prev.copy(
                loading = true,
                usesServerCapabilities = false,
                serverCatalog = null,
                serverCatalogManager = null,
                serverCatalogError = null,
                usesIntegrationsProjection = true,
                projectionCatalog = if (sameManager) prev.projectionCatalog else null,
                projectionManager = managerId,
                projectionError = null,
                partialError = false,
            )
        }
        try {
            coroutineScope {
                val assistantJob = if (refreshAssistant && assistantRepo != null) {
                    async { runCatching { assistantRepo.refresh() } }
                } else null
                val marketsJob = if (extensionsApi != null && extensionsAvailable) {
                    async {
                        try { extensionsApi.listing().markets }
                        catch (e: CancellationException) { throw e }
                        catch (_: Exception) { null }
                    }
                } else null
                val projectionResult = runCatching {
                    api.catalog(TaskManagerID(managerId))
                }
                assistantJob?.await()
                val markets = marketsJob?.await()
                projectionResult.fold(
                    onSuccess = { catalog ->
                        mutable.update { prev ->
                            prev.copy(
                                loading = false,
                                loadedOnce = true,
                                usesServerCapabilities = false,
                                usesIntegrationsProjection = true,
                                projectionCatalog = catalog,
                                projectionManager = managerId,
                                projectionError = null,
                                marketsAvailable = markets ?: if (extensionsAvailable) prev.marketsAvailable else false,
                                partialError = false,
                            )
                        }
                    },
                    onFailure = { error ->
                        if (error is CancellationException) throw error
                        // Never silently fall back across managers or to legacy assembly on projection errors.
                        mutable.update { prev ->
                            prev.copy(
                                loading = false,
                                loadedOnce = true,
                                usesServerCapabilities = false,
                                usesIntegrationsProjection = true,
                                projectionCatalog = null,
                                projectionManager = managerId,
                                projectionError = error,
                                marketsAvailable = markets ?: if (extensionsAvailable) prev.marketsAvailable else false,
                                partialError = false,
                            )
                        }
                    },
                )
            }
        } catch (e: CancellationException) {
            mutable.update { it.copy(loading = false) }
            throw e
        }
    }

    private suspend fun loadServerCapabilities(
        managerId: String,
        lang: String,
        extensionsAvailable: Boolean,
        refreshAssistant: Boolean,
    ) {
        val api = capabilitiesApi ?: return
        mutable.update { prev ->
            val sameManager = prev.serverCatalogManager == managerId && prev.usesServerCapabilities
            prev.copy(
                loading = true,
                usesServerCapabilities = true,
                serverCatalog = if (sameManager) prev.serverCatalog else null,
                serverCatalogManager = managerId,
                serverCatalogError = null,
                usesIntegrationsProjection = false,
                projectionCatalog = null,
                projectionManager = null,
                projectionError = null,
                partialError = false,
            )
        }
        try {
            coroutineScope {
                val assistantJob = if (refreshAssistant && assistantRepo != null) {
                    async { runCatching { assistantRepo.refresh() } }
                } else null
                val marketsJob = if (extensionsApi != null && extensionsAvailable) {
                    async {
                        try { extensionsApi.listing().markets }
                        catch (e: CancellationException) { throw e }
                        catch (_: Exception) { null }
                    }
                } else null
                val catalogResult = runCatching {
                    api.catalog(TaskManagerID(managerId), lang)
                }
                assistantJob?.await()
                val markets = marketsJob?.await()
                catalogResult.fold(
                    onSuccess = { catalog ->
                        mutable.update { prev ->
                            prev.copy(
                                loading = false,
                                loadedOnce = true,
                                usesServerCapabilities = true,
                                serverCatalog = catalog,
                                serverCatalogManager = managerId,
                                serverCatalogError = null,
                                marketsAvailable = markets ?: if (extensionsAvailable) prev.marketsAvailable else false,
                                partialError = false,
                            )
                        }
                    },
                    onFailure = { error ->
                        if (error is CancellationException) throw error
                        // Never fall back to legacy assembly or another manager on 403/404/503/scope errors.
                        mutable.update { prev ->
                            prev.copy(
                                loading = false,
                                loadedOnce = true,
                                usesServerCapabilities = true,
                                serverCatalog = null,
                                serverCatalogManager = managerId,
                                serverCatalogError = error,
                                marketsAvailable = markets ?: if (extensionsAvailable) prev.marketsAvailable else false,
                                partialError = false,
                            )
                        }
                    },
                )
            }
        } catch (e: CancellationException) {
            mutable.update { it.copy(loading = false) }
            throw e
        }
    }

    private suspend fun loadLegacyCatalog(
        channelsAvailable: Boolean,
        extensionsAvailable: Boolean,
        mailAccess: MailAccess,
        larkChats: Boolean,
        refreshAssistant: Boolean,
    ) {
        mutable.update {
            it.copy(
                loading = true,
                usesServerCapabilities = false,
                serverCatalog = null,
                serverCatalogManager = null,
                serverCatalogError = null,
                usesIntegrationsProjection = false,
                projectionCatalog = null,
                projectionManager = null,
                projectionError = null,
                partialError = false,
            )
        }
        var hadError = false
        try {
            coroutineScope {
                val assistantJob = if (refreshAssistant && assistantRepo != null) {
                    async { runCatching { assistantRepo.refresh() } }
                } else null
                val channelsJob = if (channelsApi != null && channelsAvailable) {
                    async {
                        try { channelsApi.channels() }
                        catch (e: CancellationException) { throw e }
                        catch (_: Exception) { hadError = true; null }
                    }
                } else null
                val extensionsJob = if (extensionsApi != null && extensionsAvailable) {
                    async {
                        try { extensionsApi.listing() }
                        catch (e: CancellationException) { throw e }
                        catch (_: Exception) { hadError = true; null }
                    }
                } else null
                val connectorsJob = if (connectorsApi != null) {
                    async {
                        try { connectorsApi.connectors(all = true) }
                        catch (e: CancellationException) { throw e }
                        catch (_: Exception) { hadError = true; null }
                    }
                } else null
                val mailJob = if (connectorsApi != null && mailAccess == MailAccess.Live) {
                    async {
                        try { connectorsApi.mailAccounts() }
                        catch (e: CancellationException) { throw e }
                        catch (_: Exception) { hadError = true; null }
                    }
                } else null
                val larkJob = if (connectorsApi != null && larkChats) {
                    async {
                        try { connectorsApi.larkStatus() }
                        catch (e: CancellationException) { throw e }
                        catch (_: Exception) { hadError = true; null }
                    }
                } else null

                assistantJob?.await()
                val channels = channelsJob?.await()
                val listing = extensionsJob?.await()
                val connectors = connectorsJob?.await()
                val mail = mailJob?.await()
                val lark = larkJob?.await()

                mutable.update { prev ->
                    prev.copy(
                        loading = false,
                        loadedOnce = true,
                        usesServerCapabilities = false,
                        serverCatalog = null,
                        serverCatalogManager = null,
                        serverCatalogError = null,
                        channels = channels ?: if (channelsAvailable) prev.channels else emptyList(),
                        extensions = listing?.extensions ?: if (extensionsAvailable) prev.extensions else emptyList(),
                        marketsAvailable = listing?.markets ?: if (extensionsAvailable) prev.marketsAvailable else false,
                        connectors = connectors ?: prev.connectors,
                        mailAccounts = mail ?: if (mailAccess == MailAccess.Live) prev.mailAccounts else null,
                        larkStatus = lark ?: if (larkChats) prev.larkStatus else null,
                        partialError = hadError,
                    )
                }
            }
        } catch (e: CancellationException) {
            mutable.update { it.copy(loading = false) }
            throw e
        }
    }
}
