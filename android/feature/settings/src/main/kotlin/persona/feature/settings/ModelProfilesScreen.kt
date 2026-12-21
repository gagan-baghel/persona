package persona.feature.settings

import android.content.res.Resources
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import kotlinx.coroutines.launch
import persona.core.contracts.api.*
import persona.core.designsystem.*
import persona.core.designsystem.icons.PersonaIcons
import persona.core.domain.models.ModelPanel
import persona.core.domain.models.ModelVariantGroups
import persona.core.domain.models.OrchestratorModelLogic

/**
 * Model profiles section rendered inside Settings › Model configuration (aligned with Web's `ModelProfiles`).
 * Hidden cleanly on older hubs that do not expose `/api/v1/model-profiles`.
 */
internal fun LazyListScope.modelProfilesSection(
    res: Resources,
    state: ModelProfilesState,
    query: String,
    onSelect: (ModelProfile) -> Unit,
    onRollback: () -> Unit,
    onRetry: () -> Unit,
    onCreate: (() -> Unit)? = null,
    onDeactivate: (() -> Unit)? = null,
) {
    val view = state.view
    if (view == null) {
        val readError = state.error
        if (!state.unsupported && readError != null) {
            item("model-profiles-error") {
                JNotice(
                    readError.text(),
                    Modifier.padding(top = Tokens.Space.m),
                    status = Status.NeedsYou,
                    actionLabel = stringResource(R.string.settings_src_retry),
                    onAction = onRetry,
                )
            }
        }
        return
    }
    val q = query.trim()
    val profiles = if (q.isEmpty()) view.profiles else view.profiles.filter { profile ->
        listOfNotNull(profile.name, profile.id, profile.description).any { it.contains(q, ignoreCase = true) }
    }
    val showRollback = q.isEmpty() && view.rollback != null
    val showDeactivate = q.isEmpty() && !view.active.isNullOrBlank() && onDeactivate != null
    val showCreate = q.isEmpty() && view.profiles.size < ModelProfileRules.MAX_PROFILES && onCreate != null
    if (profiles.isEmpty() && !showRollback && !showDeactivate && !showCreate) return

    item("model-profiles-header") {
        JSectionHeader(stringResource(R.string.settings_model_profiles_title), count = profiles.size)
    }
    val totalRows = profiles.size + (if (showRollback) 1 else 0) + (if (showDeactivate) 1 else 0) + (if (showCreate) 1 else 0)
    itemsIndexed(profiles, key = { _, profile -> "model-profile-${profile.id}" }) { index, profile ->
        val subtitle = listOfNotNull(
            profile.description?.takeIf(String::isNotBlank),
            if (profile.changes.isEmpty()) res.getString(R.string.settings_model_profiles_no_changes)
            else res.getString(R.string.settings_model_profiles_changes, profile.changes.size),
        ).joinToString("\n")
        JGroupItem(GroupPosition.of(index, totalRows)) {
            JRow(
                title = profile.displayName,
                subtitle = subtitle,
                subtitleLines = 3,
                value = if (profile.active) stringResource(R.string.settings_model_profiles_active) else null,
                modifier = Modifier.testTag("model-profile-row-${profile.id}"),
                enabled = !state.busy,
                onClick = { onSelect(profile) },
            )
        }
    }
    if (showRollback) {
        val undo = requireNotNull(view.rollback)
        val targetName = undo.to?.takeIf(String::isNotBlank)?.let { targetId ->
            view.profiles.firstOrNull { it.id == targetId }?.displayName ?: targetId
        } ?: res.getString(R.string.settings_model_profiles_custom)
        item("model-profiles-rollback") {
            JGroupItem(GroupPosition.of(profiles.size, totalRows)) {
                JRow(
                    title = stringResource(R.string.settings_model_profiles_rollback),
                    subtitle = targetName,
                    leadingIcon = PersonaIcons.undo,
                    chevron = false,
                    modifier = Modifier.testTag("model-profile-rollback"),
                    trailing = {
                        JButton(
                            text = stringResource(R.string.settings_model_profiles_rollback),
                            onClick = onRollback,
                            kind = JButtonKind.Secondary,
                            size = JButtonSize.Small,
                            loading = state.busyAction == ModelProfileBusyAction.Rollback,
                            enabled = !state.busy,
                        )
                    },
                )
            }
        }
    }
    if (showDeactivate) {
        val rowIndex = profiles.size + (if (showRollback) 1 else 0)
        item("model-profiles-deactivate") {
            JGroupItem(GroupPosition.of(rowIndex, totalRows)) {
                JRow(
                    title = stringResource(R.string.settings_model_profiles_deactivate),
                    leadingIcon = PersonaIcons.stopLoop,
                    chevron = false,
                    modifier = Modifier.testTag("model-profile-deactivate"),
                    enabled = !state.busy,
                    onClick = onDeactivate,
                    trailing = if (state.busyAction == ModelProfileBusyAction.Deactivate) ({ JSpinner() }) else null,
                )
            }
        }
    }
    if (showCreate) {
        val rowIndex = profiles.size + (if (showRollback) 1 else 0) + (if (showDeactivate) 1 else 0)
        item("model-profiles-new") {
            JGroupItem(GroupPosition.of(rowIndex, totalRows)) {
                JRow(
                    title = stringResource(R.string.settings_model_profiles_new),
                    leadingIcon = PersonaIcons.add,
                    chevron = false,
                    modifier = Modifier.testTag("model-profile-new-button"),
                    enabled = !state.busy,
                    onClick = onCreate,
                )
            }
        }
    }
    if (q.isEmpty()) {
        item("model-profiles-footer") {
            val footer = if (view.active.isNullOrBlank()) {
                "${stringResource(R.string.settings_model_profiles_footer)} ${stringResource(R.string.settings_model_profiles_none_active)}"
            } else {
                stringResource(R.string.settings_model_profiles_footer)
            }
            SettingsCaption(footer, Modifier.padding(horizontal = rowPadding, vertical = Tokens.Space.s))
        }
    }
    state.actionError?.let { error ->
        item("model-profiles-action-error") {
            JInlineStatus(error.text(), Modifier.padding(top = Tokens.Space.s), tone = InlineTone.Failed)
        }
    }
}

@Composable
internal fun ProfileActionErrorBanner(
    error: ResText,
    conflict: Boolean,
    reloadLabel: String,
    busy: Boolean,
    onReload: () -> Unit,
    errorTag: String = "model-profile-action-error",
) {
    Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
        JInlineStatus(error.text(), Modifier.testTag(errorTag), tone = InlineTone.Failed)
        if (conflict) {
            JButton(
                text = reloadLabel,
                onClick = onReload,
                modifier = Modifier.fillMaxWidth().testTag("model-profile-reload-button"),
                kind = JButtonKind.Secondary,
                size = JButtonSize.Medium,
                enabled = !busy,
            )
        }
    }
}

/** Detail page for one model profile: inspect drift, Agent presets, purpose bindings, launcher overrides, capture, edit or apply. */
@Composable
internal fun ModelProfileDetailPage(
    profile: ModelProfile,
    catalog: ModelCatalog?,
    busyAction: ModelProfileBusyAction?,
    error: ResText?,
    conflict: Boolean,
    onBack: () -> Unit,
    onEdit: () -> Unit,
    onApply: () -> Unit,
    onCapture: () -> Unit,
    onReload: () -> Unit,
    onDeactivate: (() -> Unit)? = null,
    onDelete: (() -> Unit)? = null,
) {
    val res = LocalResources.current
    val busy = busyAction != null
    var confirmingDelete by remember { mutableStateOf(false) }
    val providers = catalog?.providers.orEmpty()
    val catalogPurposes = catalog?.purposes.orEmpty()
    val tiers = remember(profile.tiers) { profile.tiers.entries.sortedBy { it.key } }
    val purposeEntries = remember(profile.purposes) {
        profile.purposes.entries.sortedWith(
            compareBy<Map.Entry<String, ModelBinding>> { entry ->
                val idx = ModelProfileRules.CATEGORY_IDS.indexOf(entry.key)
                if (idx >= 0) idx else Int.MAX_VALUE
            }.thenBy { it.key }
        )
    }
    val launcherEntries = remember(profile.launchers) { profile.launchers.entries.sortedBy { it.key } }
    val describedChanges = remember(profile, catalogPurposes, providers, res) {
        profile.changes.map { describeProfileChange(res, it, profile, catalogPurposes, providers) }
    }

    JListPage(
        title = profile.displayName,
        onBack = onBack,
        largeTitle = false,
        bottomBar = {
            Column(
                Modifier.fillMaxWidth().padding(horizontal = pagePadding, vertical = Tokens.Space.s)
                    .testTag("model-profile-detail-footer"),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                error?.let { err ->
                    ProfileActionErrorBanner(
                        error = err,
                        conflict = conflict,
                        reloadLabel = stringResource(R.string.settings_model_profiles_reload),
                        busy = busy,
                        onReload = onReload,
                    )
                }
                Row(
                    Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                ) {
                    JButton(
                        text = stringResource(R.string.settings_model_profiles_edit),
                        onClick = onEdit,
                        modifier = Modifier.weight(1f).testTag("model-profile-edit-button"),
                        kind = JButtonKind.Secondary,
                        enabled = !busy,
                    )
                    JButton(
                        text = stringResource(R.string.settings_model_profiles_apply),
                        onClick = onApply,
                        modifier = Modifier.weight(1f).testTag("model-profile-apply-button"),
                        loading = busyAction == ModelProfileBusyAction.Apply,
                        enabled = !busy,
                    )
                }
                if ((profile.active && onDeactivate != null) || onDelete != null) {
                    Row(
                        Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                    ) {
                        if (profile.active && onDeactivate != null) {
                            JButton(
                                text = stringResource(R.string.settings_model_profiles_deactivate),
                                onClick = onDeactivate,
                                modifier = Modifier.weight(1f).testTag("model-profile-detail-deactivate"),
                                kind = JButtonKind.Secondary,
                                size = JButtonSize.Medium,
                                loading = busyAction == ModelProfileBusyAction.Deactivate,
                                enabled = !busy,
                            )
                        }
                        if (onDelete != null) {
                            JButton(
                                text = stringResource(R.string.settings_model_profiles_delete),
                                onClick = { confirmingDelete = true },
                                modifier = Modifier.weight(1f).testTag("model-profile-detail-delete"),
                                kind = JButtonKind.Destructive,
                                size = JButtonSize.Medium,
                                loading = busyAction == ModelProfileBusyAction.Delete,
                                enabled = !busy,
                            )
                        }
                    }
                }
            }
        },
    ) {
        profile.description?.takeIf(String::isNotBlank)?.let { desc ->
            item("profile-description") {
                SettingsCaption(desc, Modifier.padding(horizontal = rowPadding, vertical = Tokens.Space.s))
            }
        }
        item("profile-summary") {
            val summaryText = if (profile.changes.isEmpty()) {
                stringResource(R.string.settings_model_profiles_no_changes)
            } else {
                stringResource(R.string.settings_model_profiles_changes, profile.changes.size)
            }
            JGroupItem(GroupPosition.Single) {
                JRow(
                    title = summaryText,
                    value = if (profile.active) stringResource(R.string.settings_model_profiles_active) else null,
                    chevron = false,
                )
            }
        }
        if (describedChanges.isNotEmpty()) {
            item("profile-changes") {
                Column(Modifier.padding(top = Tokens.Space.s).testTag("model-profile-changes")) {
                    describedChanges.forEachIndexed { index, change ->
                        JGroupItem(GroupPosition.of(index, describedChanges.size)) {
                            JRow(
                                title = change.label,
                                subtitle = change.target,
                                subtitleLines = 2,
                                chevron = false,
                            )
                        }
                    }
                }
            }
        }
        item("profile-capture") {
            JCard(
                modifier = Modifier.padding(top = Tokens.Space.s),
                status = if (profile.active && profile.changes.isNotEmpty()) Status.NeedsYou else null,
            ) {
                Text(
                    text = stringResource(
                        if (profile.active && profile.changes.isNotEmpty()) R.string.settings_model_profiles_active_drift
                        else R.string.settings_model_profiles_capture_hint,
                    ),
                    style = PersonaTheme.type.callout,
                    color = PersonaTheme.palette.ink2,
                )
                Spacer(Modifier.height(Tokens.Space.s))
                JButton(
                    text = stringResource(R.string.settings_model_profiles_capture_from_current),
                    onClick = onCapture,
                    modifier = Modifier.fillMaxWidth().testTag("model-profile-capture-button"),
                    kind = JButtonKind.Secondary,
                    size = JButtonSize.Medium,
                    loading = busyAction == ModelProfileBusyAction.Capture,
                    enabled = !busy,
                )
            }
        }

        // Agent presets (tiers)
        item("profile-tiers-header") {
            JSectionHeader(stringResource(R.string.settings_model_profiles_tiers), count = tiers.size)
        }
        if (tiers.isEmpty()) {
            item("profile-tiers-empty") {
                SettingsCaption(
                    stringResource(R.string.settings_model_profiles_no_tiers),
                    Modifier.padding(horizontal = rowPadding, vertical = Tokens.Space.xs),
                )
            }
        } else {
            itemsIndexed(tiers, key = { _, (name, _) -> "detail-tier-$name" }) { index, (name, tier) ->
                val resolved = profile.tiersResolved[name]
                val launcherLabel = resolved?.providerName?.takeIf(String::isNotBlank)
                    ?: providers.firstOrNull { it.id == "launcher.${tier.launcher}" }?.displayName
                    ?: tier.launcher
                val modelShown = resolvedModelDisplay(resolved) ?: tier.model?.takeIf(String::isNotBlank)
                val rawModelId = resolved?.model?.takeIf(String::isNotBlank) ?: tier.model?.takeIf(String::isNotBlank)
                val isOrch = isOrchestratorModelForProvider(rawModelId, resolved?.provider ?: "launcher.${tier.launcher}", providers)
                val orchShown = if (isOrch) {
                    OrchestratorModelLogic.formatSummary(
                        config = resolved?.orchestrator ?: tier.orchestrator,
                        models = emptyList(),
                        plannerLabel = res.getString(R.string.settings_src_orch_planner_short),
                        executorLabel = res.getString(R.string.settings_src_orch_executor_short),
                    ).takeIf(String::isNotEmpty)
                } else null
                val effortShown = if (isOrch) null else (resolved?.effort?.takeIf(String::isNotBlank) ?: tier.effort?.takeIf(String::isNotBlank))
                    ?.let { effortDisplayLabel(res, it) }
                val runs = listOfNotNull(
                    launcherLabel.takeIf(String::isNotBlank),
                    modelShown,
                    orchShown,
                    effortShown,
                    tier.permissionMode?.takeIf(String::isNotBlank)?.let { permissionModeDisplayLabel(res, it) },
                    tier.speed?.takeIf { it == "fast" || it == "ultrafast" }?.let { tierSpeedDisplayLabel(res, it) },
                ).joinToString(" · ")
                val statusOrOrigin = resolved?.warning?.takeIf(String::isNotBlank)
                    ?: resolved?.originLabel?.takeIf(String::isNotBlank)
                val subtitle = listOfNotNull(
                    runs.takeIf(String::isNotBlank),
                    statusOrOrigin,
                    tier.description?.takeIf(String::isNotBlank),
                ).joinToString("\n")
                JGroupItem(GroupPosition.of(index, tiers.size)) {
                    JRow(title = name, subtitle = subtitle, subtitleLines = 4, chevron = false)
                }
            }
        }

        // Purpose bindings
        item("profile-purposes-header") {
            JSectionHeader(stringResource(R.string.settings_model_profiles_purposes_section), count = purposeEntries.size)
        }
        if (purposeEntries.isEmpty()) {
            item("profile-purposes-empty") {
                SettingsCaption(
                    stringResource(R.string.settings_model_profiles_no_purposes),
                    Modifier.padding(horizontal = rowPadding, vertical = Tokens.Space.xs),
                )
            }
        } else {
            itemsIndexed(purposeEntries, key = { _, (id, _) -> "detail-purpose-$id" }) { index, (id, binding) ->
                val resolved = profile.purposesResolved[id]
                val providerLabel = resolved?.providerName?.takeIf(String::isNotBlank)
                    ?: binding.provider?.takeIf(String::isNotBlank)?.let { pid ->
                        providers.firstOrNull { it.id == pid }?.displayName ?: pid
                    }
                    ?: res.getString(R.string.settings_model_profiles_purpose_follow_default)
                val modelShown = resolvedModelDisplay(resolved) ?: binding.model?.takeIf(String::isNotBlank)
                val rawModelId = resolved?.model?.takeIf(String::isNotBlank) ?: binding.model?.takeIf(String::isNotBlank)
                val isOrch = isOrchestratorModelForProvider(rawModelId, resolved?.provider ?: binding.provider, providers)
                val orchShown = if (isOrch) {
                    OrchestratorModelLogic.formatSummary(
                        config = resolved?.orchestrator ?: binding.orchestrator,
                        models = emptyList(),
                        plannerLabel = res.getString(R.string.settings_src_orch_planner_short),
                        executorLabel = res.getString(R.string.settings_src_orch_executor_short),
                    ).takeIf(String::isNotEmpty)
                } else null
                val effortShown = if (isOrch) null else (resolved?.effort?.takeIf(String::isNotBlank) ?: binding.effort?.takeIf(String::isNotBlank))
                    ?.let { effortDisplayLabel(res, it) }
                val runs = listOfNotNull(
                    providerLabel,
                    modelShown,
                    orchShown,
                    effortShown,
                    binding.permissionMode?.takeIf(String::isNotBlank)?.let { permissionModeDisplayLabel(res, it) },
                ).joinToString(" · ")
                val statusOrOrigin = resolved?.warning?.takeIf(String::isNotBlank)
                    ?: resolved?.originLabel?.takeIf(String::isNotBlank)
                val summary = listOfNotNull(runs, statusOrOrigin).joinToString("\n")
                JGroupItem(GroupPosition.of(index, purposeEntries.size)) {
                    JRow(
                        title = profilePurposeLabel(res, id, catalogPurposes),
                        subtitle = summary,
                        subtitleLines = 3,
                        chevron = false,
                    )
                }
            }
        }

        // Managed provider overrides
        item("profile-launchers-header") {
            JSectionHeader(stringResource(R.string.settings_model_profiles_launchers_section), count = launcherEntries.size)
        }
        if (launcherEntries.isEmpty()) {
            item("profile-launchers-empty") {
                SettingsCaption(
                    stringResource(R.string.settings_model_profiles_no_launchers),
                    Modifier.padding(horizontal = rowPadding, vertical = Tokens.Space.xs),
                )
            }
        } else {
            itemsIndexed(launcherEntries, key = { _, (name, _) -> "detail-launcher-$name" }) { index, (name, models) ->
                val title = providers.firstOrNull { it.id == "launcher.$name" }?.displayName ?: name
                val lines = launcherModelEntries(models).map { (field, value) ->
                    val shown = when {
                        value.isEmpty() -> res.getString(R.string.settings_model_profiles_clear_on_switch)
                        field == "effort" -> effortDisplayLabel(res, value)
                        else -> value
                    }
                    "${launcherFieldDisplayLabel(res, field)}: $shown"
                }.joinToString("\n")
                JGroupItem(GroupPosition.of(index, launcherEntries.size)) {
                    JRow(title = title, subtitle = lines.ifEmpty { null }, subtitleLines = 8, chevron = false)
                }
            }
        }
    }
    if (confirmingDelete && onDelete != null) {
        DeleteProfileConfirmDialog(
            profile = profile,
            busy = busyAction == ModelProfileBusyAction.Delete,
            onConfirm = {
                confirmingDelete = false
                onDelete()
            },
            onDismiss = { if (!busy) confirmingDelete = false },
        )
    }
}

/** Pre-apply confirmation page listing drifted fields and offering capture-active-first before switching. */
@Composable
internal fun ModelProfileApplyConfirmPage(
    profile: ModelProfile,
    activeProfile: ModelProfile?,
    catalog: ModelCatalog?,
    busyAction: ModelProfileBusyAction?,
    error: ResText?,
    conflict: Boolean,
    onCaptureActiveAndApply: () -> Unit,
    onApplyDirect: () -> Unit,
    onCaptureCurrent: () -> Unit,
    onReload: () -> Unit,
    onCancel: () -> Unit,
) {
    val res = LocalResources.current
    val busy = busyAction != null
    val providers = catalog?.providers.orEmpty()
    val catalogPurposes = catalog?.purposes.orEmpty()
    val pinnedOverrides = remember(catalogPurposes, profile.purposes) { unchangedPinnedOverrides(catalogPurposes, profile.purposes) }
    val drift = remember(profile, activeProfile) { profileApplyDrift(profile, activeProfile) }
    val describedTargetChanges = remember(drift.targetChanges, profile, catalogPurposes, providers, res) {
        drift.targetChanges.map { describeProfileChange(res, it, profile, catalogPurposes, providers) }
    }
    val describedActiveDrift = remember(drift.activeDrift, activeProfile, catalogPurposes, providers, res) {
        drift.activeDrift.map { describeProfileChange(res, it, activeProfile, catalogPurposes, providers) }
    }

    JListPage(
        title = stringResource(R.string.settings_model_profiles_confirm_apply_title, profile.displayName),
        modifier = Modifier.testTag("model-profile-apply-confirm"),
        onBack = onCancel,
        largeTitle = false,
        bottomBar = {
            Column(
                Modifier.fillMaxWidth().padding(horizontal = pagePadding, vertical = Tokens.Space.s)
                    .testTag("model-profile-confirm-footer"),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                error?.let { err ->
                    ProfileActionErrorBanner(
                        error = err,
                        conflict = conflict,
                        reloadLabel = stringResource(R.string.settings_model_profiles_reload),
                        busy = busy,
                        onReload = onReload,
                    )
                }
                when {
                    drift.canCaptureActiveFirst && activeProfile != null -> {
                        if (drift.hasActiveDrift) {
                            JButton(
                                text = stringResource(R.string.settings_model_profiles_capture_active_first, activeProfile.displayName),
                                onClick = onCaptureActiveAndApply,
                                modifier = Modifier.fillMaxWidth().testTag("model-profile-capture-and-apply"),
                                kind = JButtonKind.Primary,
                                loading = busyAction == ModelProfileBusyAction.CaptureAndApply,
                                enabled = !busy,
                            )
                            JButton(
                                text = stringResource(R.string.settings_model_profiles_apply_directly),
                                onClick = onApplyDirect,
                                modifier = Modifier.fillMaxWidth().testTag("model-profile-apply-direct"),
                                kind = JButtonKind.Secondary,
                                loading = busyAction == ModelProfileBusyAction.Apply,
                                enabled = !busy,
                            )
                        } else {
                            JButton(
                                text = stringResource(R.string.settings_model_profiles_apply_directly),
                                onClick = onApplyDirect,
                                modifier = Modifier.fillMaxWidth().testTag("model-profile-apply-direct"),
                                kind = JButtonKind.Primary,
                                loading = busyAction == ModelProfileBusyAction.Apply,
                                enabled = !busy,
                            )
                            JButton(
                                text = stringResource(R.string.settings_model_profiles_capture_active_first, activeProfile.displayName),
                                onClick = onCaptureActiveAndApply,
                                modifier = Modifier.fillMaxWidth().testTag("model-profile-capture-and-apply"),
                                kind = JButtonKind.Secondary,
                                loading = busyAction == ModelProfileBusyAction.CaptureAndApply,
                                enabled = !busy,
                            )
                        }
                    }
                    profile.active -> {
                        JButton(
                            text = stringResource(R.string.settings_model_profiles_capture_from_current),
                            onClick = onCaptureCurrent,
                            modifier = Modifier.fillMaxWidth().testTag("model-profile-confirm-capture"),
                            kind = JButtonKind.Primary,
                            loading = busyAction == ModelProfileBusyAction.Capture,
                            enabled = !busy,
                        )
                        JButton(
                            text = stringResource(R.string.settings_model_profiles_apply_directly),
                            onClick = onApplyDirect,
                            modifier = Modifier.fillMaxWidth().testTag("model-profile-apply-direct"),
                            kind = JButtonKind.Secondary,
                            loading = busyAction == ModelProfileBusyAction.Apply,
                            enabled = !busy,
                        )
                    }
                    else -> {
                        JButton(
                            text = stringResource(R.string.settings_model_profiles_apply_directly),
                            onClick = onApplyDirect,
                            modifier = Modifier.fillMaxWidth().testTag("model-profile-apply-direct"),
                            kind = JButtonKind.Primary,
                            loading = busyAction == ModelProfileBusyAction.Apply,
                            enabled = !busy,
                        )
                    }
                }
                JButton(
                    text = stringResource(R.string.settings_src_cancel),
                    onClick = onCancel,
                    modifier = Modifier.fillMaxWidth().testTag("model-profile-confirm-cancel"),
                    kind = JButtonKind.Quiet,
                    enabled = !busy,
                )
            }
        },
    ) {
        if (describedTargetChanges.isNotEmpty()) {
            item("confirm-intro") {
                SettingsCaption(
                    text = stringResource(
                        if (profile.active) R.string.settings_model_profiles_confirm_reapply_intro
                        else R.string.settings_model_profiles_confirm_apply_intro,
                        profile.displayName,
                    ),
                    modifier = Modifier.padding(horizontal = rowPadding, vertical = Tokens.Space.s),
                )
            }
            item("confirm-drift-list") {
                Column(Modifier.testTag("model-profile-apply-drift-list")) {
                    describedTargetChanges.forEachIndexed { index, change ->
                        JGroupItem(GroupPosition.of(index, describedTargetChanges.size)) {
                            JRow(
                                title = change.label,
                                subtitle = change.target,
                                subtitleLines = 2,
                                chevron = false,
                            )
                        }
                    }
                }
            }
        } else if (activeProfile != null && describedActiveDrift.isNotEmpty()) {
            item("confirm-active-drift-only") {
                SettingsCaption(
                    text = stringResource(
                        R.string.settings_model_profiles_confirm_switch_active_drift_only,
                        activeProfile.displayName,
                        profile.displayName,
                    ),
                    modifier = Modifier.padding(horizontal = rowPadding, vertical = Tokens.Space.s),
                )
            }
        }

        if (drift.canCaptureActiveFirst && activeProfile != null) {
            if (drift.hasActiveDrift) {
                item("confirm-active-drift-notice") {
                    JCard(
                        modifier = Modifier.padding(top = Tokens.Space.m).testTag("model-profile-active-drift-notice"),
                        status = Status.NeedsYou,
                    ) {
                        Text(
                            text = stringResource(
                                R.string.settings_model_profiles_confirm_active_drift,
                                activeProfile.displayName,
                            ),
                            style = PersonaTheme.type.callout,
                            color = PersonaTheme.palette.ink2,
                        )
                        Spacer(Modifier.height(Tokens.Space.s))
                        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                            describedActiveDrift.forEach { change ->
                                Text(
                                    text = change.target?.let { "${change.label}: $it" } ?: change.label,
                                    style = PersonaTheme.type.bodyStrong,
                                    color = PersonaTheme.palette.ink,
                                )
                            }
                        }
                    }
                }
            } else {
                item("confirm-capture-active-hint") {
                    SettingsCaption(
                        text = stringResource(
                            R.string.settings_model_profiles_confirm_capture_active_hint,
                            activeProfile.displayName,
                        ),
                        modifier = Modifier.padding(horizontal = rowPadding, vertical = Tokens.Space.m),
                    )
                }
            }
        }
        if (pinnedOverrides.isNotEmpty()) {
            item("confirm-pinned-overrides") {
                JCard(
                    modifier = Modifier.padding(top = Tokens.Space.m).testTag("model-profile-apply-pinned-notice"),
                    status = Status.NeedsYou,
                ) {
                    Text(
                        text = stringResource(
                            R.string.settings_model_profiles_apply_pinned_notice,
                            pinnedOverrides.joinToString(" · ") { it.displayName },
                        ),
                        style = PersonaTheme.type.callout,
                        color = PersonaTheme.palette.ink2,
                    )
                }
            }
        }
    }
}

private sealed interface ProfilePicker {
    data class PurposeProvider(val purposeId: String) : ProfilePicker
    data class PurposeModel(val purposeId: String) : ProfilePicker
    data class PurposeEffort(val purposeId: String) : ProfilePicker
    data class PurposePermissionMode(val purposeId: String) : ProfilePicker
    data class TierLauncher(val tierKey: String) : ProfilePicker
    data class TierModel(val tierKey: String) : ProfilePicker
    data class TierEffort(val tierKey: String) : ProfilePicker
    data class TierSpeed(val tierKey: String) : ProfilePicker
    data class TierPermissionMode(val tierKey: String) : ProfilePicker
}

private data class ProfileModelRequest(
    val key: String,
    val providerId: String,
    val machineId: String?,
    val isApi: Boolean,
)

private class ProfileModelListsState {
    val lists = mutableStateMapOf<String, ProviderModels>()
    val loading = mutableStateMapOf<String, Boolean>()
    val errors = mutableStateMapOf<String, UiText>()

    suspend fun load(
        req: ProfileModelRequest,
        models: ModelConfiguration?,
        providersApi: ProviderSetup?,
        refresh: Boolean = false,
    ) {
        if (!refresh && (lists.containsKey(req.key) || loading[req.key] == true)) return
        loading[req.key] = true
        errors.remove(req.key)
        try {
            when (val outcome = loadSavedOrLauncherModels(req.providerId, req.isApi, models, providersApi, req.machineId, refresh)) {
                is ProviderModelLoadResult.Ok -> if (outcome.list != null) lists[req.key] = outcome.list
                is ProviderModelLoadResult.Failed -> errors[req.key] = outcome.error
            }
        } finally {
            loading.remove(req.key)
        }
    }
}

private fun profilePurposeModelRequest(
    purposeId: String,
    entry: ModelProfilePurposeDraft,
    catalogPurposes: List<ModelPurpose>,
    providers: List<ModelProvider>,
    models: ModelConfiguration?,
    providersApi: ProviderSetup?,
): ProfileModelRequest? {
    val catalogPurpose = catalogPurposes.firstOrNull { it.id == purposeId }
    if (catalogPurpose?.kind == "plugin" || (catalogPurpose != null && !catalogPurpose.supports("model"))) return null
    val providerId = entry.provider.trim().ifEmpty { catalogPurpose?.effective?.provider.orEmpty() }
    if (providerId.isEmpty()) return null
    val p = providers.firstOrNull { it.id == providerId } ?: return null
    if (p.kind == "launcher" && models != null) {
        val machineId = catalogPurpose?.machineId
        return ProfileModelRequest("launcher|$providerId|${machineId.orEmpty()}", providerId, machineId, isApi = false)
    }
    if (p.kind == "api" && p.id.startsWith("launcher.") && providersApi != null) {
        return ProfileModelRequest("api|$providerId", providerId, machineId = null, isApi = true)
    }
    return null
}

private fun profileTierModelRequest(
    launcher: String,
    catalogPurposes: List<ModelPurpose>,
    providers: List<ModelProvider>,
    models: ModelConfiguration?,
    providersApi: ProviderSetup?,
): ProfileModelRequest? {
    val trimmed = launcher.trim()
    if (trimmed.isEmpty()) return null
    val providerId = "launcher.$trimmed"
    val p = providers.firstOrNull { it.id == providerId }
    if (p?.kind == "api" && providersApi != null) {
        return ProfileModelRequest("api|$providerId", providerId, machineId = null, isApi = true)
    }
    if ((p?.kind == "launcher" || p == null) && models != null) {
        val machineId = catalogPurposes.firstOrNull { it.id == "agent.new" }?.machineId
        return ProfileModelRequest("launcher|$providerId|${machineId.orEmpty()}", providerId, machineId, isApi = false)
    }
    return null
}

/** Interactive editor page for a ModelProfile (name, description, purpose bindings, and Agent presets/tiers). */
@Composable
internal fun ModelProfileEditorPage(
    profile: ModelProfile,
    revision: Long,
    syncKey: Int = 0,
    catalog: ModelCatalog?,
    busyAction: ModelProfileBusyAction?,
    error: ResText?,
    conflict: Boolean,
    onSave: (ModelProfileSaveInput) -> Unit,
    onCapture: () -> Unit,
    onReload: () -> Unit,
    onBack: () -> Unit,
    models: ModelConfiguration? = null,
    providersApi: ProviderSetup? = null,
    onSaveAndApply: ((ModelProfileSaveInput) -> Unit)? = null,
) {
    val res = LocalResources.current
    val scope = rememberCoroutineScope()
    val busy = busyAction != null
    val providers = catalog?.providers.orEmpty()
    val catalogPurposes = catalog?.purposes.orEmpty()
    val catalogIds = remember(catalogPurposes) { catalogPurposes.map { it.id } }
    val initialDraft = remember(profile.id, revision, syncKey, catalogIds) { profileToDraft(profile, catalogIds) }
    var draft by remember(profile.id, revision, syncKey) { mutableStateOf(initialDraft) }
    var tierCounter by remember(profile.id, revision, syncKey) { mutableIntStateOf(0) }
    var picker by remember { mutableStateOf<ProfilePicker?>(null) }
    val modelState = remember { ProfileModelListsState() }

    val neededRequests = remember(draft.purposes, draft.tiers, providers, catalogPurposes, models, providersApi) {
        buildList {
            draft.purposes.forEach { (id, entry) ->
                if (entry.included) profilePurposeModelRequest(id, entry, catalogPurposes, providers, models, providersApi)?.let(::add)
            }
            draft.tiers.forEach { tier ->
                profileTierModelRequest(tier.launcher, catalogPurposes, providers, models, providersApi)?.let(::add)
            }
        }.distinctBy { it.key }
    }
    LaunchedEffect(neededRequests) {
        neededRequests.forEach { req -> launch { modelState.load(req, models, providersApi) } }
    }

    val problems = remember(draft, providers, catalogPurposes) { profileDraftProblems(draft, providers, catalogPurposes) }
    val hasInvalidPurposeModel = remember(draft, initialDraft) {
        draft.purposes.any { (id, entry) ->
            if (!entry.included) return@any false
            val cleaned = entry.model.trim()
            cleaned.isNotEmpty() &&
                cleaned != initialDraft.purposes[id]?.model?.trim().orEmpty() &&
                ModelPanel.typedModelId(cleaned) == null
        }
    }
    val dirty = remember(draft, initialDraft) { isProfileDraftDirty(draft, initialDraft) }
    val canSave = !busy && !conflict && problems.isEmpty() && !hasInvalidPurposeModel && dirty
    val launcherProviders = remember(providers) {
        providers.filter { it.kind == "launcher" && it.id.startsWith("launcher.") && !it.hidden }
    }
    // Hide empty permission_mode pickers when the hub's launcher purposes omit permission_mode (cross-version hubs).
    val hubSupportsPermissionMode = remember(catalogPurposes) {
        val launcherPurposesWithFields = catalogPurposes.filter { it.kind == "launcher" && it.fields != null }
        launcherPurposesWithFields.isEmpty() || launcherPurposesWithFields.any { it.supports("permission_mode") }
    }

    fun updatePurpose(id: String, transform: (ModelProfilePurposeDraft) -> ModelProfilePurposeDraft) {
        val current = draft.purposes[id] ?: ModelProfilePurposeDraft()
        draft = draft.copy(purposes = draft.purposes + (id to transform(current)))
    }

    fun updateTier(key: String, transform: (ModelProfileTierDraft) -> ModelProfileTierDraft) {
        draft = draft.copy(tiers = draft.tiers.map { if (it.key == key) transform(it) else it })
    }

    JListPage(
        title = stringResource(R.string.settings_model_profiles_edit_title, profile.displayName),
        onBack = onBack,
        largeTitle = false,
        bottomBar = {
            ModelProfileEditorSaveBar(
                active = profile.active,
                problems = problems,
                error = error,
                conflict = conflict,
                busy = busy,
                busyAction = busyAction,
                canSave = canSave,
                onReload = onReload,
                onSave = { if (canSave) onSave(draftToProfileInput(draft, revision)) },
                onSaveAndApply = onSaveAndApply?.let { cb ->
                    { if (canSave) cb(draftToProfileInput(draft, revision)) }
                },
            )
        },
    ) {
        item("editor-note") {
            JCard {
                Text(
                    text = stringResource(
                        if (profile.active) R.string.settings_model_profiles_save_note_active
                        else R.string.settings_model_profiles_save_note_inactive,
                    ),
                    style = PersonaTheme.type.callout,
                    color = PersonaTheme.palette.ink2,
                )
                Spacer(Modifier.height(Tokens.Space.s))
                JButton(
                    text = stringResource(R.string.settings_model_profiles_capture_from_current),
                    onClick = onCapture,
                    modifier = Modifier.fillMaxWidth().testTag("model-profile-editor-capture-button"),
                    kind = JButtonKind.Secondary,
                    size = JButtonSize.Medium,
                    loading = busyAction == ModelProfileBusyAction.Capture,
                    enabled = !busy,
                )
            }
        }
        item("editor-identity") {
            Column(Modifier.padding(top = Tokens.Space.m), verticalArrangement = Arrangement.spacedBy(Tokens.Space.m)) {
                JTextField(
                    value = draft.name,
                    onValueChange = { draft = draft.copy(name = it) },
                    modifier = Modifier.fillMaxWidth().testTag("model-profile-name-field"),
                    label = stringResource(R.string.settings_model_profiles_name),
                    placeholder = stringResource(R.string.settings_model_profiles_name_placeholder),
                    singleLine = true,
                    enabled = !busy,
                )
                JTextField(
                    value = draft.description,
                    onValueChange = { draft = draft.copy(description = it) },
                    modifier = Modifier.fillMaxWidth().testTag("model-profile-description-field"),
                    label = stringResource(R.string.settings_model_profiles_description),
                    placeholder = stringResource(R.string.settings_model_profiles_description_placeholder),
                    singleLine = true,
                    enabled = !busy,
                )
            }
        }

        // Purpose bindings
        item("editor-purposes-header") {
            JSectionHeader(stringResource(R.string.settings_model_profiles_purposes_section))
        }
        item("editor-purposes-hint") {
            SettingsCaption(
                stringResource(R.string.settings_model_profiles_purposes_hint),
                Modifier.padding(horizontal = rowPadding, vertical = Tokens.Space.xs),
            )
        }
        val purposeIds = draft.purposes.keys.toList()
        itemsIndexed(purposeIds, key = { _, id -> "editor-purpose-$id" }) { _, id ->
            val entry = draft.purposes.getValue(id)
            val title = profilePurposeLabel(res, id, catalogPurposes)
            val catalogPurpose = catalogPurposes.firstOrNull { it.id == id }
            val isLauncherPurpose = catalogPurpose?.kind == "launcher" ||
                id == "assistant" || id == "agent.new"
            val showPermissionMode = isLauncherPurpose && (
                entry.permissionMode.isNotBlank() ||
                    if (catalogPurpose?.fields != null) catalogPurpose.supports("permission_mode")
                    else hubSupportsPermissionMode
            )
            val modelReq = if (entry.included) {
                profilePurposeModelRequest(id, entry, catalogPurposes, providers, models, providersApi)
            } else null
            ProfilePurposeEditorCard(
                res = res,
                id = id,
                title = title,
                entry = entry,
                catalogPurpose = catalogPurpose,
                providers = providers,
                profile = profile,
                list = modelReq?.let { modelState.lists[it.key] },
                loading = modelReq?.let { modelState.loading[it.key] == true } == true,
                error = modelReq?.let { modelState.errors[it.key] },
                showPermissionMode = showPermissionMode,
                busy = busy,
                onPickProvider = { picker = ProfilePicker.PurposeProvider(id) },
                onPickEffort = { picker = ProfilePicker.PurposeEffort(id) },
                onPickPermissionMode = { picker = ProfilePicker.PurposePermissionMode(id) },
                onPickModelSheet = { picker = ProfilePicker.PurposeModel(id) },
                onRetryModels = modelReq?.let { req ->
                    { val _ = scope.launch { modelState.load(req, models, providersApi, refresh = true) } }
                },
                onUpdate = { transform -> updatePurpose(id, transform) },
            )
        }

        // Agent presets (tiers)
        item("editor-tiers-header") {
            JSectionHeader(
                stringResource(R.string.settings_model_profiles_tiers_count, draft.tiers.size, ModelProfileRules.MAX_MODEL_TIERS),
            )
        }
        item("editor-tiers-hint") {
            SettingsCaption(
                stringResource(R.string.settings_model_profiles_tiers_hint),
                Modifier.padding(horizontal = rowPadding, vertical = Tokens.Space.xs),
            )
        }
        if (draft.tiers.isEmpty()) {
            item("editor-tiers-empty") {
                SettingsCaption(
                    stringResource(R.string.settings_model_profiles_no_tiers),
                    Modifier.padding(horizontal = rowPadding, vertical = Tokens.Space.xs),
                )
            }
        } else {
            itemsIndexed(draft.tiers, key = { _, tier -> "editor-tier-${tier.key}" }) { _, tier ->
                val tierReq = profileTierModelRequest(tier.launcher, catalogPurposes, providers, models, providersApi)
                ProfileTierEditorCard(
                    res = res,
                    tier = tier,
                    providers = providers,
                    list = tierReq?.let { modelState.lists[it.key] },
                    loading = tierReq?.let { modelState.loading[it.key] == true } == true,
                    error = tierReq?.let { modelState.errors[it.key] },
                    showPermissionMode = hubSupportsPermissionMode || tier.permissionMode.isNotBlank(),
                    busy = busy,
                    onPickLauncher = { picker = ProfilePicker.TierLauncher(tier.key) },
                    onPickEffort = { picker = ProfilePicker.TierEffort(tier.key) },
                    onPickSpeed = { picker = ProfilePicker.TierSpeed(tier.key) },
                    onPickPermissionMode = { picker = ProfilePicker.TierPermissionMode(tier.key) },
                    onPickModelSheet = { picker = ProfilePicker.TierModel(tier.key) },
                    onRetryModels = tierReq?.let { req ->
                        { val _ = scope.launch { modelState.load(req, models, providersApi, refresh = true) } }
                    },
                    onUpdate = { transform -> updateTier(tier.key, transform) },
                    onRemove = { draft = draft.copy(tiers = draft.tiers.filterNot { it.key == tier.key }) },
                )
            }
        }
        item("editor-add-tier") {
            JButton(
                text = stringResource(R.string.settings_model_profiles_add_tier),
                onClick = {
                    if (draft.tiers.size < ModelProfileRules.MAX_MODEL_TIERS) {
                        val defaultLauncher = launcherProviders.firstOrNull()?.id?.removePrefix("launcher.") ?: "claude"
                        val key = "new-tier-${++tierCounter}"
                        draft = draft.copy(
                            tiers = draft.tiers + ModelProfileTierDraft(key = key, launcher = defaultLauncher),
                        )
                    }
                },
                modifier = Modifier.fillMaxWidth().padding(top = Tokens.Space.s).testTag("model-profile-add-tier"),
                kind = JButtonKind.Secondary,
                enabled = !busy && draft.tiers.size < ModelProfileRules.MAX_MODEL_TIERS,
            )
        }
    }

    ModelProfilePickerSheets(
        picker = picker,
        profile = profile,
        draft = draft,
        catalogPurposes = catalogPurposes,
        providers = providers,
        launcherProviders = launcherProviders,
        models = models,
        providersApi = providersApi,
        modelState = modelState,
        onUpdatePurpose = ::updatePurpose,
        onUpdateTier = ::updateTier,
        onRefreshModels = { req -> val _ = scope.launch { modelState.load(req, models, providersApi, refresh = true) } },
        onDismiss = { picker = null },
    )
}

@Composable
private fun ModelProfilePickerSheets(
    picker: ProfilePicker?,
    profile: ModelProfile?,
    draft: ModelProfileDraft,
    catalogPurposes: List<ModelPurpose>,
    providers: List<ModelProvider>,
    launcherProviders: List<ModelProvider>,
    models: ModelConfiguration?,
    providersApi: ProviderSetup?,
    modelState: ProfileModelListsState,
    onUpdatePurpose: (String, (ModelProfilePurposeDraft) -> ModelProfilePurposeDraft) -> Unit,
    onUpdateTier: (String, (ModelProfileTierDraft) -> ModelProfileTierDraft) -> Unit,
    onRefreshModels: (ProfileModelRequest) -> Unit,
    onDismiss: () -> Unit,
) {
    val res = LocalResources.current
    when (picker) {
        is ProfilePicker.PurposeProvider -> {
            val purposeId = picker.purposeId
            val current = draft.purposes[purposeId] ?: ModelProfilePurposeDraft()
            val catalogPurpose = catalogPurposes.firstOrNull { it.id == purposeId }
            val candidates = catalogPurpose?.providersFrom(providers) ?: providers.filterNot { it.hidden }
            val actions = listOf(
                JAction(
                    stringResource(R.string.settings_model_profiles_purpose_follow_default),
                    checked = current.provider.isEmpty(),
                    onClick = { onUpdatePurpose(purposeId) { it.copy(provider = "", model = "", effort = "", permissionMode = "", orchestrator = null) } },
                )
            ) + candidates.map { p ->
                JAction(
                    p.displayName,
                    checked = current.provider == p.id,
                    onClick = {
                        onUpdatePurpose(purposeId) {
                            if (it.provider == p.id) it else it.copy(provider = p.id, model = "", effort = "", permissionMode = "", orchestrator = null)
                        }
                    },
                )
            }
            JActionSheet(actions, onDismiss = onDismiss, title = stringResource(R.string.settings_src_model_provider))
        }
        is ProfilePicker.PurposeEffort -> {
            val purposeId = picker.purposeId
            val current = draft.purposes[purposeId] ?: ModelProfilePurposeDraft()
            val req = profilePurposeModelRequest(purposeId, current, catalogPurposes, providers, models, providersApi)
            val list = req?.let { modelState.lists[it.key] }
            val catalogPurpose = catalogPurposes.firstOrNull { it.id == purposeId }
            val profileResolved = profile?.purposesResolved?.get(purposeId)
            val providerId = current.provider.trim().ifEmpty {
                catalogPurpose?.effective?.provider.orEmpty().ifEmpty { profileResolved?.provider.orEmpty() }
            }
            val resolvedBinding = profileResolved ?: catalogPurpose?.effectiveResolved
            val effectiveModelId = current.model.trim().ifEmpty {
                resolvedBinding?.model ?: catalogPurpose?.effective?.model.orEmpty()
            }
            val resolvedEfforts = resolvedBinding?.takeIf { it.provider == providerId && it.model == effectiveModelId }?.modelEfforts
            val binding = ModelVariantGroups.launcherBindingState(
                models = list?.models.orEmpty(),
                model = current.model,
                effort = current.effort,
                followedModel = resolvedBinding?.model ?: catalogPurpose?.effective?.model.orEmpty(),
                followedEffort = resolvedBinding?.effort ?: catalogPurpose?.effective?.effort.orEmpty(),
                allowed = ModelProfileRules.EFFORT_LEVELS,
                effortRule = list?.effortRule,
            )
            val efforts = if (binding.folded) {
                binding.choices
            } else {
                profilePickerEffortLevels(
                    providerId = providerId,
                    providers = providers,
                    modelId = effectiveModelId,
                    models = list?.models.orEmpty(),
                    resolvedEfforts = resolvedEfforts,
                    currentEffort = current.effort,
                    purposeKind = profilePurposeKind(purposeId, catalogPurpose),
                )
            }
            val savedEffortBlank = profile?.purposes?.get(purposeId)?.effort.isNullOrBlank()
            val sameProviderAndModel = current.provider.trim() == (profile?.purposes?.get(purposeId)?.provider.orEmpty()) &&
                current.model.trim() == (profile?.purposes?.get(purposeId)?.model.orEmpty())
            val defaultEffort = if (binding.folded) {
                binding.defaultEffort
            } else {
                resolvedDefaultEffort(
                    modelId = effectiveModelId,
                    models = list?.models.orEmpty(),
                    resolved = if (savedEffortBlank && sameProviderAndModel) profileResolved else catalogPurpose?.effectiveResolved?.takeIf {
                        catalogPurpose.override.effort.isNullOrBlank() && current.provider.isEmpty() && current.model.isEmpty()
                    },
                    localDefault = list?.localDefault,
                )
            }
            val actions = listOf(
                JAction(
                    followDefaultEffortLabel(
                        res,
                        defaultEffort,
                        baseResId = R.string.settings_model_profiles_purpose_follow_default,
                        formattedResId = R.string.settings_model_profiles_purpose_follow_default_value,
                    ),
                    checked = binding.value.isEmpty(),
                    onClick = {
                        val patch = binding.pickEffort("")
                        onUpdatePurpose(purposeId) { it.copy(model = patch.model ?: it.model, effort = patch.effort ?: "") }
                    },
                )
            ) + efforts.map { level ->
                JAction(
                    effortDisplayLabel(res, level),
                    checked = binding.value == level,
                    onClick = {
                        val patch = binding.pickEffort(level)
                        onUpdatePurpose(purposeId) { it.copy(model = patch.model ?: it.model, effort = patch.effort ?: level) }
                    },
                )
            }
            JActionSheet(actions, onDismiss = onDismiss, title = stringResource(R.string.settings_src_model_effort))
        }
        is ProfilePicker.PurposePermissionMode -> {
            val purposeId = picker.purposeId
            val current = draft.purposes[purposeId] ?: ModelProfilePurposeDraft()
            val actions = listOf(
                JAction(
                    stringResource(R.string.settings_model_profiles_purpose_follow_default),
                    checked = current.permissionMode.isEmpty(),
                    onClick = { onUpdatePurpose(purposeId) { it.copy(permissionMode = "") } },
                )
            ) + ModelProfileRules.PERMISSION_MODES.map { mode ->
                JAction(
                    permissionModeDisplayLabel(res, mode),
                    checked = current.permissionMode == mode,
                    onClick = { onUpdatePurpose(purposeId) { it.copy(permissionMode = mode) } },
                )
            }
            JActionSheet(actions, onDismiss = onDismiss, title = stringResource(R.string.settings_model_profiles_permission_mode))
        }
        is ProfilePicker.TierLauncher -> {
            val tierKey = picker.tierKey
            val current = draft.tiers.firstOrNull { it.key == tierKey }
            val launcherNames = buildList {
                launcherProviders.forEach { add(it.id.removePrefix("launcher.") to it.displayName) }
                if (none { it.first == "claude" }) add("claude" to "Claude Code")
                if (current != null && current.launcher.isNotBlank() && none { it.first == current.launcher }) {
                    add(current.launcher to current.launcher)
                }
            }
            val actions = launcherNames.map { (id, label) ->
                JAction(
                    label,
                    checked = current?.launcher == id,
                    onClick = {
                        onUpdateTier(tierKey) {
                            if (it.launcher == id) it else it.copy(launcher = id, model = "", effort = "", permissionMode = "", orchestrator = null)
                        }
                    },
                )
            }
            JActionSheet(actions, onDismiss = onDismiss, title = stringResource(R.string.settings_model_profiles_tier_launcher))
        }
        is ProfilePicker.TierEffort -> {
            val tierKey = picker.tierKey
            val current = draft.tiers.firstOrNull { it.key == tierKey }
            val tierName = current?.name?.trim().orEmpty().ifEmpty { current?.originalName.orEmpty() }
            val req = current?.let { profileTierModelRequest(it.launcher, catalogPurposes, providers, models, providersApi) }
            val list = req?.let { modelState.lists[it.key] }
            val resolvedBinding = tierName.takeIf(String::isNotEmpty)?.let { profile?.tiersResolved?.get(it) }
            val providerId = "launcher.${current?.launcher?.trim().orEmpty()}"
            val effectiveModelId = current?.model?.trim().orEmpty().ifEmpty {
                resolvedBinding?.model.orEmpty()
            }
            val resolvedEfforts = resolvedBinding?.takeIf { it.provider == providerId && it.model == effectiveModelId }?.modelEfforts
            val binding = ModelVariantGroups.launcherBindingState(
                models = list?.models.orEmpty(),
                model = current?.model.orEmpty(),
                effort = current?.effort.orEmpty(),
                followedModel = resolvedBinding?.model.orEmpty(),
                followedEffort = resolvedBinding?.effort.orEmpty(),
                allowed = ModelProfileRules.EFFORT_LEVELS,
                effortRule = list?.effortRule,
            )
            val efforts = if (binding.folded) {
                binding.choices
            } else {
                profilePickerEffortLevels(
                    providerId = providerId,
                    providers = providers,
                    modelId = effectiveModelId,
                    models = list?.models.orEmpty(),
                    resolvedEfforts = resolvedEfforts,
                    currentEffort = current?.effort,
                )
            }
            val savedTierEffortBlank = tierName.takeIf(String::isNotEmpty)?.let { profile?.tiers?.get(it)?.effort.isNullOrBlank() } ?: true
            val defaultEffort = if (binding.folded) {
                binding.defaultEffort
            } else {
                resolvedDefaultEffort(
                    modelId = effectiveModelId,
                    models = list?.models.orEmpty(),
                    resolved = resolvedBinding?.takeIf { savedTierEffortBlank && current?.model.orEmpty() == resolvedBinding.model.orEmpty() },
                    localDefault = list?.localDefault,
                )
            }
            val actions = listOf(
                JAction(
                    followDefaultEffortLabel(
                        res,
                        defaultEffort,
                        baseResId = R.string.settings_model_profiles_purpose_follow_default,
                        formattedResId = R.string.settings_model_profiles_purpose_follow_default_value,
                    ),
                    checked = binding.value.isEmpty(),
                    onClick = {
                        val patch = binding.pickEffort("")
                        onUpdateTier(tierKey) { it.copy(model = patch.model ?: it.model, effort = patch.effort ?: "") }
                    },
                )
            ) + efforts.map { level ->
                JAction(
                    effortDisplayLabel(res, level),
                    checked = binding.value == level,
                    onClick = {
                        val patch = binding.pickEffort(level)
                        onUpdateTier(tierKey) { it.copy(model = patch.model ?: it.model, effort = patch.effort ?: level) }
                    },
                )
            }
            JActionSheet(actions, onDismiss = onDismiss, title = stringResource(R.string.settings_src_model_effort))
        }
        is ProfilePicker.TierSpeed -> {
            val tierKey = picker.tierKey
            val current = draft.tiers.firstOrNull { it.key == tierKey }
            val actions = ModelProfileRules.TIER_SPEEDS.map { speed ->
                JAction(
                    tierSpeedDisplayLabel(res, speed),
                    checked = (current?.speed.orEmpty().let { if (it == "standard") "" else it }) == speed,
                    onClick = { onUpdateTier(tierKey) { it.copy(speed = speed) } },
                )
            }
            JActionSheet(actions, onDismiss = onDismiss, title = stringResource(R.string.settings_model_profiles_tier_speed))
        }
        is ProfilePicker.TierPermissionMode -> {
            val tierKey = picker.tierKey
            val current = draft.tiers.firstOrNull { it.key == tierKey }
            val actions = listOf(
                JAction(
                    stringResource(R.string.settings_model_profiles_purpose_follow_default),
                    checked = current?.permissionMode.isNullOrEmpty(),
                    onClick = { onUpdateTier(tierKey) { it.copy(permissionMode = "") } },
                )
            ) + ModelProfileRules.PERMISSION_MODES.map { mode ->
                JAction(
                    permissionModeDisplayLabel(res, mode),
                    checked = current?.permissionMode == mode,
                    onClick = { onUpdateTier(tierKey) { it.copy(permissionMode = mode) } },
                )
            }
            JActionSheet(actions, onDismiss = onDismiss, title = stringResource(R.string.settings_model_profiles_permission_mode))
        }
        is ProfilePicker.PurposeModel -> {
            val purposeId = picker.purposeId
            val current = draft.purposes[purposeId] ?: ModelProfilePurposeDraft()
            val req = profilePurposeModelRequest(purposeId, current, catalogPurposes, providers, models, providersApi)
            val list = req?.let { modelState.lists[it.key] }
            if (req != null && list != null && list.locked == null) {
                val catalogPurpose = catalogPurposes.firstOrNull { it.id == purposeId }
                val inherited = if (current.provider.isEmpty()) catalogPurpose?.effective?.model.orEmpty()
                else providers.firstOrNull { it.id == current.provider }?.model.orEmpty()
                ProfileModelSheet(
                    req = req,
                    providerName = providers.firstOrNull { it.id == req.providerId }?.displayName ?: req.providerId,
                    list = list,
                    selected = current.model,
                    inheritedModel = inherited,
                    inherit = current.provider.isEmpty(),
                    loading = modelState.loading[req.key] == true,
                    error = modelState.errors[req.key],
                    onPick = { picked ->
                        onUpdatePurpose(purposeId) { prev ->
                            val fallbackModel = inherited.ifEmpty {
                                list.localDefault?.model ?: list.models.firstOrNull { it.isDefault }?.id.orEmpty()
                            }
                            val effectiveModel = picked.ifEmpty { fallbackModel }
                            val isOrch = isOrchestratorModelForProvider(
                                effectiveModel,
                                prev.provider.ifEmpty { catalogPurpose?.effective?.provider },
                                providers,
                            )
                            if (isOrch) {
                                prev.copy(model = picked, effort = "", orchestrator = prev.orchestrator)
                            } else if (picked.isBlank()) {
                                prev.copy(model = "", orchestrator = null)
                            } else {
                                val binding = ModelVariantGroups.launcherBindingState(
                                    models = list.models,
                                    model = prev.model,
                                    effort = prev.effort,
                                    followedModel = inherited,
                                    allowed = ModelProfileRules.EFFORT_LEVELS,
                                    effortRule = list.effortRule,
                                )
                                val patch = binding.pickModel(picked)
                                prev.copy(
                                    model = patch.model ?: picked,
                                    effort = patch.effort ?: prev.effort,
                                    orchestrator = null,
                                )
                            }
                        }
                    },
                    onRefresh = { onRefreshModels(req) },
                    onDismiss = onDismiss,
                )
            }
        }
        is ProfilePicker.TierModel -> {
            val tierKey = picker.tierKey
            val current = draft.tiers.firstOrNull { it.key == tierKey }
            val req = current?.let { profileTierModelRequest(it.launcher, catalogPurposes, providers, models, providersApi) }
            val list = req?.let { modelState.lists[it.key] }
            if (current != null && req != null && list != null && list.locked == null) {
                val inherited = providers.firstOrNull { it.id == req.providerId }?.model.orEmpty()
                ProfileModelSheet(
                    req = req,
                    providerName = providers.firstOrNull { it.id == req.providerId }?.displayName ?: current.launcher,
                    list = list,
                    selected = current.model,
                    inheritedModel = inherited,
                    inherit = false,
                    loading = modelState.loading[req.key] == true,
                    error = modelState.errors[req.key],
                    onPick = { picked ->
                        onUpdateTier(tierKey) { prev ->
                            val fallbackModel = inherited.ifEmpty {
                                list.localDefault?.model ?: list.models.firstOrNull { it.isDefault }?.id.orEmpty()
                            }
                            val effectiveModel = picked.ifEmpty { fallbackModel }
                            val isOrch = isOrchestratorModelForProvider(effectiveModel, "launcher.${prev.launcher}", providers)
                            if (isOrch) {
                                prev.copy(model = picked, effort = "", orchestrator = prev.orchestrator)
                            } else if (picked.isBlank()) {
                                prev.copy(model = "", orchestrator = null)
                            } else {
                                val binding = ModelVariantGroups.launcherBindingState(
                                    models = list.models,
                                    model = prev.model,
                                    effort = prev.effort,
                                    followedModel = inherited,
                                    allowed = ModelProfileRules.EFFORT_LEVELS,
                                    effortRule = list.effortRule,
                                )
                                val patch = binding.pickModel(picked)
                                prev.copy(
                                    model = patch.model ?: picked,
                                    effort = patch.effort ?: prev.effort,
                                    orchestrator = null,
                                )
                            }
                        }
                    },
                    onRefresh = { onRefreshModels(req) },
                    onDismiss = onDismiss,
                )
            }
        }
        null -> Unit
    }
}

@Composable
private fun ProfilePurposeEditorCard(
    res: Resources,
    id: String,
    title: String,
    entry: ModelProfilePurposeDraft,
    catalogPurpose: ModelPurpose?,
    providers: List<ModelProvider>,
    profile: ModelProfile,
    list: ProviderModels?,
    loading: Boolean,
    error: UiText?,
    showPermissionMode: Boolean,
    busy: Boolean,
    onPickProvider: () -> Unit,
    onPickEffort: () -> Unit,
    onPickPermissionMode: () -> Unit,
    onPickModelSheet: () -> Unit,
    onRetryModels: (() -> Unit)?,
    onUpdate: ((ModelProfilePurposeDraft) -> ModelProfilePurposeDraft) -> Unit,
) {
    Column(Modifier.padding(top = Tokens.Space.s), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
        JGroupItem(GroupPosition.Single) {
            JSwitchRow(
                title = title,
                checked = entry.included,
                onCheckedChange = { checked -> onUpdate { it.copy(included = checked) } },
                subtitle = if (entry.included) stringResource(R.string.settings_model_profiles_purpose_included)
                else stringResource(R.string.settings_model_profiles_purpose_unchanged),
                enabled = !busy,
            )
        }
        if (entry.included) {
            val providerId = entry.provider.trim().ifEmpty { catalogPurpose?.effective?.provider.orEmpty() }
            val providerObj = providers.firstOrNull { it.id == providerId }
            val inheritedModel = if (entry.provider.isEmpty()) catalogPurpose?.effective?.model.orEmpty()
            else providerObj?.model.orEmpty()
            val resolvedInherited = if (entry.provider.isEmpty()) {
                catalogPurpose?.effectiveResolved?.model?.takeIf(String::isNotBlank) ?: inheritedModel
            } else inheritedModel
            val activeModelId = entry.model.trim().ifEmpty {
                resolvedInherited.ifEmpty { list?.localDefault?.model ?: list?.models?.firstOrNull { it.isDefault }?.id.orEmpty() }
            }
            val isOrch = isAgyProviderId(providerId, providers) && (
                OrchestratorModelLogic.isOrchestratorModelId(activeModelId) ||
                    OrchestratorModelLogic.isOrchestratorModelRow(findAgentModel(activeModelId, list?.models.orEmpty()))
                )
            val providerLabel = entry.provider.takeIf(String::isNotBlank)?.let { pid ->
                providers.firstOrNull { it.id == pid }?.displayName ?: pid
            } ?: stringResource(R.string.settings_model_profiles_purpose_follow_default)
            val purposeBinding = ModelVariantGroups.launcherBindingState(
                models = list?.models.orEmpty(),
                model = entry.model,
                effort = entry.effort,
                followedModel = resolvedInherited,
                allowed = ModelProfileRules.EFFORT_LEVELS,
                effortRule = list?.effortRule,
            )
            val effortLabel = purposeBinding.value.takeIf(String::isNotBlank)?.let { effortDisplayLabel(res, it) }
                ?: stringResource(R.string.settings_model_profiles_purpose_follow_default)
            val modeLabel = entry.permissionMode.takeIf(String::isNotBlank)?.let { permissionModeDisplayLabel(res, it) }
                ?: stringResource(R.string.settings_model_profiles_purpose_follow_default)
            data class ActionRow(val title: String, val value: String, val tag: String? = null, val onClick: () -> Unit)
            val rows = buildList {
                add(ActionRow(stringResource(R.string.settings_src_model_provider), providerLabel, null, onPickProvider))
                if (!isOrch) add(ActionRow(stringResource(R.string.settings_src_model_effort), effortLabel, null, onPickEffort))
                if (showPermissionMode) {
                    add(ActionRow(stringResource(R.string.settings_model_profiles_permission_mode), modeLabel, "purpose-permission-mode-$id", onPickPermissionMode))
                }
            }
            rows.forEachIndexed { index, row ->
                JGroupItem(GroupPosition.of(index, rows.size)) {
                    JRow(
                        title = row.title,
                        value = row.value,
                        modifier = row.tag?.let { Modifier.testTag(it) } ?: Modifier,
                        enabled = !busy,
                        onClick = row.onClick,
                    )
                }
            }
            ProfileModelField(
                value = entry.model,
                resolvedModelId = purposeBinding.model.ifBlank { entry.model },
                inheritedModel = inheritedModel,
                defaultLabel = stringResource(R.string.settings_model_profiles_purpose_follow_default),
                providerName = providerObj?.displayName ?: providerId,
                list = list,
                loading = loading,
                error = error,
                enabled = !busy,
                testTagPrefix = "purpose-model-$id",
                onPickSheet = onPickModelSheet,
                onChange = { value -> onUpdate { it.copy(model = value) } },
                onRetry = onRetryModels,
            )
            if (isOrch) {
                val profileResolved = profile.purposesResolved[id]
                val inheritedOrch = if (entry.model.trim().isEmpty()) {
                    profileResolved?.orchestrator ?: catalogPurpose?.effectiveResolved?.orchestrator ?: catalogPurpose?.effective?.orchestrator
                } else null
                val defaults = OrchestratorModelLogic.resolveRoleDefaults(
                    modelId = activeModelId,
                    models = list?.models.orEmpty(),
                    inherited = inheritedOrch,
                    localDefault = list?.localDefault?.takeIf { entry.model.trim().isEmpty() },
                )
                OrchestratorPickerSection(
                    config = entry.orchestrator,
                    models = list?.models.orEmpty(),
                    modifier = Modifier.padding(top = Tokens.Space.xs),
                    defaultPlanner = defaults?.planner,
                    defaultExecutor = defaults?.executor,
                    enabled = !busy,
                    testTagPrefix = "purpose-orchestrator-$id",
                    onChange = { next -> onUpdate { it.copy(orchestrator = next) } },
                )
            }
        }
    }
}

@Composable
private fun ProfileTierEditorCard(
    res: Resources,
    tier: ModelProfileTierDraft,
    providers: List<ModelProvider>,
    list: ProviderModels?,
    loading: Boolean,
    error: UiText?,
    showPermissionMode: Boolean,
    busy: Boolean,
    onPickLauncher: () -> Unit,
    onPickEffort: () -> Unit,
    onPickSpeed: () -> Unit,
    onPickPermissionMode: () -> Unit,
    onPickModelSheet: () -> Unit,
    onRetryModels: (() -> Unit)?,
    onUpdate: ((ModelProfileTierDraft) -> ModelProfileTierDraft) -> Unit,
    onRemove: () -> Unit,
) {
    val tierProviderId = "launcher.${tier.launcher.trim()}"
    val tierProvider = providers.firstOrNull { it.id == tierProviderId }
    val inheritedModel = tierProvider?.model.orEmpty()
    val activeModelId = tier.model.trim().ifEmpty {
        list?.localDefault?.model ?: list?.models?.firstOrNull { it.isDefault }?.id ?: inheritedModel
    }
    val isOrch = isAgyProviderId(tierProviderId, providers) && (
        OrchestratorModelLogic.isOrchestratorModelId(activeModelId) ||
            OrchestratorModelLogic.isOrchestratorModelRow(findAgentModel(activeModelId, list?.models.orEmpty()))
        )
    val launcherLabel = tier.launcher.takeIf(String::isNotBlank)?.let { l ->
        providers.firstOrNull { it.id == "launcher.$l" }?.displayName ?: l
    } ?: stringResource(R.string.settings_model_profiles_tier_launcher_placeholder)
    val tierBinding = ModelVariantGroups.launcherBindingState(
        models = list?.models.orEmpty(),
        model = tier.model,
        effort = tier.effort,
        followedModel = inheritedModel,
        allowed = ModelProfileRules.EFFORT_LEVELS,
        effortRule = list?.effortRule,
    )
    val effortLabel = tierBinding.value.takeIf(String::isNotBlank)?.let { effortDisplayLabel(res, it) }
        ?: stringResource(R.string.settings_model_profiles_purpose_follow_default)
    val speedLabel = tierSpeedDisplayLabel(res, tier.speed)
    val modeLabel = tier.permissionMode.takeIf(String::isNotBlank)?.let { permissionModeDisplayLabel(res, it) }
        ?: stringResource(R.string.settings_model_profiles_purpose_follow_default)
    data class TierActionRow(val title: String, val value: String, val tag: String? = null, val onClick: () -> Unit)
    val rows = buildList {
        add(TierActionRow(stringResource(R.string.settings_model_profiles_tier_launcher), launcherLabel, null, onPickLauncher))
        if (!isOrch) add(TierActionRow(stringResource(R.string.settings_src_model_effort), effortLabel, null, onPickEffort))
        add(TierActionRow(stringResource(R.string.settings_model_profiles_tier_speed), speedLabel, null, onPickSpeed))
        if (showPermissionMode) {
            add(TierActionRow(stringResource(R.string.settings_model_profiles_permission_mode), modeLabel, "tier-permission-mode-${tier.key}", onPickPermissionMode))
        }
    }
    Column(Modifier.padding(top = Tokens.Space.m), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
        JTextField(
            value = tier.name,
            onValueChange = { value -> onUpdate { it.copy(name = value) } },
            modifier = Modifier.fillMaxWidth().testTag("tier-name-${tier.key}"),
            label = stringResource(R.string.settings_model_profiles_tier_name),
            placeholder = stringResource(R.string.settings_model_profiles_tier_name_placeholder),
            singleLine = true,
            enabled = !busy,
        )
        rows.forEachIndexed { index, row ->
            JGroupItem(GroupPosition.of(index, rows.size)) {
                JRow(
                    title = row.title,
                    value = row.value,
                    modifier = row.tag?.let { Modifier.testTag(it) } ?: Modifier,
                    enabled = !busy,
                    onClick = row.onClick,
                )
            }
        }
        ProfileModelField(
            value = tier.model,
            resolvedModelId = tierBinding.model.ifBlank { tier.model },
            inheritedModel = inheritedModel,
            defaultLabel = stringResource(R.string.settings_src_model_provider_default),
            providerName = tierProvider?.displayName ?: tier.launcher,
            list = list,
            loading = loading,
            error = error,
            enabled = !busy,
            testTagPrefix = "tier-model-${tier.key}",
            onPickSheet = onPickModelSheet,
            onChange = { value -> onUpdate { it.copy(model = value) } },
            onRetry = onRetryModels,
        )
        if (isOrch) {
            val defaults = OrchestratorModelLogic.resolveRoleDefaults(
                modelId = activeModelId,
                models = list?.models.orEmpty(),
                localDefault = list?.localDefault?.takeIf { tier.model.trim().isEmpty() },
            )
            OrchestratorPickerSection(
                config = tier.orchestrator,
                models = list?.models.orEmpty(),
                modifier = Modifier.padding(top = Tokens.Space.xs),
                defaultPlanner = defaults?.planner,
                defaultExecutor = defaults?.executor,
                enabled = !busy,
                testTagPrefix = "tier-orchestrator-${tier.key}",
                onChange = { next -> onUpdate { it.copy(orchestrator = next) } },
            )
        }
        JTextField(
            value = tier.description,
            onValueChange = { value -> onUpdate { it.copy(description = value) } },
            modifier = Modifier.fillMaxWidth(),
            label = stringResource(R.string.settings_model_profiles_tier_description),
            placeholder = stringResource(R.string.settings_model_profiles_tier_description_placeholder),
            singleLine = true,
            enabled = !busy,
        )
        JButton(
            text = stringResource(R.string.settings_model_profiles_remove),
            onClick = onRemove,
            kind = JButtonKind.Secondary,
            size = JButtonSize.Small,
            enabled = !busy,
        )
    }
}

@Composable
internal fun ProfileModelField(
    value: String,
    inheritedModel: String,
    defaultLabel: String,
    providerName: String,
    list: ProviderModels?,
    loading: Boolean,
    error: UiText?,
    enabled: Boolean,
    testTagPrefix: String,
    onPickSheet: () -> Unit,
    onChange: (String) -> Unit,
    onRetry: (() -> Unit)?,
    resolvedModelId: String = value,
) {
    if (list?.locked != null) {
        JGroupItem(GroupPosition.Single, Modifier.padding(top = Tokens.Space.xs)) {
            JRow(
                title = stringResource(R.string.settings_src_model_model),
                value = value.ifEmpty { defaultLabel },
                subtitle = list.locked,
                subtitleLines = 3,
                enabled = false,
                chevron = false,
                trailing = { JIcon(PersonaIcons.locked, stringResource(R.string.settings_src_model_locked), tint = PersonaTheme.palette.ink3) },
            )
        }
    } else if (list != null && list.models.isNotEmpty()) {
        val foldedModels = ModelVariantGroups.foldLauncherModels(list.models)
        val picked = if (value.isNotEmpty()) ModelVariantGroups.exactModelMatch(foldedModels, value) else null
        val foldedPicked = picked != null && ModelVariantGroups.isFoldedLauncherModel(picked)
        val defaultDetail = inheritedModel.takeIf(String::isNotBlank)
            ?: list.models.firstOrNull { it.isDefault }?.let { it.resolved?.takeIf(String::isNotBlank) ?: it.label }
        JGroupItem(GroupPosition.Single, Modifier.padding(top = Tokens.Space.xs)) {
            JRow(
                title = stringResource(R.string.settings_src_model_model),
                value = picked?.label ?: value.ifEmpty { defaultLabel },
                subtitle = when {
                    foldedPicked -> resolvedModelId.ifBlank { value }
                    picked != null -> picked.detailLine()
                    value.isNotEmpty() -> stringResource(R.string.settings_src_model_not_listed)
                    else -> defaultDetail
                },
                modifier = Modifier.testTag("$testTagPrefix-picker"),
                enabled = enabled,
                onClick = onPickSheet,
                trailing = if (loading) ({ JSpinner() }) else null,
            )
        }
    } else if (loading) {
        JGroupItem(GroupPosition.Single, Modifier.padding(top = Tokens.Space.xs)) {
            JRow(
                title = stringResource(R.string.settings_src_model_model),
                subtitle = stringResource(R.string.settings_src_model_list_loading, providerName),
                chevron = false,
                trailing = { JSpinner() },
            )
        }
    } else {
        JTextField(
            value = value,
            onValueChange = onChange,
            modifier = Modifier.fillMaxWidth().padding(top = Tokens.Space.xs).testTag(testTagPrefix),
            label = stringResource(R.string.settings_src_model_model),
            placeholder = defaultLabel,
            singleLine = true,
            enabled = enabled,
        )
        if (value.trim().let { it.isNotEmpty() && ModelPanel.typedModelId(it) == null }) {
            ModelIdValidationNotice(
                suggestion = ModelPanel.suggestModelId(value, list?.models.orEmpty()),
                enabled = enabled,
                onUseSuggestion = onChange,
            )
        }
        if (error != null && onRetry != null) {
            Row(Modifier.fillMaxWidth().padding(top = Tokens.Space.xs), verticalAlignment = Alignment.CenterVertically) {
                JInlineStatus(stringResource(R.string.settings_src_model_list_failed, error.text()), Modifier.weight(1f), tone = InlineTone.Failed)
                JButton(stringResource(R.string.settings_src_retry), onRetry, enabled = enabled, kind = JButtonKind.Secondary, size = JButtonSize.Small)
            }
        }
    }
}

@Composable
private fun ProfileModelSheet(
    req: ProfileModelRequest,
    providerName: String,
    list: ProviderModels,
    selected: String,
    inheritedModel: String,
    inherit: Boolean,
    loading: Boolean,
    error: UiText?,
    onPick: (String) -> Unit,
    onRefresh: () -> Unit,
    onDismiss: () -> Unit,
) {
    val machine = list.machine.ifBlank { null }
    val defaultDetail = inheritedModel.takeIf(String::isNotBlank)
        ?: list.models.firstOrNull { it.isDefault }?.let { it.resolved?.takeIf(String::isNotBlank) ?: it.label }
    JModelSheet(
        note = when {
            req.isApi -> stringResource(R.string.settings_src_model_sheet_note_api, providerName)
            machine == null && inherit -> stringResource(R.string.settings_src_model_sheet_note_inherit, providerName)
            machine == null -> stringResource(R.string.settings_src_model_sheet_note_default, providerName)
            inherit -> stringResource(R.string.settings_src_model_sheet_note_inherit_from, providerName, machine)
            else -> stringResource(R.string.settings_src_model_sheet_note_default_from, providerName, machine)
        },
        models = list.models,
        selected = selected,
        defaultDetail = defaultDetail,
        loading = loading,
        error = error?.text(),
        onPick = onPick,
        onRefresh = onRefresh,
        onDismiss = onDismiss,
        custom = true,
        acceptsCustomId = { ModelPanel.typedModelId(it) != null },
        suggestCustomId = { ModelPanel.suggestModelId(it, list.models) },
        foldVariants = true,
    )
}
