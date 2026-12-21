package persona.feature.files

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardCapitalization
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import persona.core.designsystem.JBottomBar
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JDialog
import persona.core.designsystem.JIcon
import persona.core.designsystem.JSheet
import persona.core.designsystem.JTextButton
import persona.core.designsystem.JTextField
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.R as DesignR
import persona.core.designsystem.Tokens
import persona.core.designsystem.currentLocale
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.icons.PhIcon

/** Kind of long-running remote file operation tracked in the Files browser bottom bar. */
internal enum class RemoteFileOperationKind {
    Copy,
    Duplicate,
    Compress,
}

/** Progress snapshot of a running copy, duplicate, or compress operation. */
internal data class RemoteFileOperationProgress(
    val operationId: String,
    val kind: RemoteFileOperationKind,
    val label: String,
    val filesDone: Int = 0,
    val filesTotal: Int = 0,
    val bytesDone: Long = 0L,
    val bytesTotal: Long = 0L,
    val serverProgressConfirmed: Boolean = false,
) {
    val fraction: Float?
        get() = when {
            bytesTotal > 0L -> (bytesDone.toDouble() / bytesTotal.toDouble()).toFloat().coerceIn(0f, 1f)
            filesTotal > 0 -> (filesDone.toDouble() / filesTotal.toDouble()).toFloat().coerceIn(0f, 1f)
            else -> null
        }
}

/** User choice when `POST /files/copy` returns `409 exists`. */
internal enum class CopyConflictChoice {
    KeepBoth,
    Replace,
    Skip,
    Cancel,
}

/** Pending destination-collision prompt for an active copy operation. */
internal data class CopyConflictState(
    val sources: List<MoveSource>,
    val remainingPaths: List<String>,
    val directory: String,
    val name: String,
    val skippedCount: Int = 0,
)

/** Validates a user-entered ZIP archive name before sending `POST /files/zip`. */
internal fun compressArchiveNameProblem(raw: String): NameProblem? {
    val trimmed = raw.trim()
    nameProblem(trimmed)?.let { return it }
    val stem = if (trimmed.endsWith(".zip", ignoreCase = true)) trimmed.dropLast(4).trim() else trimmed
    return if (stem.isEmpty()) NameProblem.Empty else null
}

/** Sheet for naming a ZIP archive created in the current folder (`POST /files/zip`). */
@Composable
internal fun CompressArchiveSheet(
    folderName: String,
    initialName: String,
    onCompress: (archiveName: String) -> Unit,
    onDismiss: () -> Unit,
) {
    val resources = LocalResources.current
    var name by rememberSaveable(folderName, initialName) { mutableStateOf(initialName) }
    var error by remember(folderName, initialName) { mutableStateOf<String?>(null) }

    val submit: () -> Unit = {
        val trimmed = name.trim()
        val problem = compressArchiveNameProblem(trimmed)
        if (problem != null) {
            error = nameProblemText(resources, problem)
        } else {
            val archiveName = FilesPaths.ensureZipExtension(trimmed)
            onDismiss()
            onCompress(archiveName)
        }
    }

    JSheet(
        onDismiss = onDismiss,
        modifier = Modifier.imePadding().testTag("files-compress-sheet"),
        title = stringResource(R.string.files_compress_title),
    ) {
        Text(
            stringResource(R.string.files_compress_hint, folderName),
            style = PersonaTheme.type.callout,
            color = PersonaTheme.palette.ink2,
        )
        Spacer(Modifier.height(Tokens.Space.m))
        JTextField(
            value = name,
            onValueChange = {
                name = it
                if (error != null) error = null
            },
            modifier = Modifier.fillMaxWidth().testTag("files-compress-field"),
            label = stringResource(R.string.files_compress_name),
            supportingText = error,
            singleLine = true,
            isError = error != null,
            autofill = false,
            keyboardOptions = KeyboardOptions(
                capitalization = KeyboardCapitalization.None,
                autoCorrectEnabled = false,
                imeAction = ImeAction.Done,
            ),
            keyboardActions = KeyboardActions(onDone = { submit() }),
        )
        Spacer(Modifier.height(Tokens.Space.l))
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            JButton(
                text = stringResource(DesignR.string.designsystem_cancel),
                onClick = onDismiss,
                modifier = Modifier.weight(1f),
                kind = JButtonKind.Secondary,
            )
            JButton(
                text = stringResource(R.string.files_compress),
                onClick = submit,
                modifier = Modifier.weight(1f).testTag("files-compress-submit"),
            )
        }
    }
}

/** Conflict resolution dialog for `POST /files/copy` (`409 exists`): Keep Both, Replace, Skip, or Cancel. */
@Composable
internal fun CopyConflictDialog(
    conflict: CopyConflictState,
    onChoice: (CopyConflictChoice) -> Unit,
) {
    val cancel = { onChoice(CopyConflictChoice.Cancel) }
    JDialog(
        onDismiss = cancel,
        title = stringResource(R.string.files_edit_exists, conflict.name),
        text = stringResource(R.string.files_copy_conflict_message),
        dismiss = null,
    ) {
        Column(
            modifier = Modifier.imePadding().testTag("files-copy-conflict-dialog"),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            JButton(
                text = stringResource(R.string.files_move_keep_both),
                onClick = { onChoice(CopyConflictChoice.KeepBoth) },
                modifier = Modifier.fillMaxWidth().testTag("files-copy-conflict-keep"),
            )
            JButton(
                text = stringResource(R.string.files_move_replace),
                onClick = { onChoice(CopyConflictChoice.Replace) },
                modifier = Modifier.fillMaxWidth().testTag("files-copy-conflict-replace"),
                kind = JButtonKind.Destructive,
            )
            JButton(
                text = stringResource(R.string.files_copy_skip),
                onClick = { onChoice(CopyConflictChoice.Skip) },
                modifier = Modifier.fillMaxWidth().testTag("files-copy-conflict-skip"),
                kind = JButtonKind.Secondary,
            )
            JButton(
                text = stringResource(DesignR.string.designsystem_cancel),
                onClick = cancel,
                modifier = Modifier.fillMaxWidth().testTag("files-copy-conflict-cancel"),
                kind = JButtonKind.Secondary,
            )
        }
    }
}

/** Bottom progress bar shown while a remote copy, duplicate, or compress operation runs on the computer. */
@Composable
internal fun FileOperationBar(
    progress: RemoteFileOperationProgress,
    onCancel: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    val locale = currentLocale
    val status = when {
        progress.filesTotal > 0 && progress.bytesTotal > 0L -> stringResource(
            R.string.files_op_progress_items_bytes,
            progress.filesDone,
            progress.filesTotal,
            fileSize(progress.bytesDone, locale),
            fileSize(progress.bytesTotal, locale),
        )
        progress.filesTotal > 0 -> stringResource(
            R.string.files_op_progress_items,
            progress.filesDone,
            progress.filesTotal,
        )
        progress.bytesTotal > 0L -> stringResource(
            R.string.files_op_progress_bytes,
            fileSize(progress.bytesDone, locale),
            fileSize(progress.bytesTotal, locale),
        )
        else -> stringResource(
            when (progress.kind) {
                RemoteFileOperationKind.Copy -> R.string.files_copying_on_computer
                RemoteFileOperationKind.Duplicate -> R.string.files_duplicating_on_computer
                RemoteFileOperationKind.Compress -> R.string.files_compressing_on_computer
            },
        )
    }
    val icon = when (progress.kind) {
        RemoteFileOperationKind.Copy, RemoteFileOperationKind.Duplicate -> PersonaIcons.copy
        RemoteFileOperationKind.Compress -> PersonaIcons.archive
    }
    JBottomBar(modifier.testTag("files-operation-progress").semantics { liveRegion = LiveRegionMode.Polite }) {
        Row(
            Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.m),
        ) {
            JIcon(icon, null, tint = palette.accent, decorative = true)
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
                Text(
                    progress.label,
                    style = PersonaTheme.type.bodyStrong,
                    color = palette.ink,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                Text(
                    status,
                    style = PersonaTheme.type.caption,
                    color = palette.ink2,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                progress.fraction?.let { fraction ->
                    Box(Modifier.fillMaxWidth().height(Tokens.Size.bar).clip(CircleShape).background(palette.line)) {
                        Box(Modifier.fillMaxWidth(fraction).fillMaxHeight().background(palette.accent, CircleShape))
                    }
                }
            }
            JTextButton(
                stringResource(R.string.files_download_cancel),
                onCancel,
                modifier = Modifier.testTag("files-operation-cancel"),
            )
        }
    }
}

/** Header row replacing breadcrumbs while multi-selection mode is active. */
@Composable
internal fun FileSelectionHeader(
    selectedCount: Int,
    allSelected: Boolean,
    onCancel: () -> Unit,
    onToggleAll: () -> Unit,
    modifier: Modifier = Modifier,
) {
    Row(
        modifier = modifier.fillMaxWidth().testTag("files-selection-header"),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
    ) {
        JTextButton(
            text = stringResource(DesignR.string.designsystem_cancel),
            onClick = onCancel,
            modifier = Modifier.testTag("files-selection-cancel"),
        )
        Text(
            text = pluralStringResource(R.plurals.files_selected_count, selectedCount, selectedCount),
            modifier = Modifier.weight(1f),
            style = PersonaTheme.type.bodyStrong,
            color = PersonaTheme.palette.ink,
            textAlign = TextAlign.Center,
            maxLines = 1,
            softWrap = false,
            overflow = TextOverflow.Ellipsis,
        )
        JTextButton(
            text = stringResource(if (allSelected) R.string.files_deselect_all else R.string.files_select_all),
            onClick = onToggleAll,
            modifier = Modifier.testTag("files-selection-toggle-all"),
        )
    }
}

/** Leading check mark drawn for each row while multi-selection mode is active. */
@Composable
internal fun FileSelectionMark(selected: Boolean) {
    val palette = PersonaTheme.palette
    if (selected) {
        JIcon(PersonaIcons.successFilled, null, size = Tokens.Size.iconXS, tint = palette.accent, decorative = true)
    } else {
        Box(
            Modifier
                .size(Tokens.Size.iconXS)
                .border(Tokens.Size.lineMedium, palette.line, CircleShape),
        )
    }
}

/** Bottom 5-action bar shown while multi-selecting items in the Files browser. */
@Composable
internal fun FileSelectionBar(
    hasSelection: Boolean,
    downloadAsZip: Boolean,
    canDownload: Boolean,
    canCopy: Boolean,
    canMove: Boolean,
    canCompress: Boolean,
    canTrash: Boolean,
    busy: Boolean,
    onDownload: () -> Unit,
    onCopy: () -> Unit,
    onMove: () -> Unit,
    onCompress: () -> Unit,
    onTrash: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val actionsEnabled = hasSelection && !busy
    JBottomBar(modifier.testTag("files-selection-bar")) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.flush),
        ) {
            SelectionActionButton(
                icon = PersonaIcons.down,
                label = stringResource(if (downloadAsZip) R.string.files_select_bar_zip else R.string.files_select_bar_download),
                enabled = hasSelection && canDownload,
                onClick = onDownload,
                modifier = Modifier.weight(1f).testTag("files-select-download"),
            )
            if (canCopy) {
                SelectionActionButton(
                    icon = PersonaIcons.copy,
                    label = stringResource(R.string.files_select_bar_copy),
                    enabled = actionsEnabled,
                    onClick = onCopy,
                    modifier = Modifier.weight(1f).testTag("files-select-copy"),
                )
            }
            if (canMove) {
                SelectionActionButton(
                    icon = PersonaIcons.folder,
                    label = stringResource(R.string.files_select_bar_move),
                    enabled = actionsEnabled,
                    onClick = onMove,
                    modifier = Modifier.weight(1f).testTag("files-select-move"),
                )
            }
            if (canCompress) {
                SelectionActionButton(
                    icon = PersonaIcons.archive,
                    label = stringResource(R.string.files_select_bar_compress),
                    enabled = actionsEnabled,
                    onClick = onCompress,
                    modifier = Modifier.weight(1f).testTag("files-select-compress"),
                )
            }
            if (canTrash) {
                SelectionActionButton(
                    icon = PersonaIcons.delete,
                    label = stringResource(R.string.files_select_bar_trash),
                    enabled = actionsEnabled,
                    destructive = true,
                    onClick = onTrash,
                    modifier = Modifier.weight(1f).testTag("files-select-trash"),
                )
            }
        }
    }
}

@Composable
private fun SelectionActionButton(
    icon: PhIcon,
    label: String,
    enabled: Boolean,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    destructive: Boolean = false,
) {
    val palette = PersonaTheme.palette
    val tint = when {
        !enabled -> palette.ink3
        destructive -> palette.danger.text
        else -> palette.accent
    }
    Column(
        modifier = modifier
            .clip(RoundedCornerShape(PersonaTheme.shapes.control))
            .clickable(enabled = enabled, role = Role.Button, onClick = onClick)
            .padding(vertical = Tokens.Space.xs),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
    ) {
        JIcon(icon, null, size = Tokens.Size.iconXS, tint = tint, decorative = true)
        Text(
            text = label,
            style = PersonaTheme.type.micro,
            color = tint,
            maxLines = 1,
            softWrap = false,
            overflow = TextOverflow.Ellipsis,
        )
    }
}
