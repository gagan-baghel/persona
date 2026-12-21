package persona.feature.settings

import android.content.res.Resources
import persona.core.contracts.api.IntegrationsScopeUnverifiedException
import persona.core.contracts.generated.IntegrationAvailability
import persona.core.contracts.generated.IntegrationCatalog
import persona.core.contracts.generated.IntegrationCatalogItem
import persona.core.contracts.generated.IntegrationCounts
import persona.core.contracts.generated.IntegrationFilterCapability
import persona.core.contracts.generated.IntegrationKind
import persona.core.contracts.generated.IntegrationReason
import persona.core.contracts.generated.IntegrationRef
import persona.core.contracts.generated.IntegrationRelationshipIssue
import persona.core.contracts.generated.IntegrationSourceAvailability
import persona.core.contracts.generated.IntegrationState
import persona.core.contracts.generated.IntegrationSubscriptionAlert
import persona.core.designsystem.failureReasonText
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.icons.PhIcon
import persona.core.navigation.SettingsPage
import java.util.Locale

internal data class IntegrationProjectionSnapshot(
    val managerId: String,
    val counts: IntegrationCounts,
    val items: List<IntegrationCatalogEntry>,
    val degradedSources: List<IntegrationSourceAvailability> = emptyList(),
) {
    val attentionCount: Int get() = items.count { it.group == IntegrationGroup.Attention }

    fun count(filter: IntegrationFilter): Int = when (filter) {
        IntegrationFilter.All -> counts.all
        IntegrationFilter.Attention -> attentionCount
        IntegrationFilter.Channels -> counts.channels
        IntegrationFilter.Data -> counts.data
        IntegrationFilter.Tools -> counts.tools
    }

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

internal fun buildIntegrationProjectionCatalog(
    res: Resources,
    catalog: IntegrationCatalog,
    managerId: String,
    defaultManagerId: String?,
): IntegrationProjectionSnapshot {
    val entries = catalog.items.map { item ->
        projectionItemEntry(res, item, defaultManagerId)
    }.sortedWith(
        compareBy<IntegrationCatalogEntry>(
            { it.group.ordinal },
            { if (it.group == IntegrationGroup.Attention) it.statusTone.severityRank else 0 },
            { it.primaryCapabilityRank },
            { it.title.lowercase(Locale.ROOT) },
            { it.key },
        ),
    )
    val degraded = catalog.availability.filter { it.availability.state != IntegrationState.Available }
    return IntegrationProjectionSnapshot(
        managerId = managerId,
        counts = catalog.counts,
        items = entries,
        degradedSources = degraded,
    )
}

internal fun projectionErrorMessage(res: Resources, error: Throwable): String = when (error) {
    is IntegrationsScopeUnverifiedException -> res.getString(R.string.settings_integ_v2_projection_scope_error)
    else -> {
        val reason = failureReasonText(error).resolve(res)
        if (reason.isNotBlank()) reason else res.getString(R.string.settings_integ_v2_projection_load_failed)
    }
}

private fun projectionItemEntry(
    res: Resources,
    item: IntegrationCatalogItem,
    defaultManagerId: String?,
): IntegrationCatalogEntry {
    val capabilities = item.capabilities.mapNotNullTo(linkedSetOf()) { cap ->
        when (cap) {
            IntegrationFilterCapability.Channels -> IntegrationCapability.Channels
            IntegrationFilterCapability.Data -> IntegrationCapability.Data
            IntegrationFilterCapability.Tools -> IntegrationCapability.Tools
            is IntegrationFilterCapability.Unknown -> null
        }
    }.ifEmpty { setOf(IntegrationCapability.Tools) }

    val (tone, group) = projectionToneAndGroup(item)
    val statusText = projectionStatusLabel(res, item.availability, tone)
    val subtitle = projectionSubtitle(res, item)
    val targetManager = item.ref.manager.raw.takeIf { defaultManagerId == null || it != defaultManagerId }
    val destination = projectionDestination(item.ref, targetManager)
    val icon = projectionIcon(item.ref)

    return IntegrationCatalogEntry(
        key = "proj:${item.ref.manager.raw}:${item.ref.kind.raw}:${item.ref.id.raw}",
        title = item.name.trim().ifBlank { item.ref.id.raw },
        subtitle = subtitle,
        statusText = statusText,
        statusTone = tone,
        group = group,
        capabilities = capabilities,
        visual = IntegrationVisual.Capability(icon),
        destination = destination,
        rawName = item.name,
    )
}

private fun projectionToneAndGroup(item: IntegrationCatalogItem): Pair<IntegrationStatusTone, IntegrationGroup> {
    val state = item.availability.state
    val reason = item.availability.reason
    val hasAlert = (item.subscriptionAlert?.count ?: 0) > 0
    val hasRelIssue = item.relationshipIssue != null
    val isHardFault = state == IntegrationState.Unavailable ||
        reason == IntegrationReason.RuntimeError ||
        reason == IntegrationReason.ReadFailed ||
        reason == IntegrationReason.Incompatible
    val isAttention = hasAlert || hasRelIssue ||
        reason == IntegrationReason.RateLimited ||
        reason == IntegrationReason.NoPermission ||
        reason == IntegrationReason.SignedOut

    return when {
        isHardFault -> IntegrationStatusTone.Error to IntegrationGroup.Attention
        isAttention -> IntegrationStatusTone.Attention to IntegrationGroup.Attention
        state == IntegrationState.Available -> IntegrationStatusTone.Active to IntegrationGroup.InUse
        state == IntegrationState.NeedsSetup ||
            state == IntegrationState.Disabled ||
            state == IntegrationState.ModuleOff ||
            state == IntegrationState.ReadOnly -> IntegrationStatusTone.Neutral to IntegrationGroup.Available
        else -> IntegrationStatusTone.Neutral to IntegrationGroup.Available
    }
}

private fun projectionStatusLabel(
    res: Resources,
    availability: IntegrationAvailability,
    tone: IntegrationStatusTone,
): String = when (availability.state) {
    IntegrationState.Available -> if (tone == IntegrationStatusTone.Attention) {
        res.getString(R.string.settings_integrations_group_attention)
    } else {
        res.getString(R.string.settings_integ_v2_state_available)
    }
    IntegrationState.ModuleOff -> res.getString(R.string.settings_integ_v2_state_module_off)
    IntegrationState.NeedsSetup -> res.getString(R.string.settings_integ_v2_state_needs_setup)
    IntegrationState.Disabled -> res.getString(R.string.settings_integ_v2_state_disabled)
    IntegrationState.ReadOnly -> res.getString(R.string.settings_integ_v2_state_read_only)
    IntegrationState.Unavailable -> res.getString(R.string.settings_integ_v2_state_unavailable)
    is IntegrationState.Unknown -> availability.state.raw.replace('_', ' ')
}

private fun projectionSubtitle(res: Resources, item: IntegrationCatalogItem): String? {
    item.subscriptionAlert?.takeIf { it.count > 0 }?.let { alert ->
        return subscriptionAlertText(res, alert)
    }
    item.relationshipIssue?.let { issue ->
        return relationshipIssueText(res, issue)
    }
    item.availability.reason?.let { reason ->
        return projectionReasonText(res, reason)
    }
    return null
}

private fun subscriptionAlertText(res: Resources, alert: IntegrationSubscriptionAlert): String {
    val detail = alert.message?.takeIf(String::isNotBlank) ?: alert.label?.takeIf(String::isNotBlank)
    return if (detail != null) {
        res.getString(R.string.settings_integ_v2_sub_alert_summary, alert.count, detail)
    } else {
        res.getString(R.string.settings_integ_v2_sub_alert_count, alert.count)
    }
}

private fun relationshipIssueText(res: Resources, issue: IntegrationRelationshipIssue): String = when (issue) {
    IntegrationRelationshipIssue.AmbiguousOwner -> res.getString(R.string.settings_integ_v2_rel_ambiguous_owner)
    IntegrationRelationshipIssue.OwnerMissing -> res.getString(R.string.settings_integ_v2_rel_owner_missing)
    IntegrationRelationshipIssue.OwnerUnavailable -> res.getString(R.string.settings_integ_v2_rel_owner_unavailable)
    IntegrationRelationshipIssue.OwnerConflict -> res.getString(R.string.settings_integ_v2_rel_owner_conflict)
    is IntegrationRelationshipIssue.Unknown -> issue.raw.replace('_', ' ')
}

private fun projectionReasonText(res: Resources, reason: IntegrationReason): String = when (reason) {
    IntegrationReason.NotConnected -> res.getString(R.string.settings_integ_v2_reason_not_connected)
    IntegrationReason.RuntimeError -> res.getString(R.string.settings_integ_v2_reason_runtime_error)
    IntegrationReason.ReadFailed -> res.getString(R.string.settings_integ_v2_reason_read_failed)
    IntegrationReason.ManagedElsewhere -> res.getString(R.string.settings_integ_v2_reason_managed_elsewhere)
    IntegrationReason.RateLimited -> res.getString(R.string.settings_integ_v2_reason_rate_limited)
    IntegrationReason.Incompatible -> res.getString(R.string.settings_integ_v2_reason_incompatible)
    IntegrationReason.NotConfigured -> res.getString(R.string.settings_integ_v2_reason_not_configured)
    IntegrationReason.SignedOut -> res.getString(R.string.settings_integ_v2_reason_signed_out)
    IntegrationReason.NoPermission -> res.getString(R.string.settings_integ_v2_reason_no_permission)
    is IntegrationReason.Unknown -> reason.raw.replace('_', ' ')
}

private fun projectionDestination(ref: IntegrationRef, targetManager: String?): IntegrationDestination? = when (ref.kind) {
    IntegrationKind.Channel -> IntegrationDestination.Channel(ref.id.raw)
    IntegrationKind.Extension -> IntegrationDestination.Extension(ref.id.raw, targetManager)
    IntegrationKind.Connector -> IntegrationDestination.Connector(ref.id.raw, targetManager)
    IntegrationKind.Service -> when (ref.id.raw) {
        "mail" -> IntegrationDestination.Page(SettingsPage.Mail)
        "feishu-bot" -> IntegrationDestination.Page(SettingsPage.FeishuBot)
        "lark" -> IntegrationDestination.Page(SettingsPage.Feishu)
        else -> null
    }
    IntegrationKind.PushSource, IntegrationKind.Subscription, is IntegrationKind.Unknown -> null
}

private fun projectionIcon(ref: IntegrationRef): PhIcon = when (ref.kind) {
    IntegrationKind.Channel -> PersonaIcons.channels
    IntegrationKind.Extension -> PersonaIcons.plugins
    IntegrationKind.Connector -> PersonaIcons.link
    IntegrationKind.Service -> when (ref.id.raw) {
        "mail" -> PersonaIcons.mail
        "feishu-bot", "lark" -> PersonaIcons.message
        else -> PersonaIcons.settings
    }
    IntegrationKind.PushSource, IntegrationKind.Subscription -> PersonaIcons.inProgress
    is IntegrationKind.Unknown -> PersonaIcons.skills
}
