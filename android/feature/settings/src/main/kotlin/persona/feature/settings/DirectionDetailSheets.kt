package persona.feature.settings

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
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
import androidx.compose.ui.text.style.TextOverflow
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import persona.core.contracts.api.AssistantGovernanceBounds
import persona.core.contracts.api.DirectionFiledSession
import persona.core.contracts.api.DirectionNotesConflictException
import persona.core.contracts.api.DirectionNotesResult
import persona.core.contracts.api.ExternalDirectionInfo
import persona.core.contracts.api.ExternalSourcesApi
import persona.core.contracts.api.isDirectionWriteForbidden
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JCard
import persona.core.designsystem.JDialog
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JIcon
import persona.core.designsystem.JNotice
import persona.core.designsystem.JRow
import persona.core.designsystem.JSheet
import persona.core.designsystem.JTextField
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.core.domain.externalsources.ExternalSourcesDraft

/** Bottom sheet for renaming a direction (`PUT /api/v1/assistant/directions/{id}/name`). */
@Composable
internal fun DirectionRenameSheet(
    api: ExternalSourcesApi,
    directionId: String,
    initialName: String,
    onDismiss: () -> Unit,
    onRenamed: (String) -> Unit,
    onWriteForbidden: () -> Unit,
) {
    val res = LocalResources.current
    val scope = rememberCoroutineScope()
    var name by rememberSaveable(directionId, initialName) { mutableStateOf(initialName) }
    var saving by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    var confirmDiscard by remember { mutableStateOf(false) }

    val normalized = ExternalSourcesDraft.normalizeDirectionName(name)
    val initialNormalized = ExternalSourcesDraft.normalizeDirectionName(initialName)
    val charCount = normalized.codePointCount(0, normalized.length)
    val isEmpty = normalized.isEmpty()
    val tooLong = charCount > AssistantGovernanceBounds.DIRECTION_NAME_MAX
    val dirty = normalized != initialNormalized
    val canSave = !saving && dirty && !isEmpty && !tooLong

    val requestClose: () -> Unit = {
        if (saving) Unit
        else if (dirty) confirmDiscard = true
        else onDismiss()
    }

    JSheet(
        onDismiss = onDismiss,
        title = stringResource(R.string.settings_dir_rename),
        dismissible = !saving && !dirty,
        onBlockedDismiss = { if (!saving) confirmDiscard = true },
        scrollable = true,
        modifier = Modifier.imePadding().testTag("direction-rename-sheet"),
    ) {
        error?.let { err ->
            JNotice(text = err, status = Status.NeedsYou, modifier = Modifier.testTag("direction-rename-error"))
            Spacer(Modifier.height(Tokens.Space.m))
        }
        JTextField(
            value = name,
            onValueChange = {
                name = it
                error = null
            },
            modifier = Modifier.fillMaxWidth().testTag("direction-rename-input"),
            label = stringResource(R.string.settings_dir_rename_label),
            placeholder = stringResource(R.string.settings_dir_rename_placeholder),
            supportingText = when {
                isEmpty -> stringResource(R.string.settings_dir_rename_empty_error)
                tooLong -> stringResource(R.string.settings_dir_rename_too_long, AssistantGovernanceBounds.DIRECTION_NAME_MAX)
                else -> stringResource(R.string.settings_dir_rename_count, charCount, AssistantGovernanceBounds.DIRECTION_NAME_MAX)
            },
            singleLine = true,
            isError = isEmpty || tooLong,
            enabled = !saving,
        )
        Spacer(Modifier.height(Tokens.Space.l))
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
            JButton(
                text = stringResource(R.string.settings_ext_src_cancel),
                onClick = requestClose,
                modifier = Modifier.weight(1f).testTag("direction-rename-cancel"),
                kind = JButtonKind.Secondary,
                enabled = !saving,
            )
            JButton(
                text = stringResource(R.string.settings_ext_src_save),
                onClick = {
                    if (!canSave) return@JButton
                    scope.launch {
                        saving = true
                        error = null
                        try {
                            val kept = api.renameDirection(directionId, normalized)
                            onRenamed(kept)
                        } catch (e: CancellationException) {
                            throw e
                        } catch (e: Exception) {
                            if (isDirectionWriteForbidden(e)) {
                                onWriteForbidden()
                                onDismiss()
                            } else {
                                error = ExternalSourcesText.writeErrorText(res, e)
                            }
                        } finally {
                            saving = false
                        }
                    }
                },
                modifier = Modifier.weight(1f).testTag("direction-rename-save"),
                kind = JButtonKind.Primary,
                enabled = canSave,
                loading = saving,
            )
        }
    }

    if (confirmDiscard) {
        DirectionDiscardDialog(
            onDismiss = { confirmDiscard = false },
            onDiscard = {
                confirmDiscard = false
                onDismiss()
            },
        )
    }
}

private data class NotesConflictState(
    val message: String,
    val serverNotes: String,
    val serverNotesAt: String?,
)

/**
 * Bottom sheet for editing a direction's standing notes (`PUT /api/v1/assistant/directions/{id}/notes`),
 * sending the revision timestamp `notes_at` and surfacing 409 `notes_changed` conflicts without losing local edits.
 */
@Composable
internal fun DirectionNotesSheet(
    api: ExternalSourcesApi,
    directionId: String,
    initialNotes: String,
    initialNotesAt: String?,
    onDismiss: () -> Unit,
    onSaved: (DirectionNotesResult) -> Unit,
    onWriteForbidden: () -> Unit,
) {
    val res = LocalResources.current
    val scope = rememberCoroutineScope()
    var baselineNotes by rememberSaveable(directionId, initialNotes, initialNotesAt) { mutableStateOf(initialNotes) }
    var baseNotesAt by rememberSaveable(directionId, initialNotes, initialNotesAt) { mutableStateOf(initialNotesAt) }
    var text by rememberSaveable(directionId, initialNotes, initialNotesAt) { mutableStateOf(initialNotes) }
    var saving by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    var conflict by remember { mutableStateOf<NotesConflictState?>(null) }
    var confirmDiscard by remember { mutableStateOf(false) }

    val charCount = text.codePointCount(0, text.length)
    val tooLong = charCount > AssistantGovernanceBounds.DIRECTION_NOTES_MAX
    val dirty = text != baselineNotes
    val canSave = !saving && dirty && !tooLong

    val saveWith: (String?) -> Unit = { expectedAt ->
        scope.launch {
            saving = true
            error = null
            try {
                val result = api.updateDirectionNotes(directionId, text, expectedAt)
                conflict = null
                baselineNotes = result.notes
                baseNotesAt = result.notesAt
                onSaved(result)
            } catch (e: CancellationException) {
                throw e
            } catch (e: DirectionNotesConflictException) {
                conflict = NotesConflictState(
                    message = e.message.orEmpty(),
                    serverNotes = e.currentNotes,
                    serverNotesAt = e.currentNotesAt,
                )
            } catch (e: Exception) {
                if (isDirectionWriteForbidden(e)) {
                    onWriteForbidden()
                    onDismiss()
                } else {
                    error = ExternalSourcesText.writeErrorText(res, e)
                }
            } finally {
                saving = false
            }
        }
    }

    val requestClose: () -> Unit = {
        if (saving) Unit
        else if (dirty) confirmDiscard = true
        else onDismiss()
    }

    JSheet(
        onDismiss = onDismiss,
        title = stringResource(R.string.settings_dir_notes_sheet_title),
        dismissible = !saving && !dirty,
        onBlockedDismiss = { if (!saving) confirmDiscard = true },
        scrollable = true,
        modifier = Modifier.imePadding().testTag("direction-notes-sheet"),
    ) {
        conflict?.let { c ->
            NotesConflictCard(
                conflict = c,
                saving = saving,
                tooLong = tooLong,
                onLoadLatest = {
                    text = c.serverNotes
                    baselineNotes = c.serverNotes
                    baseNotesAt = c.serverNotesAt
                    conflict = null
                    error = null
                },
                onOverwrite = { saveWith(c.serverNotesAt) },
            )
            Spacer(Modifier.height(Tokens.Space.m))
        }
        error?.let { err ->
            JNotice(text = err, status = Status.NeedsYou, modifier = Modifier.testTag("direction-notes-error"))
            Spacer(Modifier.height(Tokens.Space.m))
        }
        JTextField(
            value = text,
            onValueChange = {
                text = it
                error = null
            },
            modifier = Modifier.fillMaxWidth().testTag("direction-notes-input"),
            label = stringResource(R.string.settings_dir_notes_field_label),
            placeholder = stringResource(R.string.settings_dir_notes_placeholder),
            supportingText = if (tooLong) {
                stringResource(R.string.settings_dir_notes_too_long, AssistantGovernanceBounds.DIRECTION_NOTES_MAX)
            } else {
                stringResource(R.string.settings_dir_rename_count, charCount, AssistantGovernanceBounds.DIRECTION_NOTES_MAX)
            },
            minLines = 6,
            maxLines = 12,
            isError = tooLong,
            enabled = !saving,
            readingContent = true,
        )
        Spacer(Modifier.height(Tokens.Space.m))
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
            if (text.isNotEmpty()) {
                JButton(
                    text = stringResource(R.string.settings_dir_notes_clear),
                    onClick = {
                        text = ""
                        error = null
                    },
                    kind = JButtonKind.Quiet,
                    enabled = !saving,
                    modifier = Modifier.testTag("direction-notes-clear"),
                )
            }
            JButton(
                text = stringResource(R.string.settings_ext_src_cancel),
                onClick = requestClose,
                modifier = Modifier.weight(1f).testTag("direction-notes-cancel"),
                kind = JButtonKind.Secondary,
                enabled = !saving,
            )
            JButton(
                text = stringResource(R.string.settings_ext_src_save),
                onClick = { if (canSave) saveWith(baseNotesAt) },
                modifier = Modifier.weight(1f).testTag("direction-notes-save"),
                kind = JButtonKind.Primary,
                enabled = canSave,
                loading = saving,
            )
        }
    }

    if (confirmDiscard) {
        DirectionDiscardDialog(
            onDismiss = { confirmDiscard = false },
            onDiscard = {
                confirmDiscard = false
                onDismiss()
            },
        )
    }
}

@Composable
private fun NotesConflictCard(
    conflict: NotesConflictState,
    saving: Boolean,
    tooLong: Boolean,
    onLoadLatest: () -> Unit,
    onOverwrite: () -> Unit,
) {
    val palette = PersonaTheme.palette
    JCard(modifier = Modifier.testTag("direction-notes-conflict"), status = Status.NeedsYou) {
        Text(
            text = stringResource(R.string.settings_dir_notes_conflict_title),
            style = PersonaTheme.type.headline,
            color = palette.danger.text,
        )
        Spacer(Modifier.height(Tokens.Space.xs))
        Text(
            text = stringResource(R.string.settings_dir_notes_conflict_body),
            style = PersonaTheme.type.caption,
            color = palette.ink2,
        )
        Spacer(Modifier.height(Tokens.Space.s))
        Text(
            text = stringResource(R.string.settings_dir_notes_conflict_latest),
            style = PersonaTheme.type.label,
            color = palette.ink3,
        )
        Spacer(Modifier.height(Tokens.Space.xxs))
        Text(
            text = conflict.serverNotes.ifBlank { stringResource(R.string.settings_dir_notes_conflict_empty_server) },
            style = PersonaTheme.type.caption,
            color = palette.ink,
            maxLines = 4,
            overflow = TextOverflow.Ellipsis,
            modifier = Modifier.testTag("direction-notes-conflict-server-preview"),
        )
        Spacer(Modifier.height(Tokens.Space.m))
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
            JButton(
                text = stringResource(R.string.settings_dir_notes_load_latest),
                onClick = onLoadLatest,
                modifier = Modifier.weight(1f).testTag("direction-notes-load-latest"),
                kind = JButtonKind.Secondary,
                size = JButtonSize.Small,
                enabled = !saving,
            )
            JButton(
                text = stringResource(R.string.settings_dir_notes_overwrite),
                onClick = onOverwrite,
                modifier = Modifier.weight(1f).testTag("direction-notes-overwrite"),
                kind = JButtonKind.Destructive,
                size = JButtonSize.Small,
                enabled = !saving && !tooLong,
            )
        }
    }
}

/** Row action sheet for a filed session: move to another direction or remove from this direction. */
@Composable
internal fun DirectionSessionActionsSheet(
    sessionTitle: String,
    onDismiss: () -> Unit,
    onMoveToOther: () -> Unit,
    onRemove: () -> Unit,
) {
    JSheet(
        onDismiss = onDismiss,
        title = sessionTitle,
        modifier = Modifier.testTag("direction-session-actions-sheet"),
    ) {
        JGroupItem(GroupPosition.of(0, 2)) {
            JRow(
                title = stringResource(R.string.settings_dir_sessions_move_to_other),
                leadingIcon = PersonaIcons.folder,
                onClick = {
                    onDismiss()
                    onMoveToOther()
                },
                modifier = Modifier.testTag("direction-session-move-action"),
            )
        }
        JGroupItem(GroupPosition.of(1, 2)) {
            JRow(
                title = stringResource(R.string.settings_dir_sessions_remove),
                leadingIcon = PersonaIcons.close,
                destructive = true,
                chevron = false,
                onClick = {
                    onDismiss()
                    onRemove()
                },
                modifier = Modifier.testTag("direction-session-remove-action"),
            )
        }
    }
}

/** Bottom sheet for picking a target direction (or removing from direction) for a filed session. */
@Composable
internal fun MoveToDirectionSheet(
    session: DirectionFiledSession,
    sessionTitle: String,
    currentDirectionId: String,
    directions: List<ExternalDirectionInfo>,
    busy: Boolean,
    onDismiss: () -> Unit,
    onPick: (targetDirectionId: String, targetName: String?) -> Unit,
) {
    val activeDirections = remember(directions) { directions.filter { !it.ended && it.id.isNotBlank() } }
    val untitled = stringResource(R.string.settings_ext_src_untitled)

    JSheet(
        onDismiss = onDismiss,
        title = stringResource(R.string.settings_dir_sessions_move_title),
        dismissible = !busy,
        scrollable = true,
        modifier = Modifier.testTag("move-to-direction-sheet"),
    ) {
        Text(
            text = sessionTitle,
            style = PersonaTheme.type.caption,
            color = PersonaTheme.palette.ink2,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
        Spacer(Modifier.height(Tokens.Space.m))
        if (activeDirections.isEmpty()) {
            Text(
                text = stringResource(R.string.settings_dir_sessions_no_directions),
                style = PersonaTheme.type.body,
                color = PersonaTheme.palette.ink3,
                modifier = Modifier.padding(vertical = Tokens.Space.s),
            )
        } else {
            Column {
                activeDirections.forEachIndexed { index, dir ->
                    val label = dir.displayTitle.ifBlank { untitled }
                    val isCurrent = dir.id == currentDirectionId
                    JGroupItem(GroupPosition.of(index, activeDirections.size)) {
                        JRow(
                            title = label,
                            leadingIcon = PersonaIcons.goal,
                            trailing = if (isCurrent) ({
                                JIcon(PersonaIcons.done, null, tint = PersonaTheme.palette.accent, decorative = true)
                            }) else null,
                            chevron = false,
                            enabled = !busy,
                            selected = isCurrent,
                            onClick = { onPick(dir.id, label) },
                            modifier = Modifier.testTag("move-direction-choice-${dir.id}"),
                        )
                    }
                }
            }
        }
        Spacer(Modifier.height(Tokens.Space.m))
        JGroupItem(GroupPosition.Single) {
            JRow(
                title = stringResource(R.string.settings_dir_sessions_on_its_own),
                leadingIcon = PersonaIcons.close,
                chevron = false,
                enabled = !busy,
                onClick = { onPick("", null) },
                modifier = Modifier.testTag("move-direction-choice-none"),
            )
        }
        Spacer(Modifier.height(Tokens.Space.m))
        JButton(
            text = stringResource(R.string.settings_ext_src_cancel),
            onClick = onDismiss,
            modifier = Modifier.fillMaxWidth().testTag("move-direction-cancel"),
            kind = JButtonKind.Secondary,
            enabled = !busy,
        )
    }
}

@Composable
private fun DirectionDiscardDialog(
    onDismiss: () -> Unit,
    onDiscard: () -> Unit,
) {
    JDialog(
        onDismiss = onDismiss,
        title = stringResource(R.string.settings_dir_discard_title),
        text = stringResource(R.string.settings_dir_discard_body),
        confirm = stringResource(R.string.settings_dir_discard_confirm) to onDiscard,
        dismiss = stringResource(R.string.settings_ext_src_cancel) to onDismiss,
        destructive = true,
    )
}
