package persona.feature.files

import androidx.compose.foundation.gestures.rememberTransformableState
import androidx.compose.foundation.gestures.transformable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clipToBounds
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import coil3.compose.AsyncImage
import coil3.compose.AsyncImagePainter
import persona.core.moduleapi.SecondaryAction.FilePreviewShare
import persona.core.moduleapi.SecondaryAction.FileReload
import persona.core.moduleapi.SecondaryAction.FileViewMode
import persona.core.moduleapi.SecondaryPlacementRegion
import persona.core.moduleapi.rememberSecondaryPlacement
import persona.core.contracts.api.SessionFileContent
import persona.core.contracts.api.InlineFileBudget
import persona.core.contracts.api.SessionFiles
import persona.core.designsystem.*
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.icons.PhIcons
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import java.util.Base64

/**
 * A file or a working-tree diff over the browser: Markdown rendered (or its source), code and text with line numbers,
 * images to zoom, PDFs page by page, anything else described. The top bar downloads a file directly (long-press for
 * Save as… and Share), and ⋯ copies, saves, shares and reloads.
 */
@Composable
internal fun FilePreview(
    state: FilesState,
    controller: FilesController,
    images: MarkdownImages,
    insert: (String) -> Unit,
    back: () -> Unit,
    downloads: FileDownloadHandle = rememberFileDownloadHandle(controller),
    onShowInFiles: ((String) -> Unit)? = null,
    onShowInfo: ((String) -> Unit)? = null,
) {
    val selection = state.selection ?: return
    val resources = LocalResources.current
    val copy = rememberCopy()
    val downloadProgress by downloads.coordinator.progress.collectAsStateWithLifecycle()
    val activeDownload = downloadProgress
    val downloadBusy = activeDownload != null
    var menu by remember(selection) { mutableStateOf(false) }
    val file = state.content
    val markdown = file?.text != null && FilesPaths.isMarkdown(file.name)
    val table = file != null && isTable(file)
    // A CSV / TSV is text too: ⋯ switches between the grid and its source.
    val delimited = table && file?.text != null
    val notebook = file?.text != null && Notebooks.isNotebook(file.name)
    val html = file?.text != null && HtmlPreview.isHtml(file.name)
    // Per file and only while it's open: scripts and the network come back off next time.
    var policy by remember(file?.path) { mutableStateOf(HtmlPreview.Policy()) }
    // Opened at a line (a message's `path:12`): the source, where lines are (iOS `goTo(line)`); ⋯ still switches back.
    val line = (selection as? FileSelection.File)?.line
    var source by rememberSaveable(selection.toString()) { mutableStateOf(line != null) }
    var editing by rememberSaveable(selection.toString()) { mutableStateOf((selection as? FileSelection.File)?.startEditing == true) }
    val path = when (selection) {
        is FileSelection.File -> file?.path?.ifEmpty { null } ?: selection.path
        is FileSelection.Diff -> joinRemotePath(state.git?.root ?: controller.cwd, selection.file.path)
        else -> null
    }
    val editLimit = if (selection is FileSelection.File && file != null) fileEditProblem(file) else FileEditProblem.NotText
    val canEditText = selection is FileSelection.File && file != null && controller.writesTextFiles && editLimit == null
    if (editing && canEditText && file != null && path != null) {
        FileTextEditor(
            file = file,
            path = path,
            controller = controller,
            onDone = { changed ->
                editing = false
                if (changed) controller.reloadAfterEdit()
            },
        )
        return
    }
    val downloadTarget = if (selection is FileSelection.File && file != null && !file.isDir) {
        FileDownloadTarget.from(file, path ?: selection.path)
    } else null
    val title = when (selection) {
        is FileSelection.Diff -> selection.file.name
        else -> file?.name?.ifEmpty { null } ?: path?.let(FilesPaths::name) ?: stringResource(R.string.files_title)
    }
    val placement = rememberSecondaryPlacement(SecondaryPlacementRegion.FilePreview)
    val options = placement.menu(buildList {
        if (selection is FileSelection.File && file != null && controller.writesTextFiles) {
            add(null to JAction(
                label = stringResource(R.string.files_editor_edit),
                icon = PersonaIcons.editFile,
                enabled = editLimit == null,
                subtitle = editLimit?.let { fileEditProblemText(resources, it) },
            ) { editing = true })
        }
        if (markdown) add(FileViewMode to JAction(if (source) stringResource(R.string.files_render_markdown) else stringResource(R.string.files_view_source), if (source) PhIcons.FileText else PhIcons.Code) { source = !source })
        if (delimited) add(FileViewMode to JAction(if (source) stringResource(R.string.files_view_table) else stringResource(R.string.files_view_source), if (source) PhIcons.SquaresFour else PhIcons.Code) { source = !source })
        if (notebook) add(FileViewMode to JAction(if (source) stringResource(R.string.files_view_notebook) else stringResource(R.string.files_view_source), if (source) PhIcons.BookOpen else PhIcons.Code) { source = !source })
        if (html) {
            add(FileViewMode to JAction(if (source) stringResource(R.string.files_preview_web) else stringResource(R.string.files_view_source), if (source) PhIcons.GlobeSimple else PhIcons.Code) { source = !source })
            if (!source) {
                add(null to JAction(stringResource(R.string.files_allow_scripts), PhIcons.Lightning, checked = policy.scripts) { policy = policy.copy(scripts = !policy.scripts) })
                add(null to JAction(stringResource(R.string.files_allow_network), PhIcons.WifiHigh, checked = policy.network) { policy = policy.copy(network = !policy.network) })
            }
        }
        if (path != null && canEditText) {
            add(null to JAction(stringResource(R.string.files_insert_path), PersonaIcons.insert) { insert(path) })
        }
        if (path != null) add(null to JAction(stringResource(R.string.files_copy_path), PhIcons.Copy) { copy(path, resources.getString(R.string.files_path_copied)) })
        if (selection is FileSelection.File && path != null && onShowInFiles != null) {
            add(null to JAction(stringResource(R.string.files_show_in_files), PersonaIcons.folder) { onShowInFiles(path) })
        }
        if (selection is FileSelection.File && path != null && onShowInfo != null) {
            add(null to JAction(stringResource(R.string.files_info), PersonaIcons.info) { onShowInfo(path) })
        }
        file?.text?.let { text -> add(null to JAction(stringResource(R.string.files_copy_content), PhIcons.Copy) { copy(text, resources.getString(R.string.files_content_copied)) }) }
        state.diff?.diff?.takeIf { it.isNotEmpty() }?.let { text -> add(null to JAction(stringResource(R.string.files_copy_diff), PhIcons.Copy) { copy(text, resources.getString(R.string.files_diff_copied)) }) }
        if (downloadTarget != null) {
            val gallery = FileDownload.isGalleryMedia(downloadTarget)
            add(null to JAction(
                stringResource(if (gallery) R.string.files_save_to_photos else R.string.files_save_to_downloads),
                if (gallery) PersonaIcons.photo else PersonaIcons.down,
                enabled = !downloadBusy,
                separatorBefore = true,
            ) { downloads.saveDefault(downloadTarget) })
            add(null to JAction(
                stringResource(R.string.files_save_as),
                PersonaIcons.folder,
                enabled = !downloadBusy,
            ) { downloads.saveAs(downloadTarget) })
            if (file != null && FileShare.canShare(file)) {
                add(placement.bind(FilePreviewShare, JAction(
                    stringResource(R.string.files_share),
                    PersonaIcons.share,
                    enabled = !downloadBusy,
                ) { downloads.share(downloadTarget) }))
            }
        }
        add(FileReload to JAction(stringResource(R.string.files_refresh), PhIcons.ArrowClockwise, separatorBefore = true) { controller.reload() })
    })
    JPage(
        title,
        subtitle = path,
        onBack = back,
        actions = {
            if (path != null && !canEditText) JTextButton(stringResource(R.string.files_insert_path), { insert(path) })
            if (canEditText) {
                JIconButton(
                    icon = PersonaIcons.editFile,
                    contentDescription = stringResource(R.string.files_editor_edit),
                    onClick = { editing = true },
                    modifier = Modifier.testTag("files-preview-edit"),
                )
            }
            if (selection is FileSelection.File) {
                FilePreviewDownloadAction(
                    target = downloadTarget,
                    busy = downloadBusy,
                    onSaveDefault = downloads.saveDefault,
                    onSaveAs = downloads.saveAs,
                    onShare = downloads.share.takeIf { placement.shown(FilePreviewShare) },
                )
            }
            if (options.isNotEmpty()) JIconButton(PhIcons.DotsThree, stringResource(R.string.files_preview_options), { menu = true })
        },
        bottomBar = activeDownload?.let { progress -> ({ FileDownloadBar(progress, downloads.coordinator::cancel) }) },
    ) { padding ->
        val diff = state.diff
        val error = state.previewError
        val header: LazyListScope.() -> Unit = {
            if (selection is FileSelection.Diff && selection.file.staged && selection.file.unstaged) item("staging") {
                JSegmented(listOf(JSegment(stringResource(R.string.files_git_unstaged)), JSegment(stringResource(R.string.files_git_staged))), if (selection.staged) 1 else 0,
                    { controller.preview(selection.copy(staged = it == 1)) }, Modifier.padding(horizontal = pagePadding, vertical = Tokens.Space.s))
            }
            // A picture, PDF, video or document fetched whole is not "only the first 2 MB".
            if (file != null) item("size") { FileMeta(file.size, file.truncated && !fetchedWhole(file)) }
            if (diff?.truncated == true) item("truncated") { Notice(stringResource(R.string.files_diff_truncated)) }
        }
        when {
            error != null -> LazyColumn(contentPadding = padding) {
                item { RetryState(if (selection is FileSelection.Diff) stringResource(R.string.files_diff_failed) else stringResource(R.string.files_file_failed), error, controller::reload) }
            }
            file != null && table && !source -> key(file.path) { SheetFile(file, padding, header, controller::download) }
            file != null && notebook && !source -> key(file.path) {
                NotebookFile(file.text.orEmpty(), FilesPaths.parent(file.path) ?: controller.cwd, padding, header,
                    onOpenPath = { controller.push(FileSelection.File(it)) }, loadImage = images::load, truncated = file.truncated)
            }
            file != null && html && !source -> key(file.path) {
                Column(Modifier.fillMaxSize().padding(padding)) {
                    FileMeta(file.size, file.truncated)
                    HtmlFile(file, policy, Modifier.weight(1f))
                }
            }
            file != null -> key(file.path) {
                FileBody(
                    file = file,
                    rendered = markdown && !source,
                    padding = padding,
                    header = header,
                    controller = controller,
                    images = images,
                    line = line,
                    onDownload = downloadTarget?.let { target -> { downloads.saveDefault(target) } },
                    downloadBusy = downloadBusy,
                )
            }
            diff != null -> key(selection) {
                if (diff.diff.isBlank()) LazyColumn(contentPadding = padding) {
                    header(); item { JEmptyState(stringResource(R.string.files_diff_no_text), stringResource(R.string.files_diff_no_text_message)) }
                } else FileText(diff.diff, diff = true, contentPadding = padding, header = header)
            }
            else -> LazyColumn(contentPadding = padding) { item { Loading() } }
        }
    }
    if (menu && options.isNotEmpty()) JActionSheet(options, { menu = false }, title)
}

/** CSV / TSV (as text or bytes) and xlsx (bytes) open in the table viewer ([SheetFile]). */
internal fun isTable(file: SessionFileContent): Boolean =
    TableFiles.isDelimited(file.name) && (file.text != null || file.data != null) || TableFiles.isWorkbook(file.name) && (file.data != null || file.stream)

@Composable
private fun FileBody(
    file: SessionFileContent,
    rendered: Boolean,
    padding: PaddingValues,
    header: LazyListScope.() -> Unit,
    controller: FilesController,
    images: MarkdownImages,
    line: Int? = null,
    onDownload: (() -> Unit)? = null,
    downloadBusy: Boolean = false,
) {
    val text = file.text
    val mime = file.mime.orEmpty()
    when {
        text != null && rendered -> FileMarkdown(text, FilesPaths.parent(file.path) ?: controller.cwd, padding,
            onOpenPath = { controller.push(FileSelection.File(it)) }, loadImage = images::load, header = header)
        text != null || file.size == 0L -> FileText(text.orEmpty(), contentPadding = padding, focusLine = line, header = header)
        WholeFiles.isImage(file) && WholeFiles.hasBytes(file) -> Column(Modifier.fillMaxSize().padding(padding)) {
            FileMeta(file.size, false)
            if (WholeFiles.carried(file)) FileImage(file, Modifier.weight(1f))
            else {
                // Streamed (stream=1) or over 2 MB on an older hub: the picture comes whole from file/download.
                val whole by rememberWholeFile(file, "files-image", { into -> controller.download(file.path, into) })
                when (val load = whole) {
                    WholeLoad.Fetching -> Box(Modifier.weight(1f).fillMaxWidth()) { JLoading(text = stringResource(R.string.files_image_loading)) }
                    is WholeLoad.Failed -> JEmptyState(stringResource(R.string.files_image_failed), load.reason)
                    is WholeLoad.Ready -> FileImage(file, Modifier.weight(1f), load.file)
                }
            }
        }
        WholeFiles.isPdf(file) && WholeFiles.hasBytes(file) -> {
            val whole = if (WholeFiles.carried(file)) null
                else rememberWholeFile(file, "files-pdf-whole", { into -> controller.download(file.path, into) }).value
            PdfPages(file, padding, header, whole, fetching = stringResource(R.string.files_pdf_loading))
        }
        WholeFiles.isVideo(file) -> VideoFile(file, controller::download, padding, header)
        WholeFiles.isOffice(file) -> {
            // Word, PowerPoint, iWork: the PDF the machine's LibreOffice writes (web OfficeView's fallback, file/convert).
            val whole by rememberWholeFile(file, "files-office", { into -> controller.convertToPdf(file.path, into) }, always = true, converting = true)
            PdfPages(file, padding, header, whole, fetching = stringResource(R.string.files_office_converting),
                failedTitle = stringResource(R.string.files_office_failed))
        }
        AudioFiles.isAudio(file) -> AudioFile(file, controller::download, padding, header)
        else -> LazyColumn(contentPadding = padding) {
            header()
            item {
                JEmptyState(
                    stringResource(R.string.files_no_preview),
                    stringResource(R.string.files_no_preview_message, mime.ifEmpty { stringResource(R.string.files_binary_file) }, fileSize(file.size, currentLocale)),
                    action = if (onDownload != null) ({
                        JButton(
                            stringResource(R.string.files_download),
                            onDownload,
                            Modifier.testTag("files-empty-download"),
                            kind = JButtonKind.Secondary,
                            icon = PersonaIcons.down,
                            enabled = !downloadBusy,
                        )
                    }) else null,
                )
            }
        }
    }
}

/** The size line above a file's content: the size, and that only the first 2 MB came when the file is bigger. */
@Composable
internal fun FileMeta(size: Long, truncated: Boolean) {
    val text = fileSize(size, currentLocale)
    Notice(if (truncated) stringResource(R.string.files_size_truncated, text) else text)
}

/** Reads images a Markdown file names from the same machine (the hub's file read, base64 bytes). */
internal class MarkdownImages(private val api: SessionFiles, private val machineId: String, private val cwd: String) {
    private val cache = object : LinkedHashMap<String, ByteArray>(8, 0.75f, true) {
        override fun removeEldestEntry(eldest: MutableMap.MutableEntry<String, ByteArray>?) = size > 12
    }

    suspend fun load(path: String): ByteArray? {
        synchronized(cache) { cache[path] }?.let { return it }
        val budget = InlineFileBudget.MarkdownImage
        val file = runCatching { api.boundedFile(machineId, cwd, path, budget, preview = false) }.getOrNull() ?: return null
        val mime = file.mime.orEmpty()
        val data = file.data ?: return null
        if (data.length > budget.maxEncodedChars || !mime.startsWith("image/") || mime.startsWith("image/svg")) return null
        val bytes = withContext(Dispatchers.Default) { runCatching { Base64.getMimeDecoder().decode(data) }.getOrNull() } ?: return null
        if (bytes.size > budget.maxBytes) return null
        synchronized(cache) { cache[path] = bytes }
        return bytes
    }
}

/** Whether the page shows [file] from its whole bytes rather than the preview's first 2 MB. */
internal fun fetchedWhole(file: SessionFileContent): Boolean =
    WholeFiles.isImage(file) || WholeFiles.isPdf(file) || WholeFiles.isVideo(file) || WholeFiles.isOffice(file) || AudioFiles.isAudio(file)

/** A picture to zoom: the preview's bytes, or [whole] (the file fetched whole). */
@Composable
internal fun FileImage(file: SessionFileContent, modifier: Modifier, whole: java.io.File? = null) {
    // A file fetched whole goes to Coil as a file, never read whole onto the heap. Static requests decode one
    // downsampled frame; animated formats opt into ImageDecoder only when motion is allowed.
    val bytes by produceState<ByteArray?>(null, file.data, whole) {
        if (whole != null) return@produceState
        value = withContext(Dispatchers.Default) {
            try { Base64.getMimeDecoder().decode(file.data.orEmpty()) } catch (_: IllegalArgumentException) { byteArrayOf() }
        }
    }
    val context = LocalContext.current
    val reduceMotion = PersonaTheme.reduceMotion
    val imageBytes = bytes
    val model: Any? = when {
        whole != null -> remember(whole, reduceMotion, file.mime, file.name) {
            fileImageRequest(context, file, whole, reduceMotion)
        }
        imageBytes == null || imageBytes.isEmpty() -> null
        else -> remember(imageBytes, reduceMotion, file.mime, file.name) {
            fileImageRequest(context, file, imageBytes, reduceMotion)
        }
    }
    var scale by remember(file.path) { mutableFloatStateOf(1f) }
    var offset by remember(file.path) { mutableStateOf(Offset.Zero) }
    var failed by remember(file.path) { mutableStateOf(false) }
    val gestures = rememberTransformableState { zoom, pan, _ ->
        scale = (scale * zoom).coerceIn(1f, 6f)
        offset = if (scale == 1f) Offset.Zero else offset + pan
    }
    Box(modifier.fillMaxWidth().clipToBounds()) {
        when {
            whole == null && imageBytes?.isEmpty() == true || failed ->
                JEmptyState(stringResource(R.string.files_image_failed), stringResource(R.string.files_image_failed_message))
            model == null -> Loading()
            else -> AsyncImage(model = model, contentDescription = file.name, contentScale = ContentScale.Fit,
                modifier = Modifier.fillMaxSize().transformable(gestures).graphicsLayer {
                    scaleX = scale; scaleY = scale; translationX = offset.x; translationY = offset.y
                }, onState = { failed = it is AsyncImagePainter.State.Error })
        }
    }
}
