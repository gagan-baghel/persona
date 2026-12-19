package persona.feature.inbox

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.Text
import androidx.compose.material3.minimumInteractiveComponentSize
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
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.style.TextOverflow
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import persona.core.contracts.InboxFolderMove
import persona.core.contracts.InboxFolders
import persona.core.domain.inbox.InboxItem
import persona.core.inbox.InboxRecord
import persona.core.inbox.InboxRepository
import persona.core.inbox.LarkContentSource
import persona.core.designsystem.FeedbackStyle
import persona.core.designsystem.Haptic
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JChip
import persona.core.designsystem.JGroup
import persona.core.designsystem.JIcon
import persona.core.designsystem.JLoading
import persona.core.designsystem.JNotice
import persona.core.designsystem.JRow
import persona.core.designsystem.JSheet
import persona.core.designsystem.JSwitchRow
import persona.core.designsystem.JTextButton
import persona.core.designsystem.JTextField
import persona.core.designsystem.LocalAppFeedback
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.currentLocale
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.icons.PhIcon
import persona.core.designsystem.rememberHaptics

/**
 * State holder keeping InboxScreen's folder state, loading effect, and derived snapshots out of InboxScreen's
 * Compose budget while preserving reactive updates across assistant switches and filters.
 */
internal class InboxFoldersUiState(
    val controller: InboxFoldersController,
) {
    var showSettings by mutableStateOf(false)
    var movingRecord by mutableStateOf<InboxRecord?>(null)
}

internal data class InboxFoldersDerived(
    val shown: Boolean,
    val activeFolder: String,
    val barSnapshot: InboxFolderBarSnapshot,
    val knownFolders: List<String>,
)

@Composable
internal fun inboxFoldersUiState(
    repository: InboxRepository,
    assistantId: String,
    manager: String?,
    contentSource: LarkContentSource? = null,
    online: Boolean = true,
): InboxFoldersUiState {
    val state = remember(repository) { InboxFoldersUiState(InboxFoldersController(repository)) }
    LaunchedEffect(repository, manager, contentSource) {
        state.controller.load(manager, contentSource = contentSource)
    }
    LaunchedEffect(repository, manager, contentSource, online) {
        if (online && state.controller.loadFailed && !state.controller.loaded) {
            state.controller.load(manager, contentSource = contentSource)
        }
    }
    LaunchedEffect(assistantId, contentSource) {
        state.showSettings = false
        state.movingRecord = null
    }
    return state
}

internal fun deriveInboxFolders(
    controller: InboxFoldersController,
    allRecords: List<InboxRecord>,
    items: List<InboxItem>,
    source: String,
    kind: String,
    query: String,
    storedFolder: String,
    locale: java.util.Locale,
): InboxFoldersDerived {
    val hasFiledItems = allRecords.any { !it.item.folder.isNullOrEmpty() }
    val shown = controller.isVisible(hasFiledItems)
    val activeFolder = controller.effectiveFolder(storedFolder, hasFiledItems)
    val nonFolderFields = items.filter { item ->
        (source.isEmpty() || item.account == source) &&
            (kind.isEmpty() || item.kind == kind || kind == "group" && item.kind == "bot" ||
                kind == "mention" && item.kind == "moment" && item.notice?.startsWith("atIn") == true) &&
            (query.isEmpty() || listOf(item.title, item.sender, item.preview, item.summary, item.where)
                .any { it?.contains(query, ignoreCase = true) == true })
    }.map { it.folderFields }
    val barSnapshot = InboxFolderBarSnapshot.compute(nonFolderFields, activeFolder, locale)
    val known = InboxFolders.knownFolders(allRecords.map { it.item.folderFields }, controller.folders, locale)
    return InboxFoldersDerived(shown = shown, activeFolder = activeFolder, barSnapshot = barSnapshot, knownFolders = known)
}

@Composable
internal fun InboxFoldersSheets(
    state: InboxFoldersUiState,
    knownFolders: List<String>,
    manager: String?,
    contentSource: LarkContentSource? = null,
) {
    state.movingRecord?.let { target ->
        InboxMoveFolderSheet(
            record = target,
            knownFolders = knownFolders,
            controller = state.controller,
            onDismiss = { state.movingRecord = null },
        )
    }
    if (state.showSettings) {
        InboxFolderSettingsSheet(
            controller = state.controller,
            manager = manager,
            contentSource = contentSource,
            onDismiss = { state.showSettings = false },
        )
    }
}

/**
 * Progressive-disclosure Inbox folder navigation bar: breadcrumb trail from All folders down to the selected folder,
 * followed by direct child folder pills with open counts and an Unfiled pill at root.
 */
@Composable
internal fun InboxFolderBar(
    snapshot: InboxFolderBarSnapshot,
    onPick: (String) -> Unit,
    modifier: Modifier = Modifier,
) {
    val barLabel = stringResource(R.string.inbox_folders_bar)
    val haptics = rememberHaptics()
    fun pick(target: String) {
        if (target == snapshot.folder) return
        haptics(Haptic.Tap)
        onPick(target)
    }
    Column(
        modifier = modifier
            .fillMaxWidth()
            .testTag("inbox-folder-bar")
            .semantics { contentDescription = barLabel },
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
    ) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .horizontalScroll(rememberScrollState())
                .testTag("inbox-folder-breadcrumbs"),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
        ) {
            FolderCrumbButton(
                title = stringResource(R.string.inbox_folders_all),
                icon = PersonaIcons.folder,
                current = snapshot.folder.isEmpty(),
                tag = "inbox-folder-crumb-all",
                onClick = { pick("") },
            )
            if (snapshot.isUnfiled) {
                FolderCrumbSeparator()
                FolderCrumbButton(
                    title = stringResource(R.string.inbox_folders_unfiled),
                    icon = null,
                    current = true,
                    tag = "inbox-folder-crumb-unfiled",
                    onClick = { pick(InboxFolders.UNFILED_FILTER) },
                )
            }
            snapshot.crumbs.forEach { crumb ->
                FolderCrumbSeparator()
                FolderCrumbButton(
                    title = crumb.name,
                    icon = null,
                    current = crumb.path == snapshot.folder,
                    tag = "inbox-folder-crumb-${crumb.path}",
                    onClick = { pick(crumb.path) },
                )
            }
        }
        if (snapshot.showsChildrenStrip) {
            val childrenLabel = stringResource(R.string.inbox_folders_subfolders)
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .horizontalScroll(rememberScrollState())
                    .testTag("inbox-folder-children")
                    .semantics { contentDescription = childrenLabel },
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                snapshot.children.forEach { node ->
                    JChip(
                        text = node.name,
                        modifier = Modifier.testTag("inbox-folder-child-${node.path}"),
                        icon = PersonaIcons.folder,
                        count = node.open.takeIf { it > 0 },
                        countTone = Status.Idle.takeIf { node.open > 0 },
                        role = Role.Button,
                        onClick = { pick(node.path) },
                    )
                }
                if (snapshot.folder.isEmpty() && snapshot.unfiled.count > 0) {
                    JChip(
                        text = stringResource(R.string.inbox_folders_unfiled),
                        modifier = Modifier.testTag("inbox-folder-unfiled"),
                        count = snapshot.unfiled.open.takeIf { it > 0 },
                        countTone = Status.Idle.takeIf { snapshot.unfiled.open > 0 },
                        muted = true,
                        role = Role.Button,
                        onClick = { pick(InboxFolders.UNFILED_FILTER) },
                    )
                }
            }
        }
    }
}

@Composable
private fun FolderCrumbSeparator() {
    JIcon(
        icon = PersonaIcons.disclosure,
        contentDescription = null,
        size = Tokens.Size.markS,
        tint = PersonaTheme.palette.ink3,
        decorative = true,
    )
}

@Composable
private fun FolderCrumbButton(
    title: String,
    icon: PhIcon?,
    current: Boolean,
    tag: String,
    onClick: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val textColor = if (current) palette.ink else palette.ink2
    val backgroundModifier = if (current) Modifier.background(palette.surfaceStrong) else Modifier
    Row(
        modifier = Modifier
            .testTag(tag)
            .heightIn(min = Tokens.Size.wellXS)
            .minimumInteractiveComponentSize()
            .clip(PersonaTheme.shapes.controlShape)
            .then(backgroundModifier)
            .clickable(role = Role.Button, onClick = onClick)
            .semantics { selected = current }
            .padding(horizontal = Tokens.Space.s, vertical = Tokens.Space.xs),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
    ) {
        icon?.let {
            JIcon(it, null, size = Tokens.Size.markS, tint = textColor, decorative = true)
        }
        Text(
            text = title,
            style = PersonaTheme.type.caption.copy(
                fontWeight = if (current) FontWeight.SemiBold else FontWeight.Normal,
            ),
            color = textColor,
            maxLines = 1,
            softWrap = false,
            overflow = TextOverflow.Ellipsis,
        )
    }
}

/** Compact subtle folder badge shown on Inbox rows and item headers when filed. */
@Composable
internal fun InboxRowFolderBadge(
    folderPath: String,
    modifier: Modifier = Modifier,
) {
    val leaf = InboxFolders.folderName(folderPath).ifEmpty { folderPath }
    val spoken = stringResource(R.string.inbox_folders_badge_cd, folderPath)
    val palette = PersonaTheme.palette
    Row(
        modifier = modifier
            .padding(top = Tokens.Space.xs)
            .testTag("inbox-row-folder-badge")
            .semantics(mergeDescendants = true) { contentDescription = spoken }
            .clip(PersonaTheme.shapes.chipShape)
            .background(palette.surfaceStrong)
            .padding(horizontal = Tokens.Space.s, vertical = Tokens.Space.xxs),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
    ) {
        JIcon(
            icon = PersonaIcons.folder,
            contentDescription = null,
            size = Tokens.Size.markS,
            tint = palette.ink2,
            decorative = true,
        )
        Text(
            text = leaf,
            style = PersonaTheme.type.micro,
            color = palette.ink2,
            maxLines = 1,
            softWrap = false,
            overflow = TextOverflow.Ellipsis,
        )
    }
}

/**
 * Move-to-Folder bottom sheet: supports typing/editing a nested folder path with live normalization preview,
 * picking from existing folders, explicitly removing from all folders (`""`), or letting AI decide (`null`).
 */
@Composable
internal fun InboxMoveFolderSheet(
    record: InboxRecord,
    knownFolders: List<String>,
    controller: InboxFoldersController,
    onDismiss: () -> Unit,
    onMoved: (InboxRecord) -> Unit = {},
) {
    val locale = currentLocale
    val state = remember(record.item.id) { InboxMoveFolderState(record) }
    val scope = rememberCoroutineScope()
    val res = LocalResources.current
    val feedback = LocalAppFeedback.current
    val haptics = rememberHaptics()
    var activeMove by remember(record.item.id) { mutableStateOf<String?>(null) }

    fun submit(move: InboxFolderMove, tag: String) {
        if (state.busy) return
        state.busy = true
        state.errorMessage = null
        activeMove = tag
        scope.launch {
            try {
                val result = controller.move(record, move)
                result.fold(
                    onSuccess = { updated ->
                        haptics(Haptic.Success)
                        feedback?.notice(moveFolderNotice(res, move, updated), FeedbackStyle.Success)
                        onMoved(updated)
                        onDismiss()
                    },
                    onFailure = { err ->
                        val fallback = res.getString(R.string.inbox_folders_move_failed)
                        if (feedback?.failure(err, operation = true) != true) {
                            state.errorMessage = fallback
                        }
                    },
                )
            } catch (e: CancellationException) {
                throw e
            } finally {
                state.busy = false
                activeMove = null
            }
        }
    }

    val normalized = state.normalizedPath
    val supporting = when {
        state.isInvalidInput -> stringResource(R.string.inbox_folders_path_invalid)
        normalized.isNotEmpty() && normalized != state.pathInput ->
            stringResource(R.string.inbox_folders_path_preview, normalized)
        else -> stringResource(R.string.inbox_folders_path_hint)
    }
    val suggestions = state.filteredSuggestions(knownFolders, controller.folders, locale)

    JSheet(
        onDismiss = onDismiss,
        title = stringResource(R.string.inbox_folders_move_title),
        dismissible = !state.busy,
        scrollable = true,
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .imePadding()
                .testTag("inbox-move-folder-sheet"),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
        ) {
            Text(
                text = record.item.title,
                style = PersonaTheme.type.caption,
                color = PersonaTheme.palette.ink2,
                maxLines = 2,
                overflow = TextOverflow.Ellipsis,
            )
            JTextField(
                value = state.pathInput,
                onValueChange = {
                    state.pathInput = it
                    state.errorMessage = null
                },
                modifier = Modifier
                    .fillMaxWidth()
                    .testTag("inbox-move-folder-input"),
                label = stringResource(R.string.inbox_folders_path_label),
                placeholder = stringResource(R.string.inbox_folders_path_placeholder),
                supportingText = supporting,
                singleLine = true,
                enabled = !state.busy,
                isError = state.isInvalidInput,
                autofill = false,
                keyboardOptions = KeyboardOptions(imeAction = ImeAction.Done),
                keyboardActions = KeyboardActions(
                    onDone = {
                        if (state.canMoveToPath) submit(InboxFolderMove.Set(state.normalizedPath), "path")
                    },
                ),
            )
            state.errorMessage?.let { message ->
                JNotice(message, status = Status.NeedsYou)
            }
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s, Alignment.End),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                JTextButton(
                    text = stringResource(persona.core.designsystem.R.string.designsystem_cancel),
                    onClick = onDismiss,
                    enabled = !state.busy,
                )
                JButton(
                    text = stringResource(R.string.inbox_folders_move_confirm),
                    onClick = { submit(InboxFolderMove.Set(state.normalizedPath), "path") },
                    modifier = Modifier.testTag("inbox-move-folder-confirm"),
                    size = JButtonSize.Medium,
                    enabled = state.canMoveToPath,
                    loading = state.busy && activeMove == "path",
                )
            }
            if (suggestions.isNotEmpty()) {
                Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                    Text(
                        text = stringResource(R.string.inbox_folders_suggestions),
                        style = PersonaTheme.type.caption,
                        color = PersonaTheme.palette.ink3,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                    JGroup(
                        rows = suggestions.map { folder ->
                            {
                                JRow(
                                    title = folder,
                                    modifier = Modifier.testTag("inbox-move-folder-suggestion-$folder"),
                                    leadingIcon = PersonaIcons.folder,
                                    chevron = false,
                                    enabled = !state.busy,
                                    trailing = if (record.item.folder == folder) ({
                                        JIcon(
                                            icon = PersonaIcons.done,
                                            contentDescription = null,
                                            tint = PersonaTheme.palette.accent,
                                            decorative = true,
                                        )
                                    }) else null,
                                    onClick = {
                                        haptics(Haptic.Tap)
                                        state.pathInput = folder
                                        state.errorMessage = null
                                    },
                                )
                            }
                        },
                    )
                }
            }
            Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                JGroup(
                    rows = listOf(
                        {
                            JRow(
                                title = stringResource(R.string.inbox_folders_none),
                                modifier = Modifier.testTag("inbox-move-folder-unfiled"),
                                leadingIcon = PersonaIcons.close,
                                chevron = false,
                                enabled = state.canMarkUnfiled,
                                onClick = { submit(InboxFolderMove.Unfiled, "unfiled") },
                            )
                        },
                        {
                            JRow(
                                title = stringResource(R.string.inbox_folders_auto),
                                modifier = Modifier.testTag("inbox-move-folder-auto"),
                                leadingIcon = PersonaIcons.ai,
                                chevron = false,
                                enabled = state.canLetAiDecide,
                                onClick = { submit(InboxFolderMove.LetAiDecide, "auto") },
                            )
                        },
                    ),
                )
                Text(
                    text = stringResource(R.string.inbox_folders_quick_actions_hint),
                    style = PersonaTheme.type.caption,
                    color = PersonaTheme.palette.ink3,
                )
            }
        }
    }
}

/**
 * Folders settings bottom sheet: toggles automatic folder filing (`enabled`) and edits natural-language folder
 * rules (`rules`) via `GET`/`PUT /api/v1/inbox/folders`, degrading cleanly on older hubs (404/405).
 */
@Composable
internal fun InboxFolderSettingsSheet(
    controller: InboxFoldersController,
    manager: String?,
    onDismiss: () -> Unit,
    contentSource: LarkContentSource? = controller.activeContentSource,
) {
    val scope = rememberCoroutineScope()
    val res = LocalResources.current
    val feedback = LocalAppFeedback.current
    val haptics = rememberHaptics()
    var enabled by remember(controller, manager, contentSource) { mutableStateOf(controller.enabled) }
    var rules by remember(controller, manager, contentSource) { mutableStateOf(controller.rules) }
    var initializedFromState by remember(controller, manager, contentSource) {
        mutableStateOf(controller.loaded && controller.state != null)
    }
    var saveError by remember(controller, manager, contentSource) { mutableStateOf<String?>(null) }

    LaunchedEffect(controller, manager, contentSource) {
        controller.load(manager, contentSource = contentSource)
    }
    LaunchedEffect(controller.state, controller.loaded, manager, contentSource) {
        val current = controller.state
        if (!initializedFromState && controller.loaded && current != null) {
            enabled = current.enabled
            rules = current.rules
            initializedFromState = true
        }
    }

    val busy = controller.savingSettings
    val canSave = initializedFromState && controller.loaded && controller.supported && !busy

    fun retryLoad() {
        scope.launch {
            saveError = null
            initializedFromState = false
            controller.load(manager, force = true, contentSource = contentSource)
            val current = controller.state
            if (controller.loaded && current != null) {
                enabled = current.enabled
                rules = current.rules
                initializedFromState = true
            }
        }
    }

    fun save() {
        if (!canSave) return
        saveError = null
        scope.launch {
            val result = controller.updateSettings(manager, enabled = enabled, rules = rules, contentSource = contentSource)
            result.fold(
                onSuccess = {
                    haptics(Haptic.Success)
                    feedback?.notice(res.getString(R.string.inbox_folders_saved), FeedbackStyle.Success)
                    onDismiss()
                },
                onFailure = { err ->
                    val fallback = res.getString(R.string.inbox_folders_save_failed)
                    if (feedback?.failure(err, operation = true) != true) {
                        saveError = fallback
                    }
                },
            )
        }
    }

    JSheet(
        onDismiss = onDismiss,
        title = stringResource(R.string.inbox_folders_settings_title),
        dismissible = !busy,
        scrollable = true,
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .imePadding()
                .testTag("inbox-folder-settings-sheet"),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
        ) {
            when {
                controller.loading && !controller.loaded -> JLoading()
                !controller.supported -> JNotice(stringResource(R.string.inbox_folders_unsupported))
                controller.loadFailed && !controller.loaded -> JNotice(
                    text = stringResource(R.string.inbox_folders_load_failed),
                    status = Status.NeedsYou,
                    actionLabel = stringResource(R.string.inbox_retry),
                    onAction = ::retryLoad,
                )
                !initializedFromState -> JLoading()
                else -> {
                    JGroup(
                        rows = listOf {
                            JSwitchRow(
                                title = stringResource(R.string.inbox_folders_auto_title),
                                subtitle = stringResource(R.string.inbox_folders_auto_about),
                                checked = enabled,
                                onCheckedChange = { enabled = it },
                                modifier = Modifier.testTag("inbox-folder-settings-toggle"),
                                enabled = !busy,
                                subtitleLines = Int.MAX_VALUE,
                            )
                        },
                    )
                    JTextField(
                        value = rules,
                        onValueChange = {
                            rules = it
                            saveError = null
                        },
                        modifier = Modifier
                            .fillMaxWidth()
                            .testTag("inbox-folder-settings-rules"),
                        label = stringResource(R.string.inbox_folders_rules_label),
                        placeholder = stringResource(R.string.inbox_folders_rules_placeholder),
                        supportingText = stringResource(R.string.inbox_folders_rules_hint),
                        minLines = 4,
                        maxLines = 8,
                        enabled = !busy,
                        autofill = false,
                    )
                    saveError?.let { message ->
                        JNotice(message, status = Status.NeedsYou)
                    }
                    Spacer(Modifier.height(Tokens.Space.xs))
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s, Alignment.End),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        JTextButton(
                            text = stringResource(persona.core.designsystem.R.string.designsystem_cancel),
                            onClick = onDismiss,
                            enabled = !busy,
                        )
                        JButton(
                            text = stringResource(R.string.inbox_folders_save),
                            onClick = ::save,
                            modifier = Modifier.testTag("inbox-folder-settings-save"),
                            size = JButtonSize.Medium,
                            enabled = canSave,
                            loading = busy,
                        )
                    }
                }
            }
        }
    }
}
