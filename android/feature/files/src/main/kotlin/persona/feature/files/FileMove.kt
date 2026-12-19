package persona.feature.files

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextOverflow
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import persona.core.contracts.api.SessionMoveConflictPolicy
import persona.core.designsystem.*
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.R as DesignR

internal data class MoveSource(val path: String, val directory: Boolean) {
    fun contains(folder: String): Boolean =
        directory && FilesPaths.isWithin(FilesPaths.normalize(folder), FilesPaths.normalize(path))

    fun canMoveInto(folder: String): Boolean =
        folder.isNotBlank() && FilesPaths.normalize(folder) != FilesPaths.parent(FilesPaths.normalize(path)) && !contains(folder)
}

internal data class MoveOrCopyRequest(
    val sources: List<MoveSource>,
    val copying: Boolean = false,
) {
    val paths: List<String> get() = sources.map { it.path }

    fun contains(folder: String): Boolean = sources.any { it.contains(folder) }

    fun allAlreadyIn(folder: String): Boolean {
        val norm = FilesPaths.normalize(folder)
        return sources.isNotEmpty() && sources.all { FilesPaths.parent(FilesPaths.normalize(it.path)) == norm }
    }

    fun canLandIn(folder: String): Boolean = when {
        sources.isEmpty() || folder.isBlank() || contains(folder) -> false
        !copying && allAlreadyIn(folder) -> false
        else -> true
    }
}

internal sealed interface FileMove {
    data object Pending : FileMove
    data class Conflict(val sources: List<MoveSource>, val directory: String, val name: String) : FileMove
}

/** Browse folders independently of the Files view behind the sheet, for Move… or Copy to…. */
@Composable
internal fun MoveDestinationSheet(
    request: MoveOrCopyRequest,
    controller: FilesController,
    hidden: Boolean,
    onDismiss: () -> Unit,
    onConfirm: (String) -> Unit,
) {
    val scope = rememberCoroutineScope()
    val browser = remember(controller, request) { controller.destinationBrowser(scope) }
    val state by browser.state.collectAsStateWithLifecycle()
    val firstSource = request.sources.firstOrNull()
    LaunchedEffect(browser) {
        browser.directory(firstSource?.let { FilesPaths.parent(it.path) } ?: controller.cwd)
    }
    val listing = state.directory
    val here = state.here
    val folders = remember(listing, hidden) {
        listing?.entries.orEmpty().filter { it.dir && (hidden || !it.name.startsWith('.')) }.sortedBy { it.name.lowercase() }
    }
    val ready = listing != null && !state.directoryLoading && state.directoryError == null
    val canLandHere = ready && request.canLandIn(here)
    val sheetTitle = when {
        request.copying && request.sources.size == 1 ->
            stringResource(R.string.files_copy_title, FilesPaths.name(request.sources.first().path))
        request.copying ->
            pluralStringResource(R.plurals.files_copy_many_title, request.sources.size, request.sources.size)
        request.sources.size == 1 ->
            stringResource(R.string.files_move_title, FilesPaths.name(request.sources.first().path))
        else ->
            pluralStringResource(R.plurals.files_move_many_title, request.sources.size, request.sources.size)
    }
    JSheet(
        onDismiss,
        modifier = Modifier.imePadding().testTag("files-move-destination"),
        title = sheetTitle,
    ) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text(here, Modifier.weight(1f), style = PersonaTheme.type.callout, color = PersonaTheme.palette.ink2,
                maxLines = 1, overflow = TextOverflow.MiddleEllipsis)
            JIconButton(PersonaIcons.queueUp, stringResource(R.string.files_up), browser::up, enabled = state.parent != null)
        }
        key(here) {
            LazyColumn(Modifier.fillMaxWidth().weight(1f, fill = false)) {
                val error = state.directoryError
                when {
                    error != null -> item {
                        RetryState(stringResource(R.string.files_folder_failed), error) { browser.directory() }
                    }
                    !ready -> item { Loading() }
                    else -> {
                        if (folders.isEmpty() && listing?.truncated != true) {
                            item { Notice(stringResource(R.string.files_move_no_folders), padded = false) }
                        }
                        itemsIndexed(folders, key = { _, folder -> folder.name }) { index, folder ->
                            val path = joinRemotePath(here, folder.name)
                            val blocked = request.contains(path)
                            JGroupItem(GroupPosition.of(index, folders.size)) {
                                JRow(folder.name, leadingIcon = PersonaIcons.folder, onClick = { browser.directory(path) },
                                    enabled = !blocked, chevron = !blocked)
                            }
                        }
                        if (listing?.truncated == true) item {
                            Notice(stringResource(R.string.files_too_many, LocalizedFormats.number(MAX_LISTED, currentLocale)), padded = false)
                        }
                    }
                }
            }
        }
        if (ready && !canLandHere) {
            val noticeRes = when {
                request.contains(here) && request.copying -> R.string.files_copy_inside_itself
                request.contains(here) -> R.string.files_move_inside_itself
                else -> R.string.files_move_same_folder
            }
            Notice(stringResource(noticeRes), padded = false)
        }
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
            JButton(stringResource(DesignR.string.designsystem_cancel), onDismiss, Modifier.weight(1f), kind = JButtonKind.Secondary)
            JButton(
                stringResource(if (request.copying) R.string.files_copy_here else R.string.files_move_here),
                { onConfirm(here) },
                Modifier.weight(1f),
                enabled = canLandHere,
            )
        }
    }
}

@Composable
internal fun MoveConflictDialog(conflict: FileMove.Conflict, answer: (SessionMoveConflictPolicy?) -> Unit) {
    val cancel = { answer(null) }
    JDialog(cancel, title = stringResource(R.string.files_edit_exists, conflict.name),
        text = stringResource(R.string.files_move_conflict_message), dismiss = null) {
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
            JButton(stringResource(R.string.files_move_keep_both), { answer(SessionMoveConflictPolicy.KeepBoth) }, Modifier.fillMaxWidth())
            JButton(stringResource(R.string.files_move_replace), { answer(SessionMoveConflictPolicy.Replace) }, Modifier.fillMaxWidth(),
                kind = JButtonKind.Destructive)
            JButton(stringResource(DesignR.string.designsystem_cancel), cancel, Modifier.fillMaxWidth(), kind = JButtonKind.Secondary)
        }
    }
}
