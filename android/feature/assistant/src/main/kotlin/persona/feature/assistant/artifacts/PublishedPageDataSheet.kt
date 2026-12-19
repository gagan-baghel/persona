package persona.feature.assistant.artifacts

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.style.TextOverflow
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import persona.core.contracts.Artifact
import persona.core.contracts.ArtifactStateExportResult
import persona.core.contracts.ArtifactStateItem
import persona.core.contracts.ArtifactStateScope
import persona.core.contracts.ArtifactStateScopeTarget
import persona.core.contracts.ArtifactStateWriter
import persona.core.contracts.api.ArtifactsApi
import persona.core.designsystem.FeedbackStyle
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JChip
import persona.core.designsystem.JDialog
import persona.core.designsystem.JDivider
import persona.core.designsystem.JEmptyState
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JLinearProgress
import persona.core.designsystem.JLoading
import persona.core.designsystem.JNotice
import persona.core.designsystem.JSearchField
import persona.core.designsystem.JSheet
import persona.core.designsystem.JSwitchRow
import persona.core.designsystem.JTag
import persona.core.designsystem.LocalAppFeedback
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.Tone
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.rememberCopy
import persona.core.domain.artifacts.ArtifactPageDataState
import persona.core.domain.artifacts.ArtifactPageDataStore
import persona.core.domain.artifacts.ArtifactQuotaLevel
import persona.core.domain.artifacts.artifactQuotaLevel
import persona.core.domain.artifacts.artifactQuotaRatio
import persona.core.domain.artifacts.formatArtifactBytes
import persona.core.domain.artifacts.formatArtifactQuotaPercent
import persona.core.domain.artifacts.formatArtifactStateJson
import persona.core.domain.artifacts.formatGuestEntrySummary
import persona.core.domain.artifacts.isVisitorGuestEntry
import persona.feature.chat.formatArtifactTimestamp
import persona.core.designsystem.R as DesignR

private const val PREFIX_DEBOUNCE_MS = 180L

/**
 * Per-page cloud data management sheet for active, expired, and revoked published pages.
 *
 * Mirrors `web/src/views/artifacts/ArtifactStateDialog.tsx`: quota bars, reversible read-only lock,
 * scope switch (Mine / Public, plus Visitors when enabled or populated), prefix search, cursor paging,
 * formatted JSON viewer, single-key delete, JSON export, and confirmed clear.
 */
@Composable
internal fun PublishedPageDataSheet(
    api: ArtifactsApi,
    artifact: Artifact,
    onArtifactUpdated: (Artifact) -> Unit,
    onUsageChanged: (artifactId: String, stateBytes: Long, stateKeyCount: Int, locked: Boolean) -> Unit,
    onRefreshArtifacts: suspend () -> Unit = {},
    onExportJson: suspend (ArtifactStateExportResult) -> Boolean,
    onDismiss: () -> Unit,
) {
    val store = remember(api, artifact.artifactId) {
        ArtifactPageDataStore(
            api = api,
            initialArtifact = artifact,
            onArtifactUpdated = onArtifactUpdated,
            onUsageChanged = onUsageChanged,
            onRevisionConflict = onRefreshArtifacts,
        )
    }
    LaunchedEffect(artifact) {
        store.syncArtifact(artifact)
    }
    LaunchedEffect(store) {
        store.load(append = false)
    }
    val state by store.state.collectAsStateWithLifecycle()

    LaunchedEffect(state.prefixInput) {
        val trimmed = state.prefixInput.trim()
        if (!state.prefixValid || trimmed == state.appliedPrefix) return@LaunchedEffect
        if (trimmed.isNotEmpty()) delay(PREFIX_DEBOUNCE_MS)
        store.applyPrefix(trimmed)
    }

    PublishedPageDataSheetContent(
        state = state,
        onSelectScope = { scope -> store.selectScope(scope) },
        onPrefixChange = {
            val _ = store.updatePrefixInput(it)
        },
        onLoadMore = { store.load(append = true) },
        onInspectItem = { item -> store.inspectItem(item) },
        onRetryInspect = { store.retryInspect() },
        onDismissInspector = store::dismissInspector,
        onDeleteItem = { item ->
            val _ = store.deleteItem(item)
        },
        onToggleLock = { locked -> store.toggleLock(locked) },
        onClearData = { target ->
            val _ = store.clearData(target)
        },
        onExportData = { store.exportData(ArtifactStateScopeTarget.All) },
        onExportJson = onExportJson,
        onRetry = { store.load(append = false) },
        onDismiss = onDismiss,
    )
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun PublishedPageDataSheetContent(
    state: ArtifactPageDataState,
    onSelectScope: suspend (ArtifactStateScope) -> Unit,
    onPrefixChange: (String) -> Unit,
    onLoadMore: suspend () -> Unit,
    onInspectItem: suspend (ArtifactStateItem) -> Unit,
    onRetryInspect: suspend () -> Unit = {},
    onDismissInspector: () -> Unit,
    onDeleteItem: suspend (ArtifactStateItem) -> Unit,
    onToggleLock: suspend (Boolean) -> Artifact,
    onClearData: suspend (ArtifactStateScopeTarget) -> Unit,
    onExportData: suspend () -> ArtifactStateExportResult,
    onExportJson: suspend (ArtifactStateExportResult) -> Boolean,
    onRetry: suspend () -> Unit,
    onDismiss: () -> Unit,
) {
    val scope = rememberCoroutineScope()
    val context = LocalContext.current
    val feedback = LocalAppFeedback.current
    val copy = rememberCopy()

    var actionError by remember { mutableStateOf<String?>(null) }
    var confirmingDeleteItem by remember { mutableStateOf<ArtifactStateItem?>(null) }
    var clearDialogOpen by remember { mutableStateOf(false) }

    val lockedToast = stringResource(DesignR.string.designsystem_web_publishing_state_locked_toast)
    val unlockedToast = stringResource(DesignR.string.designsystem_web_publishing_state_unlocked_toast)
    val keyDeletedToast = stringResource(DesignR.string.designsystem_web_publishing_state_key_deleted_toast)
    val clearedToast = stringResource(DesignR.string.designsystem_web_publishing_state_cleared_toast)
    val exportedToast = stringResource(DesignR.string.designsystem_web_publishing_state_exported_toast)
    val jsonCopiedToast = stringResource(DesignR.string.designsystem_web_publishing_state_json_copied)
    val pageTitle = state.artifact.title.ifBlank {
        stringResource(DesignR.string.designsystem_web_publishing_untitled_page)
    }

    fun reportFailure(error: Throwable) {
        val message = publishedPageErrorMessage(context, error)
        actionError = message
        feedback?.notice(message, FeedbackStyle.Error)
    }

    JSheet(
        onDismiss = onDismiss,
        title = stringResource(DesignR.string.designsystem_web_publishing_state_dialog_title, pageTitle),
        scrollable = true,
        dismissible = !state.clearBusy && !state.lockBusy,
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .testTag("page-data-sheet"),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
        ) {
            PageDataQuotaSection(state = state)

            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .clip(PersonaTheme.shapes.controlShape)
                    .background(PersonaTheme.palette.sunken)
                    .border(Tokens.Size.line, PersonaTheme.palette.line, PersonaTheme.shapes.controlShape),
            ) {
                JSwitchRow(
                    title = stringResource(DesignR.string.designsystem_web_publishing_state_lock_label),
                    subtitle = stringResource(DesignR.string.designsystem_web_publishing_state_lock_hint),
                    leadingIcon = PersonaIcons.locked,
                    checked = state.locked,
                    enabled = !state.lockBusy,
                    subtitleLines = Int.MAX_VALUE,
                    onCheckedChange = { next ->
                        scope.launch {
                            actionError = null
                            try {
                                val updated = onToggleLock(next)
                                feedback?.notice(
                                    if (updated.ownerStateLocked) lockedToast else unlockedToast,
                                    FeedbackStyle.Success,
                                )
                            } catch (cancelled: CancellationException) {
                                throw cancelled
                            } catch (error: Exception) {
                                reportFailure(error)
                            }
                        }
                    },
                    modifier = Modifier.testTag("page-data-lock-switch"),
                )
            }

            FlowRow(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                JButton(
                    text = stringResource(DesignR.string.designsystem_web_publishing_state_export_action),
                    onClick = {
                        scope.launch {
                            actionError = null
                            try {
                                val exported = onExportData()
                                val saved = onExportJson(exported)
                                if (saved) {
                                    feedback?.notice(exportedToast, FeedbackStyle.Success)
                                }
                            } catch (cancelled: CancellationException) {
                                throw cancelled
                            } catch (error: Exception) {
                                val message = publishedPageExportErrorMessage(context, error)
                                actionError = message
                                feedback?.notice(message, FeedbackStyle.Error)
                            }
                        }
                    },
                    kind = JButtonKind.Secondary,
                    size = JButtonSize.Small,
                    icon = PersonaIcons.down,
                    enabled = !state.loading && !state.exportBusy && state.pageKeys > 0,
                    loading = state.exportBusy,
                    modifier = Modifier.testTag("page-data-export"),
                )
                JButton(
                    text = stringResource(DesignR.string.designsystem_web_publishing_state_clear_action),
                    onClick = { clearDialogOpen = true },
                    kind = JButtonKind.Destructive,
                    size = JButtonSize.Small,
                    icon = PersonaIcons.delete,
                    enabled = !state.loading && !state.clearBusy && state.pageKeys > 0,
                    modifier = Modifier.testTag("page-data-clear"),
                )
            }

            PageDataScopeAndSearchSection(
                state = state,
                onSelectScope = { nextScope ->
                    scope.launch {
                        actionError = null
                        onSelectScope(nextScope)
                    }
                },
                onPrefixChange = onPrefixChange,
            )

            val localizedLoadError = state.loadError?.let { publishedPageErrorMessage(context, it) } ?: state.error
            val visibleError = actionError ?: localizedLoadError
            visibleError?.let { message ->
                JNotice(
                    text = message,
                    status = Status.Offline,
                    icon = PersonaIcons.error,
                    actionLabel = if (localizedLoadError != null) stringResource(DesignR.string.designsystem_web_publishing_retry) else null,
                    onAction = if (localizedLoadError != null) {
                        {
                            scope.launch {
                                actionError = null
                                onRetry()
                            }
                        }
                    } else {
                        null
                    },
                    modifier = Modifier.testTag("page-data-error"),
                )
            }

            when {
                state.loading -> JLoading()
                state.items.isEmpty() && localizedLoadError == null -> {
                    val hasPrefix = state.appliedPrefix.isNotEmpty()
                    JEmptyState(
                        title = stringResource(
                            if (hasPrefix) DesignR.string.designsystem_web_publishing_state_empty_filtered
                            else DesignR.string.designsystem_web_publishing_state_empty_title,
                        ),
                        description = if (hasPrefix) "" else scopeEmptyDetail(state.scope),
                        icon = if (hasPrefix) PersonaIcons.search else PersonaIcons.space,
                        modifier = Modifier.testTag("page-data-empty"),
                    )
                }
                state.items.isNotEmpty() -> {
                    Column(
                        modifier = Modifier
                            .fillMaxWidth()
                            .clip(PersonaTheme.shapes.controlShape)
                            .background(PersonaTheme.palette.surface)
                            .border(Tokens.Size.line, PersonaTheme.palette.line, PersonaTheme.shapes.controlShape)
                            .testTag("page-data-keys-list"),
                    ) {
                        state.items.forEachIndexed { index, item ->
                            if (index > 0) JDivider()
                            PageDataKeyRow(
                                item = item,
                                deleting = state.deletingKey != null,
                                onInspect = { scope.launch { onInspectItem(item) } },
                                onRequestDelete = { confirmingDeleteItem = item },
                            )
                        }
                        if (!state.nextCursor.isNullOrEmpty()) {
                            JDivider()
                            Row(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .padding(Tokens.Space.s),
                                horizontalArrangement = Arrangement.Center,
                            ) {
                                JButton(
                                    text = stringResource(DesignR.string.designsystem_web_publishing_state_load_more),
                                    onClick = { scope.launch { onLoadMore() } },
                                    kind = JButtonKind.Secondary,
                                    size = JButtonSize.Small,
                                    enabled = !state.loadingMore,
                                    loading = state.loadingMore,
                                    modifier = Modifier.testTag("page-data-load-more"),
                                )
                            }
                        }
                    }
                }
            }
        }
    }

    if (state.selectedItemKey != null) {
        val item = state.selectedItemDetail
            ?: state.items.firstOrNull { it.key == state.selectedItemKey }
        if (item != null) {
            val localizedDetailError = state.detailLoadError?.let { publishedPageErrorMessage(context, it) }
                ?: state.detailError
            ArtifactStateValueSheet(
                item = item,
                loading = state.detailLoading,
                error = localizedDetailError,
                deleting = state.deletingKey == item.key,
                onCopyJson = { formatted -> copy(formatted, jsonCopiedToast) },
                onRetry = { scope.launch { onRetryInspect() } },
                onRequestDelete = { confirmingDeleteItem = item },
                onDismiss = onDismissInspector,
            )
        }
    }

    confirmingDeleteItem?.let { target ->
        JDialog(
            onDismiss = { if (state.deletingKey == null) confirmingDeleteItem = null },
            title = stringResource(DesignR.string.designsystem_web_publishing_state_delete_key_confirm_title),
            text = stringResource(DesignR.string.designsystem_web_publishing_state_delete_key_confirm_body, target.key),
            confirm = stringResource(DesignR.string.designsystem_web_publishing_state_delete_confirm) to {
                scope.launch {
                    actionError = null
                    try {
                        onDeleteItem(target)
                        confirmingDeleteItem = null
                        feedback?.notice(keyDeletedToast, FeedbackStyle.Success)
                    } catch (cancelled: CancellationException) {
                        throw cancelled
                    } catch (error: Exception) {
                        confirmingDeleteItem = null
                        reportFailure(error)
                    }
                }
            },
            dismiss = stringResource(DesignR.string.designsystem_web_publishing_cancel) to {
                if (state.deletingKey == null) confirmingDeleteItem = null
            },
            destructive = true,
            confirmLoading = state.deletingKey == target.key,
        )
    }

    if (clearDialogOpen) {
        ClearPageDataDialog(
            state = state,
            onConfirm = { target ->
                scope.launch {
                    actionError = null
                    try {
                        onClearData(target)
                        clearDialogOpen = false
                        feedback?.notice(clearedToast, FeedbackStyle.Success)
                    } catch (cancelled: CancellationException) {
                        throw cancelled
                    } catch (error: Exception) {
                        clearDialogOpen = false
                        reportFailure(error)
                    }
                }
            },
            onDismiss = { if (!state.clearBusy) clearDialogOpen = false },
        )
    }
}

@Composable
private fun PageDataQuotaSection(state: ArtifactPageDataState) {
    Column(
        modifier = Modifier
            .fillMaxWidth()
            .testTag("page-data-quotas"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        QuotaCard(
            label = stringResource(DesignR.string.designsystem_web_publishing_state_quota_page),
            usedLabel = "${formatArtifactBytes(state.pageBytes)} / ${formatArtifactBytes(state.limits.maxPageBytes)}",
            sublabel = stringResource(
                DesignR.string.designsystem_web_publishing_state_quota_keys,
                state.pageKeys,
                state.limits.maxPageKeys,
            ),
            used = state.pageBytes,
            max = state.limits.maxPageBytes,
            modifier = Modifier.testTag("page-data-quota-page"),
        )
        val breakdown = if (state.guestShown) {
            stringResource(
                DesignR.string.designsystem_web_publishing_state_quota_breakdown_guest,
                formatArtifactBytes(state.usage.mineBytes),
                formatArtifactBytes(state.usage.publicReadBytes),
                formatArtifactBytes(state.usage.guestAppendBytes),
            )
        } else {
            stringResource(
                DesignR.string.designsystem_web_publishing_state_quota_breakdown,
                formatArtifactBytes(state.usage.mineBytes),
                formatArtifactBytes(state.usage.publicReadBytes),
            )
        }
        QuotaCard(
            label = stringResource(DesignR.string.designsystem_web_publishing_state_quota_total),
            usedLabel = "${formatArtifactBytes(state.ownerBytes)} / ${formatArtifactBytes(state.limits.maxOwnerBytes)}",
            sublabel = breakdown,
            used = state.ownerBytes,
            max = state.limits.maxOwnerBytes,
            modifier = Modifier.testTag("page-data-quota-owner"),
        )
    }
}

@Composable
private fun QuotaCard(
    label: String,
    usedLabel: String,
    sublabel: String,
    used: Long,
    max: Long,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    val ratio = artifactQuotaRatio(used, max)
    val barTone = when (artifactQuotaLevel(ratio)) {
        ArtifactQuotaLevel.Critical -> Tone.Danger
        ArtifactQuotaLevel.Warning -> Tone.Caution
        ArtifactQuotaLevel.Normal -> null
    }
    Column(
        modifier = modifier
            .fillMaxWidth()
            .clip(PersonaTheme.shapes.controlShape)
            .background(palette.surface)
            .border(Tokens.Size.line, palette.line, PersonaTheme.shapes.controlShape)
            .padding(Tokens.Space.m),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
    ) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.SpaceBetween,
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Text(
                text = label,
                style = PersonaTheme.type.bodyStrong,
                color = palette.ink,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f),
            )
            Text(
                text = usedLabel,
                style = PersonaTheme.type.code,
                color = palette.ink2,
                maxLines = 1,
            )
        }
        JLinearProgress(
            progress = ratio,
            tone = barTone,
        )
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.SpaceBetween,
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Text(
                text = sublabel,
                style = PersonaTheme.type.caption,
                color = palette.ink3,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f),
            )
            Text(
                text = formatArtifactQuotaPercent(used, max),
                style = PersonaTheme.type.caption,
                color = palette.ink3,
                maxLines = 1,
            )
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun PageDataScopeAndSearchSection(
    state: ArtifactPageDataState,
    onSelectScope: (ArtifactStateScope) -> Unit,
    onPrefixChange: (String) -> Unit,
) {
    val palette = PersonaTheme.palette
    Column(
        modifier = Modifier.fillMaxWidth(),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
    ) {
        FlowRow(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            for (scopeOption in state.visibleScopes) {
                JChip(
                    text = stateScopeLabel(scopeOption),
                    count = state.usage.keysFor(scopeOption),
                    selected = state.scope == scopeOption,
                    onClick = { onSelectScope(scopeOption) },
                    modifier = Modifier.testTag("page-data-scope-${scopeOption.wire}"),
                )
            }
        }
        Text(
            text = scopeHint(state.scope, state.artifact.guestAppendEnabled),
            style = PersonaTheme.type.caption,
            color = palette.ink3,
        )
        JSearchField(
            query = state.prefixInput,
            onQueryChange = onPrefixChange,
            placeholder = stringResource(DesignR.string.designsystem_web_publishing_state_search_placeholder),
            modifier = Modifier
                .fillMaxWidth()
                .testTag("page-data-prefix-search"),
        )
        if (!state.prefixValid) {
            Text(
                text = stringResource(DesignR.string.designsystem_web_publishing_state_invalid_prefix),
                style = PersonaTheme.type.caption,
                color = palette.danger.text,
                modifier = Modifier.testTag("page-data-prefix-error"),
            )
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun PageDataKeyRow(
    item: ArtifactStateItem,
    deleting: Boolean,
    onInspect: () -> Unit,
    onRequestDelete: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val isGuestScope = item.scope == ArtifactStateScope.GuestAppend
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .clickable(role = Role.Button, onClick = onInspect)
            .padding(horizontal = Tokens.Space.m, vertical = Tokens.Space.s)
            .testTag("page-data-key-row-${item.key}"),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        Column(
            modifier = Modifier.weight(1f),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
        ) {
            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
                itemVerticalAlignment = Alignment.CenterVertically,
            ) {
                Text(
                    text = item.key,
                    style = PersonaTheme.type.code,
                    color = palette.ink,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
                JTag(
                    text = stateWriterLabel(item),
                    tone = stateWriterTone(item),
                )
            }
            if (isGuestScope && item.value != null) {
                Text(
                    text = formatGuestEntrySummary(item.value),
                    style = PersonaTheme.type.caption,
                    color = palette.ink2,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
            }
            val meta = buildList {
                add(formatArtifactBytes(item.bytes.toLong()))
                if (!isGuestScope && item.rev > 0L) add("v${item.rev}")
                item.updatedAt?.takeIf(String::isNotBlank)?.let { add(formatArtifactTimestamp(it)) }
            }.joinToString(" · ")
            Text(
                text = meta,
                style = PersonaTheme.type.caption,
                color = palette.ink3,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
        }
        JIconButton(
            icon = PersonaIcons.delete,
            contentDescription = stringResource(DesignR.string.designsystem_web_publishing_state_delete_key),
            onClick = onRequestDelete,
            enabled = !deleting,
            modifier = Modifier.testTag("page-data-delete-key-${item.key}"),
        )
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun ArtifactStateValueSheet(
    item: ArtifactStateItem,
    loading: Boolean,
    error: String?,
    deleting: Boolean,
    onCopyJson: (String) -> Unit,
    onRetry: () -> Unit = {},
    onRequestDelete: () -> Unit,
    onDismiss: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val formattedJson = remember(item.value) { formatArtifactStateJson(item.value) }
    val isGuestScope = item.scope == ArtifactStateScope.GuestAppend
    val attributionText = stringResource(
        if (isGuestScope) DesignR.string.designsystem_web_publishing_state_added_by
        else DesignR.string.designsystem_web_publishing_state_last_changed_by,
        stateWriterLabel(item),
    )

    JSheet(
        onDismiss = onDismiss,
        title = item.key,
        scrollable = true,
        dismissible = !deleting,
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .testTag("page-data-json-viewer"),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
        ) {
            FlowRow(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                JTag(text = stateScopeLabel(item.scope), tone = Tone.Neutral)
                JTag(text = attributionText, tone = stateWriterTone(item))
                JTag(text = formatArtifactBytes(item.bytes.toLong()), tone = Tone.Neutral)
                if (!isGuestScope && item.rev > 0L) {
                    JTag(text = "v${item.rev}", tone = Tone.Neutral)
                }
            }

            item.updatedAt?.takeIf(String::isNotBlank)?.let { updatedAt ->
                Text(
                    text = formatArtifactTimestamp(updatedAt),
                    style = PersonaTheme.type.caption,
                    color = palette.ink3,
                )
            }

            when {
                loading -> JLoading()
                error != null -> JNotice(
                    text = error,
                    status = Status.Offline,
                    icon = PersonaIcons.error,
                    actionLabel = stringResource(DesignR.string.designsystem_web_publishing_retry),
                    onAction = onRetry,
                    modifier = Modifier.testTag("page-data-viewer-error"),
                )
                else -> {
                    Column(
                        modifier = Modifier
                            .fillMaxWidth()
                            .clip(PersonaTheme.shapes.controlShape)
                            .background(palette.sunken)
                            .border(Tokens.Size.line, palette.line, PersonaTheme.shapes.controlShape)
                            .horizontalScroll(rememberScrollState())
                            .padding(Tokens.Space.m),
                    ) {
                        Text(
                            text = formattedJson,
                            style = PersonaTheme.type.code,
                            color = palette.ink,
                            modifier = Modifier.testTag("page-data-json-content"),
                        )
                    }
                }
            }

            FlowRow(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                JButton(
                    text = stringResource(DesignR.string.designsystem_web_publishing_state_copy_json),
                    onClick = { onCopyJson(formattedJson) },
                    kind = JButtonKind.Primary,
                    size = JButtonSize.Small,
                    icon = PersonaIcons.copy,
                    enabled = !loading && error == null,
                    modifier = Modifier.testTag("page-data-copy-json"),
                )
                JButton(
                    text = stringResource(DesignR.string.designsystem_web_publishing_state_delete_key),
                    onClick = onRequestDelete,
                    kind = JButtonKind.Destructive,
                    size = JButtonSize.Small,
                    icon = PersonaIcons.delete,
                    enabled = !deleting,
                    loading = deleting,
                    modifier = Modifier.testTag("page-data-viewer-delete"),
                )
                JButton(
                    text = stringResource(DesignR.string.designsystem_web_publishing_close),
                    onClick = onDismiss,
                    kind = JButtonKind.Secondary,
                    size = JButtonSize.Small,
                    enabled = !deleting,
                )
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun ClearPageDataDialog(
    state: ArtifactPageDataState,
    onConfirm: (ArtifactStateScopeTarget) -> Unit,
    onDismiss: () -> Unit,
) {
    val defaultTarget = remember(state.scope, state.currentScopeKeys) {
        if (state.currentScopeKeys > 0) state.scope.toTarget() else ArtifactStateScopeTarget.All
    }
    var selectedTarget by remember(defaultTarget) { mutableStateOf(defaultTarget) }
    val targetCount = state.usage.keysFor(selectedTarget)
    val targetBytes = state.usage.bytesFor(selectedTarget)

    JDialog(
        onDismiss = onDismiss,
        title = stringResource(DesignR.string.designsystem_web_publishing_state_clear_confirm_title),
        text = pluralStringResource(
            DesignR.plurals.designsystem_web_publishing_state_clear_confirm_body,
            targetCount,
            targetCount,
            formatArtifactBytes(targetBytes),
        ),
        confirm = stringResource(DesignR.string.designsystem_web_publishing_state_clear_confirm_action) to {
            onConfirm(selectedTarget)
        },
        dismiss = stringResource(DesignR.string.designsystem_web_publishing_cancel) to onDismiss,
        destructive = true,
        confirmEnabled = !state.clearBusy && targetCount > 0,
        confirmLoading = state.clearBusy,
        content = if (state.clearChoiceShown) {
            {
                FlowRow(
                    modifier = Modifier
                        .fillMaxWidth()
                        .testTag("page-data-clear-scope-choices"),
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                ) {
                    val currentTarget = state.scope.toTarget()
                    val options = listOf(currentTarget, ArtifactStateScopeTarget.All)
                    for (option in options) {
                        val count = state.usage.keysFor(option)
                        JChip(
                            text = clearTargetLabel(option, count),
                            selected = selectedTarget == option,
                            onClick = { selectedTarget = option },
                            modifier = Modifier.testTag("page-data-clear-scope-${option.wire}"),
                        )
                    }
                }
            }
        } else {
            null
        },
    )
}

@Composable
private fun stateScopeLabel(scope: ArtifactStateScope): String = when (scope) {
    ArtifactStateScope.Mine -> stringResource(DesignR.string.designsystem_web_publishing_state_scope_mine)
    ArtifactStateScope.PublicRead -> stringResource(DesignR.string.designsystem_web_publishing_state_scope_public)
    ArtifactStateScope.GuestAppend -> stringResource(DesignR.string.designsystem_web_publishing_state_scope_guest)
    ArtifactStateScope.Unknown -> stringResource(DesignR.string.designsystem_web_publishing_state_writer_other)
}

@Composable
private fun scopeHint(scope: ArtifactStateScope, guestAppendEnabled: Boolean): String = when (scope) {
    ArtifactStateScope.Mine -> stringResource(DesignR.string.designsystem_web_publishing_state_scope_mine_hint)
    ArtifactStateScope.PublicRead -> stringResource(DesignR.string.designsystem_web_publishing_state_scope_public_hint)
    ArtifactStateScope.GuestAppend -> stringResource(
        if (guestAppendEnabled) DesignR.string.designsystem_web_publishing_state_scope_guest_hint
        else DesignR.string.designsystem_web_publishing_state_scope_guest_closed_hint,
    )
    ArtifactStateScope.Unknown -> ""
}

@Composable
private fun scopeEmptyDetail(scope: ArtifactStateScope): String = when (scope) {
    ArtifactStateScope.Mine -> stringResource(DesignR.string.designsystem_web_publishing_state_empty_mine_detail)
    ArtifactStateScope.PublicRead -> stringResource(DesignR.string.designsystem_web_publishing_state_empty_public_detail)
    ArtifactStateScope.GuestAppend -> stringResource(DesignR.string.designsystem_web_publishing_state_empty_guest_detail)
    ArtifactStateScope.Unknown -> ""
}

@Composable
private fun clearTargetLabel(target: ArtifactStateScopeTarget, count: Int): String = when (target) {
    ArtifactStateScopeTarget.All -> stringResource(DesignR.string.designsystem_web_publishing_state_clear_option_all, count)
    ArtifactStateScopeTarget.Mine -> stringResource(DesignR.string.designsystem_web_publishing_state_clear_option_mine, count)
    ArtifactStateScopeTarget.PublicRead -> stringResource(DesignR.string.designsystem_web_publishing_state_clear_option_public, count)
    ArtifactStateScopeTarget.GuestAppend -> stringResource(DesignR.string.designsystem_web_publishing_state_clear_option_guest, count)
    ArtifactStateScopeTarget.Unknown -> stringResource(DesignR.string.designsystem_web_publishing_state_clear_option_all, count)
}

@Composable
internal fun stateWriterLabel(item: ArtifactStateItem): String {
    if (item.scope == ArtifactStateScope.GuestAppend) {
        return if (isVisitorGuestEntry(item)) {
            stringResource(DesignR.string.designsystem_web_publishing_state_author_visitor)
        } else {
            stringResource(DesignR.string.designsystem_web_publishing_state_author_owner)
        }
    }
    return when (item.updatedBy) {
        ArtifactStateWriter.OwnerPage -> stringResource(DesignR.string.designsystem_web_publishing_state_writer_page)
        ArtifactStateWriter.OwnerApp -> stringResource(DesignR.string.designsystem_web_publishing_state_writer_app)
        ArtifactStateWriter.Assistant -> stringResource(DesignR.string.designsystem_web_publishing_state_writer_assistant)
        ArtifactStateWriter.Guest -> stringResource(DesignR.string.designsystem_web_publishing_state_author_visitor)
        ArtifactStateWriter.Unknown -> stringResource(DesignR.string.designsystem_web_publishing_state_writer_other)
    }
}

private fun stateWriterTone(item: ArtifactStateItem): Tone {
    if (item.scope == ArtifactStateScope.GuestAppend) {
        return if (isVisitorGuestEntry(item)) Tone.Neutral else Tone.Positive
    }
    return when (item.updatedBy) {
        ArtifactStateWriter.Assistant -> Tone.Positive
        ArtifactStateWriter.OwnerPage,
        ArtifactStateWriter.OwnerApp,
        ArtifactStateWriter.Guest,
        ArtifactStateWriter.Unknown -> Tone.Neutral
    }
}
