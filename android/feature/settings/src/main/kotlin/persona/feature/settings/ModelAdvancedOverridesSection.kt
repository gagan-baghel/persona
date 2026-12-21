package persona.feature.settings

import android.content.res.Resources
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import persona.core.contracts.api.ModelCatalog
import persona.core.contracts.api.ModelProvider
import persona.core.contracts.api.ModelPurpose
import persona.core.contracts.generated.ModelInheritanceRoot
import persona.core.contracts.generated.ModelOverrideScope
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JCard
import persona.core.designsystem.JDivider
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JIcon
import persona.core.designsystem.JNotice
import persona.core.designsystem.JRow
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.JTag
import persona.core.designsystem.JTextButton
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.Tone
import persona.core.designsystem.UiText
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.rowPadding
import persona.core.designsystem.tone

/**
 * Unified three-default Everyday models card with the Main chat shortcut under Persona chat default
 * and Collaboration roles dispatch chip on Coding and execution Agent default.
 */
@OptIn(ExperimentalLayoutApi::class)
internal fun LazyListScope.everydayInheritanceSection(
    res: Resources,
    catalog: ModelCatalog,
    rolesOwnDispatch: Boolean,
    defaultRoleLabel: String?,
    onOpenDefaultRole: (() -> Unit)?,
    busyResetKey: String?,
    onOpenPurpose: (String) -> Unit,
    onResetScope: (ModelOverrideScope, String, ModelPurpose?) -> Unit,
) {
    val byId = catalog.purposes.associateBy { it.id }
    val mainChat = byId["assistant.main"]
    val overrideWrites = catalog.canWriteInheritanceOverrides
    val anyBusy = busyResetKey != null

    item("overview-header") {
        JSectionHeader(stringResource(R.string.settings_model_inh_overview_title))
    }
    item("overview-card") {
        JCard(Modifier.testTag("model-effective-overview")) {
            Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                INHERITANCE_ROOT_ORDER.forEachIndexed { index, rootId ->
                    if (index > 0) JDivider()
                    val purpose = byId[rootId.raw]
                    val slotTag = when (rootId) {
                        ModelInheritanceRoot.Assistant -> "overview-slot-assistant"
                        ModelInheritanceRoot.AgentNew -> "overview-slot-coding"
                        ModelInheritanceRoot.Kb -> "overview-slot-background"
                        is ModelInheritanceRoot.Unknown -> "overview-slot-${rootId.raw}"
                    }
                    EverydayRootSlot(
                        res = res,
                        rootId = rootId,
                        slotTag = slotTag,
                        purpose = purpose,
                        providers = catalog.providers,
                        rolesOwnDispatch = rolesOwnDispatch,
                        defaultRoleLabel = defaultRoleLabel,
                        onOpenDefaultRole = onOpenDefaultRole,
                        onOpenPurpose = onOpenPurpose,
                    )
                    if (rootId == ModelInheritanceRoot.Assistant && mainChat != null) {
                        MainChatShortcut(
                            res = res,
                            mainChat = mainChat,
                            purposes = catalog.purposes,
                            providers = catalog.providers,
                            overrideWrites = overrideWrites,
                            busyResetKey = busyResetKey,
                            anyBusy = anyBusy,
                            onOpenPurpose = onOpenPurpose,
                            onResetScope = onResetScope,
                        )
                    }
                }
            }
        }
    }
}

@Composable
private fun EverydayRootSlot(
    res: Resources,
    rootId: ModelInheritanceRoot,
    slotTag: String,
    purpose: ModelPurpose?,
    providers: List<ModelProvider>,
    rolesOwnDispatch: Boolean,
    defaultRoleLabel: String?,
    onOpenDefaultRole: (() -> Unit)?,
    onOpenPurpose: (String) -> Unit,
) {
    val title = inheritanceRootName(res, rootId)
    val hint = inheritanceRootHint(res, rootId, rolesOwnDispatch)
    val resolvedText = purpose?.let { effectiveOverviewSummary(res, it, providers) }.orEmpty()
        .ifEmpty { stringResource(R.string.settings_src_state_not_configured) }
    val origin = resolvedOriginLine(purpose, providers)
    val palette = PersonaTheme.palette

    Column(
        modifier = Modifier.fillMaxWidth().testTag(slotTag),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
    ) {
        val clickModifier = if (purpose != null) {
            Modifier.fillMaxWidth()
                .heightIn(min = Tokens.MinTouch.android)
                .clickable(role = Role.Button) { onOpenPurpose(purpose.id) }
                .testTag("primary-purpose-${purpose.id}")
        } else {
            Modifier.fillMaxWidth()
        }
        Row(
            modifier = clickModifier.padding(vertical = Tokens.Space.xxs),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
                Text(title, style = PersonaTheme.type.bodyStrong, color = palette.ink)
                if (hint.isNotEmpty()) {
                    Text(hint, style = PersonaTheme.type.caption, color = palette.ink3)
                }
                Text(resolvedText, style = PersonaTheme.type.callout, color = palette.ink2)
                if (origin != null) {
                    Text(origin, style = PersonaTheme.type.caption, color = palette.ink3)
                }
            }
            if (purpose != null) {
                JIcon(PersonaIcons.disclosure, null, tint = palette.ink3, decorative = true)
            }
        }
        if (rootId == ModelInheritanceRoot.AgentNew && rolesOwnDispatch) {
            val chipLabel = if (!defaultRoleLabel.isNullOrBlank()) {
                stringResource(R.string.settings_model_inh_dispatch_uses_role, defaultRoleLabel)
            } else {
                stringResource(R.string.settings_model_inh_dispatch_uses_roles)
            }
            if (onOpenDefaultRole != null) {
                JButton(
                    text = chipLabel,
                    onClick = onOpenDefaultRole,
                    modifier = Modifier.testTag("agent-dispatch-role-link"),
                    kind = JButtonKind.Quiet,
                    size = JButtonSize.Small,
                )
            } else {
                JTag(chipLabel, Modifier.testTag("agent-dispatch-role-link"))
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun MainChatShortcut(
    res: Resources,
    mainChat: ModelPurpose,
    purposes: List<ModelPurpose>,
    providers: List<ModelProvider>,
    overrideWrites: Boolean,
    busyResetKey: String?,
    anyBusy: Boolean,
    onOpenPurpose: (String) -> Unit,
    onResetScope: (ModelOverrideScope, String, ModelPurpose?) -> Unit,
) {
    val palette = PersonaTheme.palette
    val status = primaryInheritanceStatus(res, mainChat, purposes)
    val overridden = (mainChat.inheritance?.overriddenFields?.isNotEmpty() == true)
    val resetInfo = mainChat.inheritance?.reset
    val statusColor = when (status.tone) {
        InheritanceStatusTone.Accent -> palette.accent
        InheritanceStatusTone.Muted -> palette.ink3
        InheritanceStatusTone.Neutral -> palette.ink2
    }

    Column(
        modifier = Modifier
            .fillMaxWidth()
            .padding(start = Tokens.Space.m)
            .testTag("overview-main-chat-shortcut"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
    ) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .heightIn(min = Tokens.MinTouch.android)
                .clickable(role = Role.Button) { onOpenPurpose(mainChat.id) }
                .padding(vertical = Tokens.Space.xxs)
                .testTag("overview-main-chat-open"),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
                FlowRow(
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
                ) {
                    Text(mainChat.displayName, style = PersonaTheme.type.callout, color = palette.ink)
                    Text(
                        text = status.text,
                        style = PersonaTheme.type.caption,
                        color = statusColor,
                        modifier = Modifier.testTag("main-chat-shortcut-status"),
                    )
                }
                if (overridden) {
                    Text(
                        text = effectiveOverviewSummary(res, mainChat, providers),
                        style = PersonaTheme.type.caption,
                        color = palette.ink2,
                    )
                }
                if (overridden && resetInfo?.compatible != true && !resetInfo?.reason.isNullOrBlank()) {
                    Text(
                        text = resetInfo?.reason.orEmpty(),
                        style = PersonaTheme.type.caption,
                        color = palette.tone(Tone.Caution).text,
                        modifier = Modifier.testTag("main-chat-reset-reason"),
                    )
                }
            }
            JIcon(PersonaIcons.disclosure, null, tint = palette.ink3, decorative = true)
        }
        if (overridden && overrideWrites) {
            val resetDisabled = anyBusy || (resetInfo != null && resetInfo.compatible != true)
            JButton(
                text = stringResource(
                    R.string.settings_src_model_follow_target,
                    inheritanceRootName(res, ModelInheritanceRoot.Assistant),
                ),
                onClick = { onResetScope(purposeResetScope(mainChat.id), "purpose:${mainChat.id}", mainChat) },
                modifier = Modifier.testTag("reset-pinned-assistant.main"),
                kind = JButtonKind.Quiet,
                size = JButtonSize.Small,
                loading = busyResetKey == "purpose:${mainChat.id}",
                enabled = !resetDisabled,
            )
        }
    }
}

/** Inline banners for override reset feedback (with signed Undo) and errors (with 409 Conflict Refresh). */
internal fun LazyListScope.overrideResetBanners(
    res: Resources,
    purposes: List<ModelPurpose>,
    resetError: UiText?,
    resetConflict: Boolean,
    resetFeedback: OverrideResetFeedback?,
    busyResetKey: String?,
    onRefresh: () -> Unit,
    onUndo: () -> Unit,
    onDismissFeedback: () -> Unit,
    keyPrefix: String,
) {
    val anyBusy = busyResetKey != null
    if (resetError != null) {
        item("$keyPrefix-reset-error") {
            JNotice(
                text = resetError.resolve(res),
                modifier = Modifier.padding(top = Tokens.Space.s).testTag("override-reset-error"),
                status = Status.NeedsYou,
                actionLabel = if (resetConflict) stringResource(R.string.settings_model_inh_conflict_refresh) else null,
                onAction = if (resetConflict && !anyBusy) onRefresh else null,
            )
        }
    }
    if (resetFeedback != null) {
        item("$keyPrefix-reset-feedback") {
            OverrideResetFeedbackCard(
                res = res,
                purposes = purposes,
                feedback = resetFeedback,
                undoing = busyResetKey == "undo",
                anyBusy = anyBusy,
                onUndo = onUndo,
                onDismiss = onDismissFeedback,
            )
        }
    }
}

@Composable
private fun OverrideResetFeedbackCard(
    res: Resources,
    purposes: List<ModelPurpose>,
    feedback: OverrideResetFeedback,
    undoing: Boolean,
    anyBusy: Boolean,
    onUndo: () -> Unit,
    onDismiss: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val summary = formatResetResultSummary(res, feedback.result)
    val skipped = feedback.result.skipped

    JCard(
        modifier = Modifier.padding(top = Tokens.Space.s).testTag("override-reset-feedback"),
        status = if (skipped.isNotEmpty() && feedback.result.applied.isEmpty()) Status.NeedsYou else Status.Idle,
    ) {
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
            Text(summary, style = PersonaTheme.type.bodyStrong, color = palette.ink)
            if (skipped.isNotEmpty()) {
                Column(
                    modifier = Modifier.fillMaxWidth().testTag("override-reset-skipped-list"),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                ) {
                    skipped.forEach { item ->
                        val name = purposes.firstOrNull { it.id == item.id.raw }?.displayName ?: item.id.raw
                        Text(
                            text = "$name · ${item.reason}",
                            style = PersonaTheme.type.caption,
                            color = palette.ink2,
                        )
                    }
                }
            }
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s, Alignment.End),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                if (feedback.undoReceipt != null) {
                    JButton(
                        text = stringResource(R.string.settings_model_inh_undo),
                        onClick = onUndo,
                        modifier = Modifier.testTag("override-reset-undo"),
                        kind = JButtonKind.Secondary,
                        size = JButtonSize.Small,
                        loading = undoing,
                        enabled = !anyBusy,
                    )
                }
                JTextButton(
                    text = stringResource(R.string.settings_model_inh_dismiss),
                    onClick = onDismiss,
                    modifier = Modifier.testTag("override-reset-dismiss"),
                )
            }
        }
    }
}

/**
 * Default-collapsed Advanced overrides section grouped by the 3 roots, with accurate server counts,
 * top-level Reset all, per-group Reset group, per-row reset with incompatible skip reasons,
 * and independent Plugin models section.
 */
internal fun LazyListScope.advancedOverridesSection(
    res: Resources,
    catalog: ModelCatalog,
    view: InheritanceViewModel,
    open: Boolean,
    onToggle: () -> Unit,
    query: String,
    selectedPurposeId: String?,
    busyResetKey: String?,
    resetError: UiText?,
    resetConflict: Boolean,
    resetFeedback: OverrideResetFeedback?,
    onRefresh: () -> Unit,
    onUndo: () -> Unit,
    onDismissFeedback: () -> Unit,
    onOpenPurpose: (String) -> Unit,
    onResetScope: (ModelOverrideScope, String, ModelPurpose?) -> Unit,
) {
    val overrideWrites = catalog.canWriteInheritanceOverrides
    val anyBusy = busyResetKey != null

    item("advanced-overrides-header") {
        val countLabel = if (view.totalOverrides > 0) {
            pluralStringResource(R.plurals.settings_model_inh_advanced_configured, view.totalOverrides, view.totalOverrides)
        } else {
            stringResource(R.string.settings_model_inh_advanced_all_following)
        }
        JSectionHeader(
            title = stringResource(R.string.settings_model_inh_advanced_overrides),
            modifier = Modifier.heightIn(min = Tokens.MinTouch.android).testTag("model-config-advanced-overrides-header"),
            trailing = countLabel,
            leading = { JIcon(if (open) PersonaIcons.collapse else PersonaIcons.expand, null, decorative = true) },
            open = open,
            onClick = onToggle,
        )
    }

    if (!open) return

    item("advanced-overrides-hint") {
        SettingsCaption(
            text = stringResource(R.string.settings_model_inh_advanced_overrides_hint),
            modifier = Modifier.padding(horizontal = rowPadding, vertical = Tokens.Space.xs),
        )
    }

    if (overrideWrites && view.totalOverrides > 0) {
        val impactText = formatResetImpact(res, view.allImpact)
        item("reset-all-bar") {
            JCard(Modifier.padding(top = Tokens.Space.xs).testTag("reset-all-bar")) {
                Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                    if (impactText.isNotEmpty()) {
                        Text(
                            text = impactText,
                            style = PersonaTheme.type.caption,
                            color = PersonaTheme.palette.ink2,
                            modifier = Modifier.testTag("reset-all-impact"),
                        )
                    }
                    JButton(
                        text = stringResource(R.string.settings_model_inh_reset_all_to_defaults),
                        onClick = { onResetScope(allResetScope(), "all", null) },
                        modifier = Modifier.testTag("reset-all-overrides"),
                        kind = JButtonKind.Secondary,
                        size = JButtonSize.Small,
                        loading = busyResetKey == "all",
                        enabled = !anyBusy && view.allImpact.restorable > 0,
                    )
                }
            }
        }
    }

    overrideResetBanners(
        res = res,
        purposes = catalog.purposes,
        resetError = resetError,
        resetConflict = resetConflict,
        resetFeedback = resetFeedback,
        busyResetKey = busyResetKey,
        onRefresh = onRefresh,
        onUndo = onUndo,
        onDismissFeedback = onDismissFeedback,
        keyPrefix = "advanced",
    )

    val visibleRoots = view.roots.filter { group ->
        query.isBlank() || group.children.isNotEmpty() || group.readOnlyUses.isNotEmpty()
    }
    visibleRoots.forEach { group ->
        inheritanceRootGroupItems(
            res = res,
            group = group,
            purposes = catalog.purposes,
            providers = catalog.providers,
            overrideWrites = overrideWrites,
            selectedPurposeId = selectedPurposeId,
            busyResetKey = busyResetKey,
            anyBusy = anyBusy,
            onOpenPurpose = onOpenPurpose,
            onResetScope = onResetScope,
        )
    }

    val showPlugins = view.allPlugins.isNotEmpty() && (query.isBlank() || view.plugins.isNotEmpty())
    if (showPlugins) {
        pluginModelsGroupItems(
            res = res,
            view = view,
            purposes = catalog.purposes,
            providers = catalog.providers,
            overrideWrites = overrideWrites,
            selectedPurposeId = selectedPurposeId,
            busyResetKey = busyResetKey,
            anyBusy = anyBusy,
            onOpenPurpose = onOpenPurpose,
            onResetScope = onResetScope,
        )
    }
}

private fun LazyListScope.inheritanceRootGroupItems(
    res: Resources,
    group: InheritanceRootGroup,
    purposes: List<ModelPurpose>,
    providers: List<ModelProvider>,
    overrideWrites: Boolean,
    selectedPurposeId: String?,
    busyResetKey: String?,
    anyBusy: Boolean,
    onOpenPurpose: (String) -> Unit,
    onResetScope: (ModelOverrideScope, String, ModelPurpose?) -> Unit,
) {
    val rootKey = group.rootId.raw
    item("root-header-$rootKey") {
        val countLabel = if (group.overrideCount > 0) {
            pluralStringResource(R.plurals.settings_model_inh_advanced_configured, group.overrideCount, group.overrideCount)
        } else {
            stringResource(R.string.settings_model_inh_group_all_following)
        }
        JSectionHeader(
            title = group.title,
            modifier = Modifier.testTag("root-header-$rootKey"),
            trailing = countLabel,
            sub = true,
        )
    }

    val showGroupReset = overrideWrites && group.overrideCount > 0
    val totalRows = (if (showGroupReset) 1 else 0) + maxOf(group.children.size, 1)
    if (showGroupReset) {
        val impactText = formatResetImpact(res, group.impact)
        item("root-reset-$rootKey") {
            JGroupItem(GroupPosition.of(0, totalRows)) {
                Column(
                    modifier = Modifier.fillMaxWidth().padding(horizontal = rowPadding, vertical = Tokens.Space.s),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                ) {
                    if (impactText.isNotEmpty()) {
                        Text(
                            text = impactText,
                            style = PersonaTheme.type.caption,
                            color = PersonaTheme.palette.ink3,
                            modifier = Modifier.testTag("root-impact-$rootKey"),
                        )
                    }
                    JButton(
                        text = stringResource(R.string.settings_model_inh_reset_group),
                        onClick = { onResetScope(rootResetScope(group.rootId), "root:$rootKey", null) },
                        modifier = Modifier.testTag("reset-root-$rootKey"),
                        kind = JButtonKind.Quiet,
                        size = JButtonSize.Small,
                        loading = busyResetKey == "root:$rootKey",
                        enabled = !anyBusy && group.impact.restorable > 0,
                    )
                }
            }
        }
    }

    val rowOffset = if (showGroupReset) 1 else 0
    if (group.children.isEmpty()) {
        item("root-empty-$rootKey") {
            JGroupItem(GroupPosition.of(rowOffset, totalRows)) {
                JRow(
                    title = stringResource(R.string.settings_model_inh_group_no_overrides),
                    chevron = false,
                )
            }
        }
    } else {
        itemsIndexed(group.children, key = { _, p -> "inh-purpose-${p.id}" }) { index, purpose ->
            val nested = purpose.inheritance?.parentId?.raw?.let { it != rootKey } == true
            JGroupItem(GroupPosition.of(rowOffset + index, totalRows)) {
                InheritancePurposeRow(
                    res = res,
                    purpose = purpose,
                    purposes = purposes,
                    providers = providers,
                    nested = nested,
                    selected = selectedPurposeId == purpose.id,
                    overrideWrites = overrideWrites,
                    resetting = busyResetKey == "purpose:${purpose.id}",
                    anyBusy = anyBusy,
                    onOpen = { onOpenPurpose(purpose.id) },
                    onReset = { onResetScope(purposeResetScope(purpose.id), "purpose:${purpose.id}", purpose) },
                )
            }
        }
    }

    if (group.readOnlyUses.isNotEmpty()) {
        item("root-applies-to-$rootKey") {
            val joined = group.readOnlyUses.joinToString(res.getString(R.string.settings_model_inh_list_separator)) { it.displayName }
            SettingsCaption(
                text = stringResource(R.string.settings_model_inh_applies_to, joined),
                modifier = Modifier
                    .padding(horizontal = rowPadding, vertical = Tokens.Space.xs)
                    .testTag("root-applies-to-$rootKey"),
            )
        }
    }
}

private fun LazyListScope.pluginModelsGroupItems(
    res: Resources,
    view: InheritanceViewModel,
    purposes: List<ModelPurpose>,
    providers: List<ModelProvider>,
    overrideWrites: Boolean,
    selectedPurposeId: String?,
    busyResetKey: String?,
    anyBusy: Boolean,
    onOpenPurpose: (String) -> Unit,
    onResetScope: (ModelOverrideScope, String, ModelPurpose?) -> Unit,
) {
    item("plugins-header") {
        val countLabel = if (view.pluginOverrides > 0) {
            pluralStringResource(R.plurals.settings_model_inh_advanced_configured, view.pluginOverrides, view.pluginOverrides)
        } else {
            stringResource(R.string.settings_model_inh_plugins_all_default)
        }
        JSectionHeader(
            title = stringResource(R.string.settings_model_inh_plugins_section_title),
            modifier = Modifier.testTag("model-config-plugins-header"),
            trailing = countLabel,
            sub = true,
        )
    }

    val showReset = overrideWrites && view.pluginOverrides > 0
    val totalRows = (if (showReset) 1 else 0) + view.plugins.size
    if (showReset) {
        val impactText = formatResetImpact(res, view.pluginImpact)
        item("plugins-reset-bar") {
            JGroupItem(GroupPosition.of(0, totalRows)) {
                Column(
                    modifier = Modifier.fillMaxWidth().padding(horizontal = rowPadding, vertical = Tokens.Space.s),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                ) {
                    if (impactText.isNotEmpty()) {
                        Text(
                            text = impactText,
                            style = PersonaTheme.type.caption,
                            color = PersonaTheme.palette.ink3,
                            modifier = Modifier.testTag("plugins-reset-impact"),
                        )
                    }
                    JButton(
                        text = stringResource(R.string.settings_model_inh_reset_plugin_default),
                        onClick = { onResetScope(pluginsResetScope(), "plugins", null) },
                        modifier = Modifier.testTag("reset-plugins-overrides"),
                        kind = JButtonKind.Quiet,
                        size = JButtonSize.Small,
                        loading = busyResetKey == "plugins",
                        enabled = !anyBusy && view.pluginImpact.restorable > 0,
                    )
                }
            }
        }
    }

    val offset = if (showReset) 1 else 0
    itemsIndexed(view.plugins, key = { _, p -> "inh-plugin-${p.id}" }) { index, purpose ->
        JGroupItem(GroupPosition.of(offset + index, totalRows)) {
            InheritancePurposeRow(
                res = res,
                purpose = purpose,
                purposes = purposes,
                providers = providers,
                nested = false,
                selected = selectedPurposeId == purpose.id,
                overrideWrites = overrideWrites,
                resetting = busyResetKey == "purpose:${purpose.id}",
                anyBusy = anyBusy,
                onOpen = { onOpenPurpose(purpose.id) },
                onReset = { onResetScope(purposeResetScope(purpose.id), "purpose:${purpose.id}", purpose) },
            )
        }
    }
}

/** Independent review models shown inside the bottom Advanced section (outside 3-root counts and Reset all). */
internal fun LazyListScope.independentReviewSection(
    res: Resources,
    independent: List<ModelPurpose>,
    purposes: List<ModelPurpose>,
    providers: List<ModelProvider>,
    selectedPurposeId: String?,
    onOpenPurpose: (String) -> Unit,
) {
    if (independent.isEmpty()) return
    item("independent-review-header") {
        JSectionHeader(
            title = stringResource(R.string.settings_model_inh_independent_review_title),
            modifier = Modifier.testTag("independent-review-header"),
            sub = true,
        )
    }
    itemsIndexed(independent, key = { _, p -> "inh-independent-${p.id}" }) { index, purpose ->
        JGroupItem(GroupPosition.of(index, independent.size)) {
            InheritancePurposeRow(
                res = res,
                purpose = purpose,
                purposes = purposes,
                providers = providers,
                nested = false,
                selected = selectedPurposeId == purpose.id,
                overrideWrites = false,
                resetting = false,
                anyBusy = false,
                onOpen = { onOpenPurpose(purpose.id) },
                onReset = {},
            )
        }
    }
    item("independent-review-hint") {
        SettingsCaption(
            text = stringResource(R.string.settings_model_inh_independent_review_hint),
            modifier = Modifier.padding(horizontal = rowPadding, vertical = Tokens.Space.xs),
        )
    }
}

@Composable
private fun InheritancePurposeRow(
    res: Resources,
    purpose: ModelPurpose,
    purposes: List<ModelPurpose>,
    providers: List<ModelProvider>,
    nested: Boolean,
    selected: Boolean,
    overrideWrites: Boolean,
    resetting: Boolean,
    anyBusy: Boolean,
    onOpen: () -> Unit,
    onReset: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val status = primaryInheritanceStatus(res, purpose, purposes)
    val summary = effectiveOverviewSummary(res, purpose, providers)
    val resetInfo = purpose.inheritance?.reset
    val isOverridden = (purpose.inheritance?.overriddenFields?.isNotEmpty() == true)
    val showResetReason = isOverridden && !resetInfo?.reason.isNullOrBlank() && resetInfo?.compatible != true
    val showResetNote = isOverridden && !resetInfo?.reason.isNullOrBlank() && resetInfo?.compatible == true
    val statusColor = when (status.tone) {
        InheritanceStatusTone.Accent -> palette.accent
        InheritanceStatusTone.Muted -> palette.ink3
        InheritanceStatusTone.Neutral -> palette.ink2
    }
    val rowModifier = if (nested) {
        Modifier.padding(start = Tokens.Space.m).testTag("purpose-row-${purpose.id}")
    } else {
        Modifier.testTag("purpose-row-${purpose.id}")
    }

    Column(Modifier.fillMaxWidth()) {
        JRow(
            modifier = rowModifier,
            onClick = onOpen,
            selected = selected,
            chevron = true,
        ) {
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
                Text(purpose.displayName, style = PersonaTheme.type.body, color = palette.ink)
                purpose.about?.let { about ->
                    Text(about, style = PersonaTheme.type.caption, color = palette.ink3)
                }
                Text(summary, style = PersonaTheme.type.caption, color = palette.ink2)
                Text(
                    text = status.text,
                    style = PersonaTheme.type.caption,
                    color = statusColor,
                    modifier = Modifier.testTag("purpose-status-${purpose.id}"),
                )
                purpose.status?.takeIf(String::isNotBlank)?.let { liveStatus ->
                    Text(liveStatus, style = PersonaTheme.type.caption, color = palette.tone(Tone.Caution).text)
                }
                purpose.effectiveResolved?.warning?.takeIf(String::isNotBlank)?.let { warning ->
                    Text(warning, style = PersonaTheme.type.caption, color = palette.danger.text)
                }
                if (showResetReason) {
                    Text(
                        text = resetInfo?.reason.orEmpty(),
                        style = PersonaTheme.type.caption,
                        color = if (resetInfo?.compatible == false) palette.tone(Tone.Caution).text else palette.ink3,
                        modifier = Modifier.testTag("purpose-reset-reason-${purpose.id}"),
                    )
                }
                if (showResetNote) {
                    Text(
                        text = resetInfo?.reason.orEmpty(),
                        style = PersonaTheme.type.caption,
                        color = palette.ink3,
                        modifier = Modifier.testTag("purpose-reset-note-${purpose.id}"),
                    )
                }
            }
        }
        if (overrideWrites && isOverridden) {
            val buttonLabel = if (purpose.kind == "plugin") {
                stringResource(R.string.settings_model_inh_reset_plugin_default)
            } else {
                val parentName = inheritanceParentName(res, purpose, purposes)
                if (parentName != null) {
                    stringResource(R.string.settings_src_model_follow_target, parentName)
                } else {
                    stringResource(R.string.settings_src_model_follow_default)
                }
            }
            val resetDisabled = anyBusy || (resetInfo != null && resetInfo.compatible != true)
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(
                        start = if (nested) rowPadding + Tokens.Space.m else rowPadding,
                        end = rowPadding,
                        bottom = Tokens.Space.s,
                    ),
                horizontalArrangement = Arrangement.Start,
            ) {
                JButton(
                    text = buttonLabel,
                    onClick = onReset,
                    modifier = Modifier.testTag("purpose-reset-${purpose.id}"),
                    kind = JButtonKind.Quiet,
                    size = JButtonSize.Small,
                    loading = resetting,
                    enabled = !resetDisabled,
                )
            }
        }
    }
}
