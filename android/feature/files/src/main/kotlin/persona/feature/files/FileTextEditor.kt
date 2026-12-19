package persona.feature.files

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.Stable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.TextRange
import androidx.compose.ui.text.input.OffsetMapping
import androidx.compose.ui.text.input.TextFieldValue
import androidx.compose.ui.text.input.TransformedText
import androidx.compose.ui.text.input.VisualTransformation
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import persona.core.contracts.api.SessionFileChangedException
import persona.core.contracts.api.SessionFileContent
import persona.core.contracts.api.SessionFileExistsException
import persona.core.contracts.api.SessionFileWriteOptions
import persona.core.designsystem.FeedbackStyle
import persona.core.designsystem.Haptic
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JChip
import persona.core.designsystem.JDialog
import persona.core.designsystem.JDivider
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JPage
import persona.core.designsystem.JTextField
import persona.core.designsystem.LocalAppFeedback
import persona.core.designsystem.LocalizedFormats
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.R as DesignR
import persona.core.designsystem.Tokens
import persona.core.designsystem.currentLocale
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.pagePadding
import persona.core.designsystem.rememberHaptics

internal sealed interface EditorDialogState {
    data object Discard : EditorDialogState
    data class Changed(val revision: String?, val mtime: String?) : EditorDialogState
    data class Overwrite(val revision: String?, val mtime: String?) : EditorDialogState
}

@Stable
internal class FileEditorState(
    val file: SessionFileContent,
    val path: String,
    initialFindVisible: Boolean = false,
    initialFindQuery: String = "",
    initialReplaceText: String = "",
) {
    private val openedRaw: String = file.text.orEmpty()
    val prepared: PreparedEditText = prepareEditText(openedRaw)
    val openedSha256: String = sha256Hex(openedRaw)
    var revision: String? = file.revision
    private val history = UndoHistory(prepared.body)

    var value by mutableStateOf(TextFieldValue(prepared.body))
        private set
    var canUndo by mutableStateOf(false)
        private set
    var saving by mutableStateOf(false)
    var savingCopy by mutableStateOf(false)
    var findVisible by mutableStateOf(initialFindVisible)
    var findQuery by mutableStateOf(initialFindQuery)
    var replaceText by mutableStateOf(initialReplaceText)
    var matchCase by mutableStateOf(false)
    var activeMatchIndex by mutableIntStateOf(0)
    var dialog by mutableStateOf<EditorDialogState?>(null)

    val dirty: Boolean get() = value.text != prepared.body
    val lineCount: Int get() = value.text.count { it == '\n' } + 1
    val matches: List<IntRange> get() = TextSearchEngine.findMatches(value.text, findQuery, matchCase)
    val fileName: String get() = file.name.ifEmpty { FilesPaths.name(path) }

    fun updateText(next: TextFieldValue) {
        if (next.text != value.text) {
            history.record(next.text)
            canUndo = history.canUndo
        }
        value = next
        clampMatchIndex()
    }

    fun undo() {
        val previous = history.undo() ?: return
        canUndo = history.canUndo
        value = TextFieldValue(previous, selection = TextRange(previous.length))
        clampMatchIndex()
    }

    fun updateFindQuery(query: String) {
        findQuery = query
        activeMatchIndex = 0
        selectCurrentMatch()
    }

    fun toggleMatchCase() {
        matchCase = !matchCase
        activeMatchIndex = 0
        selectCurrentMatch()
    }

    fun stepMatch(delta: Int) {
        val list = matches
        if (list.isEmpty()) return
        val next = (activeMatchIndex + delta).mod(list.size)
        activeMatchIndex = next
        val range = list[next]
        value = value.copy(selection = TextRange(range.first, range.last + 1))
    }

    fun replaceCurrent() {
        val list = matches
        if (list.isEmpty()) return
        val idx = activeMatchIndex.coerceIn(0, list.lastIndex)
        val (updated, cursor) = TextSearchEngine.replaceOne(value.text, list[idx], replaceText)
        history.record(updated)
        canUndo = history.canUndo
        value = TextFieldValue(updated, selection = TextRange(cursor))
        clampMatchIndex()
        selectCurrentMatch()
    }

    fun replaceAllMatches(): Int {
        val (updated, count) = TextSearchEngine.replaceAll(value.text, findQuery, replaceText, matchCase)
        if (count > 0) {
            history.record(updated)
            canUndo = history.canUndo
            value = TextFieldValue(updated, selection = TextRange(updated.length.coerceAtMost(value.selection.start)))
            activeMatchIndex = 0
        }
        return count
    }

    fun encodedFileText(): String = restoreFileText(value.text, prepared.format)

    private fun clampMatchIndex() {
        val size = matches.size
        activeMatchIndex = if (size == 0) 0 else activeMatchIndex.coerceIn(0, size - 1)
    }

    private fun selectCurrentMatch() {
        val list = matches
        if (list.isEmpty()) return
        val range = list[activeMatchIndex.coerceIn(0, list.lastIndex)]
        value = value.copy(selection = TextRange(range.first, range.last + 1))
    }
}

/**
 * Revision-safe inline text editor: preserves original CRLF/LF and UTF-8 BOM, supports Undo and
 * Find & Replace, confirms unsaved exit, and offers 4-way recovery on `409 file_changed`.
 */
@Composable
internal fun FileTextEditor(
    file: SessionFileContent,
    path: String,
    controller: FilesController,
    onDone: (changed: Boolean) -> Unit,
    initialFindVisible: Boolean = false,
    initialFindQuery: String = "",
    initialReplaceText: String = "",
) {
    val editor = remember(file.path, file.revision, file.text) {
        FileEditorState(file, path, initialFindVisible, initialFindQuery, initialReplaceText)
    }
    val scope = rememberCoroutineScope()
    val resources = LocalResources.current
    val feedback = LocalAppFeedback.current
    val haptics = rememberHaptics()
    val busy = editor.saving || editor.savingCopy

    val requestClose: () -> Unit = {
        if (!busy) {
            if (editor.dirty) editor.dialog = EditorDialogState.Discard
            else onDone(false)
        }
    }

    val save: (Boolean) -> Unit = { force ->
        if (!busy && (editor.dirty || force)) {
            editor.saving = true
            scope.launch {
                try {
                    val out = controller.writeTextFile(
                        path = path,
                        text = editor.encodedFileText(),
                        options = SessionFileWriteOptions(
                            revision = editor.revision,
                            sha256 = editor.openedSha256,
                            force = force,
                        ),
                    )
                    editor.revision = out.revision
                    editor.saving = false
                    haptics(Haptic.Success)
                    feedback?.notice(resources.getString(R.string.files_editor_saved), FeedbackStyle.Success)
                    onDone(true)
                } catch (cancelled: CancellationException) {
                    editor.saving = false
                    throw cancelled
                } catch (changed: SessionFileChangedException) {
                    editor.saving = false
                    haptics(Haptic.Error)
                    editor.dialog = EditorDialogState.Changed(changed.revision, changed.mtime)
                } catch (failure: Exception) {
                    editor.saving = false
                    haptics(Haptic.Error)
                    val reason = editRefusalText(resources, editRefusal(failure, editor.fileName))
                    feedback?.notice(resources.getString(R.string.files_editor_save_failed, reason), FeedbackStyle.Error)
                }
            }
        }
    }

    val saveCopy: () -> Unit = {
        if (!busy) {
            editor.savingCopy = true
            scope.launch {
                try {
                    val parent = FilesPaths.parent(path) ?: controller.cwd
                    val payload = editor.encodedFileText()
                    var savedName: String? = null
                    for (index in 2 until 100) {
                        val candidate = copyName(editor.fileName, index)
                        try {
                            controller.writeTextFile(
                                path = joinRemotePath(parent, candidate),
                                text = payload,
                                options = SessionFileWriteOptions(create = true),
                            )
                            savedName = candidate
                            break
                        } catch (_: SessionFileExistsException) {
                            continue
                        }
                    }
                    editor.savingCopy = false
                    if (savedName != null) {
                        editor.dialog = null
                        haptics(Haptic.Success)
                        feedback?.notice(resources.getString(R.string.files_editor_saved_as, savedName), FeedbackStyle.Success)
                        onDone(true)
                    } else {
                        val reason = editRefusalText(resources, EditRefusal.Exists(editor.fileName))
                        feedback?.notice(resources.getString(R.string.files_editor_save_failed, reason), FeedbackStyle.Error)
                    }
                } catch (cancelled: CancellationException) {
                    editor.savingCopy = false
                    throw cancelled
                } catch (failure: Exception) {
                    editor.savingCopy = false
                    haptics(Haptic.Error)
                    val reason = editRefusalText(resources, editRefusal(failure, editor.fileName))
                    feedback?.notice(resources.getString(R.string.files_editor_save_failed, reason), FeedbackStyle.Error)
                }
            }
        }
    }

    BackHandler(onBack = requestClose)

    JPage(
        title = editor.fileName,
        subtitle = stringResource(if (editor.dirty) R.string.files_editor_edited else R.string.files_editor_editing),
        onBack = requestClose,
        actions = {
            JIconButton(
                icon = PersonaIcons.undo,
                contentDescription = stringResource(R.string.files_undo),
                onClick = editor::undo,
                enabled = editor.canUndo && !busy,
                modifier = Modifier.testTag("files-editor-undo"),
            )
            JIconButton(
                icon = PersonaIcons.search,
                contentDescription = stringResource(R.string.files_editor_find_replace),
                onClick = { editor.findVisible = !editor.findVisible },
                selected = editor.findVisible,
                enabled = !busy,
                modifier = Modifier.testTag("files-editor-find-toggle"),
            )
            JButton(
                text = stringResource(R.string.files_editor_save),
                onClick = { save(false) },
                modifier = Modifier.testTag("files-editor-save"),
                size = JButtonSize.Small,
                enabled = editor.dirty && !busy,
                loading = editor.saving,
            )
        },
    ) { padding ->
        Column(
            modifier = Modifier
                .fillMaxSize()
                .padding(padding)
                .imePadding()
                .testTag("files-editor-root"),
        ) {
            if (editor.findVisible) {
                EditorFindReplaceBar(editor = editor, enabled = !busy)
                JDivider()
            }
            EditorCodeBody(
                editor = editor,
                enabled = !busy,
                modifier = Modifier.weight(1f).fillMaxWidth(),
            )
            JDivider()
            EditorStatusFooter(editor = editor)
        }
    }

    EditorDialogs(
        editor = editor,
        onDiscard = {
            editor.dialog = null
            onDone(false)
        },
        onSaveCopy = saveCopy,
        onDiscardMineReload = {
            editor.dialog = null
            onDone(true)
        },
        onOverwrite = {
            editor.dialog = null
            save(true)
        },
    )
}

@Composable
private fun EditorFindReplaceBar(
    editor: FileEditorState,
    enabled: Boolean,
) {
    val palette = PersonaTheme.palette
    val matches = editor.matches
    val countLabel = if (editor.findQuery.isEmpty()) "" else if (matches.isEmpty()) {
        stringResource(R.string.files_editor_no_matches)
    } else {
        stringResource(R.string.files_editor_matches, editor.activeMatchIndex + 1, matches.size)
    }

    Column(
        modifier = Modifier
            .fillMaxWidth()
            .background(palette.surface)
            .padding(horizontal = pagePadding, vertical = Tokens.Space.s)
            .testTag("files-editor-find-bar"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            JTextField(
                value = editor.findQuery,
                onValueChange = editor::updateFindQuery,
                modifier = Modifier.weight(1f).testTag("files-editor-find-field"),
                placeholder = stringResource(R.string.files_editor_find),
                singleLine = true,
                enabled = enabled,
                autofill = false,
                trailing = if (countLabel.isEmpty()) null else ({
                    Text(
                        text = countLabel,
                        style = PersonaTheme.type.caption,
                        color = palette.ink2,
                        maxLines = 1,
                        softWrap = false,
                        modifier = Modifier.testTag("files-editor-match-count"),
                    )
                }),
            )
            JIconButton(
                icon = PersonaIcons.collapse,
                contentDescription = stringResource(R.string.files_editor_find_prev),
                onClick = { editor.stepMatch(-1) },
                enabled = enabled && matches.isNotEmpty(),
            )
            JIconButton(
                icon = PersonaIcons.expand,
                contentDescription = stringResource(R.string.files_editor_find_next),
                onClick = { editor.stepMatch(1) },
                enabled = enabled && matches.isNotEmpty(),
            )
            JIconButton(
                icon = PersonaIcons.close,
                contentDescription = stringResource(R.string.files_editor_close_find),
                onClick = { editor.findVisible = false },
                enabled = enabled,
            )
        }
        JTextField(
            value = editor.replaceText,
            onValueChange = { editor.replaceText = it },
            modifier = Modifier.fillMaxWidth().testTag("files-editor-replace-field"),
            placeholder = stringResource(R.string.files_editor_replace),
            singleLine = true,
            enabled = enabled,
            autofill = false,
        )
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            JChip(
                text = stringResource(R.string.files_editor_match_case),
                selected = editor.matchCase,
                onClick = editor::toggleMatchCase,
                modifier = Modifier.testTag("files-editor-match-case"),
            )
            Spacer(Modifier.weight(1f))
            JButton(
                text = stringResource(R.string.files_editor_replace_one),
                onClick = editor::replaceCurrent,
                modifier = Modifier.testTag("files-editor-replace-one"),
                kind = JButtonKind.Secondary,
                size = JButtonSize.Small,
                enabled = enabled && matches.isNotEmpty(),
            )
            JButton(
                text = stringResource(R.string.files_editor_replace_all),
                onClick = { editor.replaceAllMatches() },
                modifier = Modifier.testTag("files-editor-replace-all"),
                kind = JButtonKind.Secondary,
                size = JButtonSize.Small,
                enabled = enabled && matches.isNotEmpty(),
            )
        }
    }
}

@Composable
private fun EditorCodeBody(
    editor: FileEditorState,
    enabled: Boolean,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    val codeStyle = PersonaTheme.type.code
    val scroll = rememberScrollState()
    val contentLabel = stringResource(R.string.files_editor_content_label)
    val matches = if (editor.findVisible) editor.matches else emptyList()
    val activeIdx = editor.activeMatchIndex
    val highlightFill = palette.statusSurface
    val activeFill = palette.accent.copy(alpha = 0.28f)
    val visual = remember(matches, activeIdx, highlightFill, activeFill) {
        if (matches.isEmpty()) VisualTransformation.None
        else SearchHighlightTransformation(matches, activeIdx, highlightFill, activeFill)
    }
    val lines = remember(editor.lineCount) {
        (1..editor.lineCount).joinToString("\n")
    }

    Box(
        modifier = modifier
            .background(palette.sunken)
            .verticalScroll(scroll)
            .padding(vertical = Tokens.Space.s),
    ) {
        Row(modifier = Modifier.fillMaxWidth()) {
            Text(
                text = lines,
                style = codeStyle,
                color = palette.ink3,
                textAlign = TextAlign.End,
                modifier = Modifier
                    .widthIn(min = Tokens.MinTouch.android)
                    .padding(start = Tokens.Space.s, end = Tokens.Space.s),
            )
            BasicTextField(
                value = editor.value,
                onValueChange = editor::updateText,
                enabled = enabled,
                textStyle = codeStyle.copy(color = palette.ink),
                cursorBrush = SolidColor(palette.accent),
                visualTransformation = visual,
                modifier = Modifier
                    .weight(1f)
                    .padding(end = pagePadding)
                    .semantics { contentDescription = contentLabel }
                    .testTag("files-editor-body"),
            )
        }
    }
}

private class SearchHighlightTransformation(
    private val matches: List<IntRange>,
    private val activeIndex: Int,
    private val matchColor: Color,
    private val activeColor: Color,
) : VisualTransformation {
    override fun filter(text: AnnotatedString): TransformedText {
        val builder = AnnotatedString.Builder(text)
        matches.forEachIndexed { index, range ->
            val start = range.first.coerceIn(0, text.length)
            val end = (range.last + 1).coerceIn(start, text.length)
            if (start < end) {
                builder.addStyle(
                    SpanStyle(background = if (index == activeIndex) activeColor else matchColor),
                    start,
                    end,
                )
            }
        }
        return TransformedText(builder.toAnnotatedString(), OffsetMapping.Identity)
    }
}

@Composable
private fun EditorStatusFooter(editor: FileEditorState) {
    val palette = PersonaTheme.palette
    val lineEnding = stringResource(
        if (editor.prepared.format.crlf) R.string.files_editor_line_ending_crlf else R.string.files_editor_line_ending_lf,
    )
    val linesText = pluralStringResource(R.plurals.files_editor_lines, editor.lineCount, editor.lineCount)
    val parts = buildList {
        add(linesText)
        add(lineEnding)
        if (editor.prepared.format.bom) add(stringResource(R.string.files_editor_bom))
    }
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .background(palette.surface)
            .padding(horizontal = pagePadding, vertical = Tokens.Space.xs),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(
            text = parts.joinToString(" · "),
            style = PersonaTheme.type.caption,
            color = palette.ink3,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
    }
}

@Composable
private fun EditorDialogs(
    editor: FileEditorState,
    onDiscard: () -> Unit,
    onSaveCopy: () -> Unit,
    onDiscardMineReload: () -> Unit,
    onOverwrite: () -> Unit,
) {
    when (val current = editor.dialog) {
        EditorDialogState.Discard -> DiscardChangesDialog(
            onKeepEditing = { editor.dialog = null },
            onDiscard = onDiscard,
        )
        is EditorDialogState.Changed -> FileChangedConflictDialog(
            fileName = editor.fileName,
            mtime = current.mtime,
            savingCopy = editor.savingCopy,
            onSaveCopy = onSaveCopy,
            onDiscardMine = onDiscardMineReload,
            onOverwriteAnyway = { editor.dialog = EditorDialogState.Overwrite(current.revision, current.mtime) },
            onKeepEditing = { editor.dialog = null },
        )
        is EditorDialogState.Overwrite -> OverwriteConfirmDialog(
            onCancel = { editor.dialog = EditorDialogState.Changed(current.revision, current.mtime) },
            onOverwrite = onOverwrite,
        )
        null -> Unit
    }
}

@Composable
internal fun DiscardChangesDialog(
    onKeepEditing: () -> Unit,
    onDiscard: () -> Unit,
) {
    JDialog(
        onDismiss = onKeepEditing,
        title = stringResource(R.string.files_editor_discard_title),
        text = stringResource(R.string.files_editor_discard_detail),
        confirm = stringResource(R.string.files_editor_discard) to onDiscard,
        dismiss = stringResource(R.string.files_editor_keep_editing) to onKeepEditing,
        destructive = true,
    )
}

@Composable
internal fun FileChangedConflictDialog(
    fileName: String,
    mtime: String?,
    savingCopy: Boolean,
    onSaveCopy: () -> Unit,
    onDiscardMine: () -> Unit,
    onOverwriteAnyway: () -> Unit,
    onKeepEditing: () -> Unit,
) {
    val formattedTime = fileTime(mtime)?.let { LocalizedFormats.format(it, LocalizedFormats.TIME, currentLocale) }
    val detail = if (formattedTime != null) {
        stringResource(R.string.files_editor_changed_detail_at, formattedTime)
    } else {
        stringResource(R.string.files_editor_changed_detail)
    }
    JDialog(
        onDismiss = onKeepEditing,
        title = stringResource(R.string.files_editor_changed_title, fileName),
        text = detail,
        dismiss = null,
        dismissEnabled = !savingCopy,
    ) {
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
            JButton(
                text = stringResource(R.string.files_editor_save_copy),
                onClick = onSaveCopy,
                modifier = Modifier.fillMaxWidth().testTag("files-conflict-save-copy"),
                enabled = !savingCopy,
                loading = savingCopy,
            )
            JButton(
                text = stringResource(R.string.files_editor_discard_mine),
                onClick = onDiscardMine,
                modifier = Modifier.fillMaxWidth().testTag("files-conflict-discard-mine"),
                kind = JButtonKind.Secondary,
                enabled = !savingCopy,
            )
            JButton(
                text = stringResource(R.string.files_editor_overwrite_anyway),
                onClick = onOverwriteAnyway,
                modifier = Modifier.fillMaxWidth().testTag("files-conflict-overwrite"),
                kind = JButtonKind.Destructive,
                enabled = !savingCopy,
            )
            JButton(
                text = stringResource(R.string.files_editor_keep_editing),
                onClick = onKeepEditing,
                modifier = Modifier.fillMaxWidth().testTag("files-conflict-keep-editing"),
                kind = JButtonKind.Quiet,
                enabled = !savingCopy,
            )
        }
    }
}

@Composable
internal fun OverwriteConfirmDialog(
    onCancel: () -> Unit,
    onOverwrite: () -> Unit,
) {
    JDialog(
        onDismiss = onCancel,
        title = stringResource(R.string.files_editor_overwrite_title),
        text = stringResource(R.string.files_editor_overwrite_detail),
        confirm = stringResource(R.string.files_editor_overwrite) to onOverwrite,
        dismiss = stringResource(DesignR.string.designsystem_cancel) to onCancel,
        destructive = true,
    )
}
