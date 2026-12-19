package persona.feature.settings

import android.content.res.Resources
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.withStyle
import kotlinx.coroutines.launch
import persona.core.contracts.api.*
import persona.core.designsystem.*
import persona.core.designsystem.icons.PersonaIcons

private fun overviewSlotTitleRes(slot: EffectiveOverviewSlot): Int = when (slot) {
    EffectiveOverviewSlot.MainChat -> R.string.settings_src_model_overview_main_chat
    EffectiveOverviewSlot.Scheduled -> R.string.settings_src_model_overview_scheduled
    EffectiveOverviewSlot.NewAgent -> R.string.settings_src_model_overview_new_agent
    EffectiveOverviewSlot.Background -> R.string.settings_src_model_overview_background
}

private fun overviewSlotTag(slot: EffectiveOverviewSlot): String = when (slot) {
    EffectiveOverviewSlot.MainChat -> "main_chat"
    EffectiveOverviewSlot.Scheduled -> "scheduled"
    EffectiveOverviewSlot.NewAgent -> "new_agent"
    EffectiveOverviewSlot.Background -> "background"
}

internal fun LazyListScope.effectiveOverviewSection(
    res: Resources,
    catalog: ModelCatalog,
    activeProfile: ModelProfile?,
    roleDispatchSupported: Boolean,
    resettingPurposeId: String?,
    onResetOverride: (ModelPurpose) -> Unit,
) {
    val entries = effectiveOverviewItems(res, catalog.purposes, catalog.providers)
        .filter { !roleDispatchSupported || it.slot != EffectiveOverviewSlot.NewAgent }
    val presetNames = activeProfile?.tiers?.keys?.sorted().orEmpty()
    val presetsSummary = when {
        activeProfile == null -> res.getString(R.string.settings_model_profiles_none_active)
        presetNames.isEmpty() -> res.getString(R.string.settings_model_profiles_no_tiers)
        else -> "${activeProfile.displayName} · ${presetNames.joinToString(" · ")}"
    }

    item("overview-header") {
        JSectionHeader(stringResource(R.string.settings_src_model_overview_title))
    }
    item("overview-card") {
        JCard(Modifier.testTag("model-effective-overview")) {
            Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                entries.forEach { entry ->
                    val slotTitle = stringResource(overviewSlotTitleRes(entry.slot))
                    val summaryLine = buildAnnotatedString {
                        withStyle(SpanStyle(fontWeight = FontWeight.SemiBold, color = PersonaTheme.palette.ink)) {
                            append(slotTitle)
                        }
                        append(" · ")
                        append(entry.resolvedText.ifEmpty { stringResource(R.string.settings_src_state_not_configured) })
                    }
                    // The reset button sits under the text, not beside it: its label never wraps and can be as wide
                    // as the card, and a Row measures it first and leaves the text a one-character column.
                    Column(
                        modifier = Modifier.fillMaxWidth().testTag("overview-slot-${overviewSlotTag(entry.slot)}"),
                        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    ) {
                        Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
                            Text(
                                text = summaryLine,
                                style = PersonaTheme.type.callout,
                                color = PersonaTheme.palette.ink2,
                            )
                            entry.originLabel?.let { origin ->
                                Text(
                                    text = origin,
                                    style = PersonaTheme.type.caption,
                                    color = PersonaTheme.palette.ink3,
                                )
                            }
                            if (entry.pinned) {
                                Text(
                                    text = stringResource(R.string.settings_src_model_pinned_badge),
                                    style = PersonaTheme.type.caption,
                                    color = PersonaTheme.palette.accent,
                                )
                            }
                        }
                        val pinnedPurpose = entry.purpose?.takeIf { entry.pinned }
                        if (pinnedPurpose != null) {
                            JButton(
                                text = followTargetLabel(res, pinnedPurpose, catalog.purposes, activeProfile?.displayName),
                                onClick = { onResetOverride(pinnedPurpose) },
                                modifier = Modifier.testTag("overview-reset-${pinnedPurpose.id}"),
                                kind = JButtonKind.Quiet,
                                size = JButtonSize.Small,
                                loading = resettingPurposeId == pinnedPurpose.id,
                                enabled = resettingPurposeId == null,
                            )
                        }
                    }
                    JDivider()
                }
                val presetsLine = buildAnnotatedString {
                    withStyle(SpanStyle(fontWeight = FontWeight.SemiBold, color = PersonaTheme.palette.ink)) {
                        append(stringResource(R.string.settings_src_model_overview_presets))
                    }
                    append(" · ")
                    append(presetsSummary)
                }
                Text(
                    text = presetsLine,
                    style = PersonaTheme.type.callout,
                    color = PersonaTheme.palette.ink2,
                    modifier = Modifier.fillMaxWidth().testTag("overview-slot-presets"),
                )
            }
        }
    }
}

@Composable
internal fun ModelProfileFlowHost(
    profilesModel: ModelProfilesModel,
    catalogModel: ModelCatalogModel,
    profilesState: ModelProfilesState,
    catalog: ModelCatalog?,
    scopedModels: ModelConfiguration,
    scopedProviders: ProviderSetup?,
    owner: String,
    creatingProfile: Boolean,
    onCloseCreate: () -> Unit,
    selectedProfileId: String?,
    onClearSelected: () -> Unit,
) {
    val scope = rememberCoroutineScope()
    val feedback = LocalAppFeedback.current
    val res = LocalResources.current
    var editingProfile by rememberSaveable(owner, selectedProfileId) { mutableStateOf(false) }
    var confirmingApply by rememberSaveable(owner, selectedProfileId) { mutableStateOf(false) }
    var editRevision by rememberSaveable(owner, selectedProfileId) { mutableLongStateOf(0L) }
    var editSyncKey by rememberSaveable(owner, selectedProfileId) { mutableIntStateOf(0) }

    val view = profilesState.view
    if (creatingProfile) {
        CreateModelProfilePage(
            existingIds = view?.profiles?.map { it.id }.orEmpty(),
            busyAction = profilesState.busyAction,
            error = profilesState.actionError ?: profilesState.error,
            conflict = profilesState.conflict,
            onCreate = { id, name, description ->
                val _ = scope.launch {
                    if (profilesModel.create(id, name, description)) {
                        onCloseCreate()
                        feedback?.notice(res.getString(R.string.settings_model_profiles_created, name))
                        catalogModel.load()
                    }
                }
            },
            onReload = {
                val _ = scope.launch {
                    profilesModel.clearErrors()
                    val _ = profilesModel.load()
                }
            },
            onBack = {
                if (!profilesState.busy) {
                    profilesModel.clearErrors()
                    onCloseCreate()
                }
            },
        )
        return
    }

    val selectedProfile = selectedProfileId?.let { id -> view?.profiles?.firstOrNull { it.id == id } } ?: return
    val activeProfile = view?.active?.takeIf(String::isNotBlank)?.let { activeId ->
        view.profiles.firstOrNull { it.id == activeId }
    }

    when {
        editingProfile -> ModelProfileEditorPage(
            profile = selectedProfile,
            revision = editRevision,
            syncKey = editSyncKey,
            catalog = catalog,
            busyAction = profilesState.busyAction,
            error = profilesState.actionError ?: profilesState.error,
            conflict = profilesState.conflict,
            onSave = { input ->
                val _ = scope.launch {
                    if (profilesModel.save(selectedProfile.id, input)) {
                        editRevision = profilesModel.state.value.view?.revision ?: editRevision
                        editSyncKey++
                        editingProfile = false
                        feedback?.notice(res.getString(R.string.settings_model_profiles_saved))
                        catalogModel.load()
                    }
                }
            },
            onSaveAndApply = { input ->
                val _ = scope.launch {
                    when (profilesModel.saveAndApply(selectedProfile.id, input)) {
                        SaveAndApplyResult.Applied -> {
                            editRevision = profilesModel.state.value.view?.revision ?: editRevision
                            editSyncKey++
                            editingProfile = false
                            confirmingApply = false
                            onClearSelected()
                            feedback?.notice(
                                res.getString(R.string.settings_model_profiles_saved_and_applied, input.name.ifBlank { selectedProfile.displayName }),
                            )
                            catalogModel.load()
                        }
                        SaveAndApplyResult.ApplyFailedAfterSave -> {
                            editRevision = profilesModel.state.value.view?.revision ?: editRevision
                            editSyncKey++
                            catalogModel.load()
                        }
                        SaveAndApplyResult.SaveFailed -> Unit
                    }
                }
            },
            onCapture = {
                val _ = scope.launch {
                    if (profilesModel.capture(selectedProfile, revision = editRevision)) {
                        editRevision = profilesModel.state.value.view?.revision ?: editRevision
                        editSyncKey++
                        feedback?.notice(res.getString(R.string.settings_model_profiles_captured))
                        catalogModel.load()
                    }
                }
            },
            onReload = {
                val _ = scope.launch {
                    profilesModel.clearErrors()
                    val fresh = profilesModel.load()
                    if (fresh != null) {
                        editRevision = fresh.revision
                        editSyncKey++
                    }
                }
            },
            onBack = {
                if (!profilesState.busy) {
                    editingProfile = false
                    profilesModel.clearErrors()
                }
            },
            models = scopedModels,
            providersApi = scopedProviders,
        )
        confirmingApply -> ModelProfileApplyConfirmPage(
            profile = selectedProfile,
            activeProfile = activeProfile,
            catalog = catalog,
            busyAction = profilesState.busyAction,
            error = profilesState.actionError ?: profilesState.error,
            conflict = profilesState.conflict,
            onCaptureActiveAndApply = {
                val activeTarget = activeProfile
                if (activeTarget != null) {
                    val _ = scope.launch {
                        when (profilesModel.captureActiveAndApply(activeTarget, selectedProfile)) {
                            CaptureAndApplyResult.Applied -> {
                                confirmingApply = false
                                editingProfile = false
                                onClearSelected()
                                feedback?.notice(
                                    res.getString(R.string.settings_model_profiles_captured_and_applied, activeTarget.displayName, selectedProfile.displayName),
                                )
                                catalogModel.load()
                            }
                            CaptureAndApplyResult.ApplyFailedAfterCapture -> catalogModel.load()
                            CaptureAndApplyResult.CaptureFailed -> Unit
                        }
                    }
                }
            },
            onApplyDirect = {
                val _ = scope.launch {
                    if (profilesModel.apply(selectedProfile.id)) {
                        confirmingApply = false
                        editingProfile = false
                        onClearSelected()
                        feedback?.notice(res.getString(R.string.settings_model_profiles_applied, selectedProfile.displayName))
                        catalogModel.load()
                    }
                }
            },
            onCaptureCurrent = {
                val _ = scope.launch {
                    if (profilesModel.capture(selectedProfile)) {
                        confirmingApply = false
                        feedback?.notice(res.getString(R.string.settings_model_profiles_captured))
                        catalogModel.load()
                    }
                }
            },
            onReload = { val _ = scope.launch { profilesModel.clearErrors(); val _ = profilesModel.load() } },
            onCancel = { if (!profilesState.busy) { confirmingApply = false; profilesModel.clearErrors() } },
        )
        else -> ModelProfileDetailPage(
            profile = selectedProfile,
            catalog = catalog,
            busyAction = profilesState.busyAction,
            error = profilesState.actionError ?: profilesState.error,
            conflict = profilesState.conflict,
            onBack = {
                if (!profilesState.busy) {
                    editingProfile = false
                    confirmingApply = false
                    profilesModel.clearErrors()
                    onClearSelected()
                }
            },
            onEdit = {
                profilesModel.clearErrors()
                confirmingApply = false
                editRevision = profilesState.view?.revision ?: 0L
                editSyncKey++
                editingProfile = true
            },
            onApply = {
                val drift = profileApplyDrift(selectedProfile, activeProfile)
                if (drift.hasDrift) {
                    profilesModel.clearErrors()
                    confirmingApply = true
                } else {
                    val _ = scope.launch {
                        if (profilesModel.apply(selectedProfile.id)) {
                            editingProfile = false
                            confirmingApply = false
                            onClearSelected()
                            feedback?.notice(res.getString(R.string.settings_model_profiles_applied, selectedProfile.displayName))
                            catalogModel.load()
                        }
                    }
                }
            },
            onCapture = {
                val _ = scope.launch {
                    if (profilesModel.capture(selectedProfile)) {
                        feedback?.notice(res.getString(R.string.settings_model_profiles_captured))
                        catalogModel.load()
                    }
                }
            },
            onDeactivate = if (selectedProfile.active) ({
                val _ = scope.launch {
                    if (profilesModel.deactivate()) {
                        editingProfile = false
                        confirmingApply = false
                        onClearSelected()
                        feedback?.notice(res.getString(R.string.settings_model_profiles_deactivated))
                        catalogModel.load()
                    }
                }
            }) else null,
            onDelete = {
                val _ = scope.launch {
                    if (profilesModel.delete(selectedProfile.id)) {
                        editingProfile = false
                        confirmingApply = false
                        onClearSelected()
                        feedback?.notice(res.getString(R.string.settings_model_profiles_deleted, selectedProfile.displayName))
                        catalogModel.load()
                    }
                }
            },
            onReload = { val _ = scope.launch { profilesModel.clearErrors(); val _ = profilesModel.load() } },
        )
    }
}

@Composable
internal fun CreateModelProfilePage(
    existingIds: List<String>,
    busyAction: ModelProfileBusyAction?,
    error: ResText?,
    conflict: Boolean,
    onCreate: (id: String, name: String, description: String) -> Unit,
    onReload: () -> Unit,
    onBack: () -> Unit,
) {
    val busy = busyAction != null
    var name by remember { mutableStateOf("") }
    var id by remember { mutableStateOf("") }
    var idTouched by remember { mutableStateOf(false) }
    var description by remember { mutableStateOf("") }
    val validation = remember(name, id, description, existingIds) {
        validateNewProfile(name, id, description, existingIds)
    }

    JListPage(
        title = stringResource(R.string.settings_model_profiles_create_title),
        onBack = onBack,
        largeTitle = false,
        bottomBar = {
            Column(
                Modifier.fillMaxWidth().padding(horizontal = pagePadding, vertical = Tokens.Space.s)
                    .testTag("create-profile-footer"),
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
                JButton(
                    text = stringResource(R.string.settings_model_profiles_create_submit),
                    onClick = { if (validation.ok && !busy) onCreate(validation.id, validation.name, validation.description) },
                    modifier = Modifier.fillMaxWidth().testTag("create-profile-submit-button"),
                    loading = busyAction == ModelProfileBusyAction.Create,
                    enabled = !busy && validation.ok,
                )
            }
        },
    ) {
        item("create-hint") {
            SettingsCaption(
                stringResource(R.string.settings_model_profiles_create_hint),
                Modifier.padding(horizontal = rowPadding, vertical = Tokens.Space.s),
            )
        }
        item("create-fields") {
            Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.m)) {
                JTextField(
                    value = name,
                    onValueChange = { next ->
                        name = next
                        if (!idTouched) id = suggestProfileId(next, existingIds)
                    },
                    modifier = Modifier.fillMaxWidth().testTag("create-profile-name-field"),
                    label = stringResource(R.string.settings_model_profiles_name),
                    placeholder = stringResource(R.string.settings_model_profiles_name_placeholder),
                    singleLine = true,
                    enabled = !busy,
                )
                if (name.isNotEmpty()) {
                    validation.nameError?.let { err -> JInlineStatus(err.text(), tone = InlineTone.Failed) }
                }
                JTextField(
                    value = id,
                    onValueChange = { next ->
                        id = next
                        idTouched = next != suggestProfileId(name, existingIds)
                    },
                    modifier = Modifier.fillMaxWidth().testTag("create-profile-id-field"),
                    label = stringResource(R.string.settings_model_profiles_id),
                    placeholder = stringResource(R.string.settings_model_profiles_id_placeholder),
                    singleLine = true,
                    enabled = !busy,
                )
                if (name.isNotEmpty() || id.isNotEmpty()) {
                    validation.idError?.let { err -> JInlineStatus(err.text(), tone = InlineTone.Failed) }
                }
                JTextField(
                    value = description,
                    onValueChange = { description = it },
                    modifier = Modifier.fillMaxWidth().testTag("create-profile-description-field"),
                    label = stringResource(R.string.settings_model_profiles_description),
                    placeholder = stringResource(R.string.settings_model_profiles_description_placeholder),
                    singleLine = true,
                    enabled = !busy,
                )
                validation.descriptionError?.let { err -> JInlineStatus(err.text(), tone = InlineTone.Failed) }
            }
        }
    }
}

@Composable
internal fun ModelProfileEditorSaveBar(
    active: Boolean,
    problems: List<ResText>,
    error: ResText?,
    conflict: Boolean,
    busy: Boolean,
    busyAction: ModelProfileBusyAction?,
    canSave: Boolean,
    onReload: () -> Unit,
    onSave: () -> Unit,
    onSaveAndApply: (() -> Unit)?,
) {
    Column(
        Modifier.fillMaxWidth().padding(horizontal = pagePadding, vertical = Tokens.Space.s)
            .testTag("model-profile-editor-save-bar"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        if (problems.isNotEmpty()) {
            Column(
                Modifier.fillMaxWidth().heightIn(max = Tokens.Size.box120)
                    .verticalScroll(rememberScrollState())
                    .testTag("model-profile-editor-problems"),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                problems.forEach { problem ->
                    JInlineStatus(problem.text(), tone = InlineTone.Failed)
                }
            }
        }
        error?.let { err ->
            ProfileActionErrorBanner(
                error = err,
                conflict = conflict,
                reloadLabel = stringResource(R.string.settings_model_profiles_reload_discard),
                busy = busy,
                onReload = onReload,
                errorTag = "model-profile-save-error",
            )
        }
        if (active && onSaveAndApply != null) {
            Row(
                Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                JButton(
                    text = stringResource(R.string.settings_model_profiles_save_only),
                    onClick = onSave,
                    modifier = Modifier.weight(1f).testTag("model-profile-save-button"),
                    kind = JButtonKind.Secondary,
                    loading = busyAction == ModelProfileBusyAction.Save,
                    enabled = canSave,
                )
                JButton(
                    text = stringResource(R.string.settings_model_profiles_save_and_apply),
                    onClick = onSaveAndApply,
                    modifier = Modifier.weight(1f).testTag("model-profile-save-and-apply-button"),
                    kind = JButtonKind.Primary,
                    loading = busyAction == ModelProfileBusyAction.SaveAndApply,
                    enabled = canSave,
                )
            }
        } else {
            JButton(
                text = stringResource(R.string.settings_src_save),
                onClick = onSave,
                modifier = Modifier.fillMaxWidth().testTag("model-profile-save-button"),
                loading = busyAction == ModelProfileBusyAction.Save,
                enabled = canSave,
            )
        }
    }
}

@Composable
internal fun DeleteProfileConfirmDialog(
    profile: ModelProfile,
    busy: Boolean,
    onConfirm: () -> Unit,
    onDismiss: () -> Unit,
) {
    JDialog(
        onDismiss = onDismiss,
        title = stringResource(R.string.settings_model_profiles_confirm_delete_title, profile.displayName),
        text = stringResource(
            if (profile.active) R.string.settings_model_profiles_confirm_delete_active
            else R.string.settings_model_profiles_confirm_delete_inactive,
            profile.displayName,
        ),
        confirm = stringResource(R.string.settings_model_profiles_delete_confirm) to onConfirm,
        destructive = true,
        confirmEnabled = !busy,
        confirmLoading = busy,
    )
}
