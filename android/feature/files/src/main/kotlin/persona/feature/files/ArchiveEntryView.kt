package persona.feature.files

import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import persona.core.contracts.api.SessionFileContent
import persona.core.designsystem.JAction
import persona.core.designsystem.JActionSheet
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JEmptyState
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JLoading
import persona.core.designsystem.JPage
import persona.core.designsystem.Tokens
import persona.core.designsystem.currentLocale
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.pagePadding
import persona.core.designsystem.rememberCopy
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.OutputStream

private sealed interface ArchiveEntryLoad {
    data object Loading : ArchiveEntryLoad
    data class Text(val content: SessionFileContent, val prettyJson: String?) : ArchiveEntryLoad
    data class CachedFile(val content: SessionFileContent, val file: File, val kind: ArchiveEntryKind) : ArchiveEntryLoad
    data class Binary(val content: SessionFileContent, val tooLargeForTextPreview: Boolean) : ArchiveEntryLoad
    data class Failed(val problem: ArchiveProblem) : ArchiveEntryLoad
}

/**
 * Single-entry preview page opened from [ArchiveBrowserPage]. Streams one entry via `file/archive/entry`
 * into the temporary archive-entry cache and reuses existing file previewers (code/text, Markdown, JSON,
 * HTML, Notebook, tables, images, PDF, audio, video) while keeping single-entry and whole-archive download/share.
 */
@Composable
internal fun ArchiveEntryPage(
    entry: FileSelection.ArchiveEntry,
    controller: FilesController,
    images: MarkdownImages,
    back: () -> Unit,
    downloads: FileDownloadHandle,
) {
    val context = LocalContext.current
    val resources = LocalResources.current
    val copy = rememberCopy()
    val downloadProgress by downloads.coordinator.progress.collectAsStateWithLifecycle()
    val downloadBusy = downloadProgress != null
    var menuOpen by remember(entry) { mutableStateOf(false) }
    var reloadTick by remember(entry) { mutableIntStateOf(0) }
    var load by remember(entry) { mutableStateOf<ArchiveEntryLoad>(ArchiveEntryLoad.Loading) }
    var sourceMode by rememberSaveable(entry.toString()) { mutableStateOf(false) }
    var htmlPolicy by remember(entry) { mutableStateOf(HtmlPreview.Policy()) }

    val kind = remember(entry.entryName, entry.mime) { ArchiveEntryKind.of(entry.entryName, entry.mime) }

    LaunchedEffect(entry, reloadTick) {
        load = ArchiveEntryLoad.Loading
        load = loadArchiveEntry(context.cacheDir, entry, kind, controller)
    }

    val loadedContent = when (val current = load) {
        is ArchiveEntryLoad.Text -> current.content
        is ArchiveEntryLoad.CachedFile -> current.content
        is ArchiveEntryLoad.Binary -> current.content
        else -> null
    }
    val entryDownloadTarget = remember(entry, loadedContent) {
        FileDownloadTarget.fromArchiveEntry(
            archivePath = entry.archivePath,
            entryPath = entry.entryPath,
            entryName = entry.entryName,
            size = loadedContent?.size ?: entry.size,
            sizeKnown = loadedContent != null || entry.sizeKnown,
            mime = loadedContent?.mime ?: entry.mime,
            revision = entry.revision,
            content = loadedContent,
        )
    }
    val archiveDownloadTarget = remember(entry) {
        FileDownloadTarget(
            path = entry.archivePath,
            name = entry.archiveName,
            size = 0L,
            mime = FileDownload.resolveMimeType(entry.archiveName),
            revision = entry.revision.ifBlank { null },
        )
    }

    val textPayload = (load as? ArchiveEntryLoad.Text)?.content
    val prettyJson = (load as? ArchiveEntryLoad.Text)?.prettyJson
    val isMarkdown = textPayload?.text != null && FilesPaths.isMarkdown(entry.entryName)
    val isDelimited = textPayload?.text != null && TableFiles.isDelimited(entry.entryName)
    val isNotebook = textPayload?.text != null && Notebooks.isNotebook(entry.entryName)
    val isHtml = textPayload?.text != null && HtmlPreview.isHtml(entry.entryName)
    val isFormattedJson = prettyJson != null && isJsonFileName(entry.entryName)

    val options = buildList {
        if (isMarkdown) {
            add(
                JAction(
                    label = stringResource(if (sourceMode) R.string.files_render_markdown else R.string.files_view_source),
                    icon = if (sourceMode) PersonaIcons.fileText else PersonaIcons.agents,
                ) { sourceMode = !sourceMode },
            )
        }
        if (isDelimited) {
            add(
                JAction(
                    label = stringResource(if (sourceMode) R.string.files_view_table else R.string.files_view_source),
                    icon = if (sourceMode) PersonaIcons.allMachines else PersonaIcons.agents,
                ) { sourceMode = !sourceMode },
            )
        }
        if (isNotebook) {
            add(
                JAction(
                    label = stringResource(if (sourceMode) R.string.files_view_notebook else R.string.files_view_source),
                    icon = if (sourceMode) PersonaIcons.knowledge else PersonaIcons.agents,
                ) { sourceMode = !sourceMode },
            )
        }
        if (isHtml) {
            add(
                JAction(
                    label = stringResource(if (sourceMode) R.string.files_preview_web else R.string.files_view_source),
                    icon = if (sourceMode) PersonaIcons.servedPage else PersonaIcons.agents,
                ) { sourceMode = !sourceMode },
            )
            if (!sourceMode) {
                add(JAction(stringResource(R.string.files_allow_scripts), PersonaIcons.speed, checked = htmlPolicy.scripts) {
                    htmlPolicy = htmlPolicy.copy(scripts = !htmlPolicy.scripts)
                })
                add(JAction(stringResource(R.string.files_allow_network), PersonaIcons.info, checked = htmlPolicy.network) {
                    htmlPolicy = htmlPolicy.copy(network = !htmlPolicy.network)
                })
            }
        }
        if (isFormattedJson) {
            add(
                JAction(
                    label = stringResource(if (sourceMode) R.string.files_archive_format_json else R.string.files_archive_view_raw),
                    icon = PersonaIcons.agents,
                ) { sourceMode = !sourceMode },
            )
        }
        add(
            JAction(
                label = stringResource(R.string.files_copy_path),
                icon = PersonaIcons.copy,
                separatorBefore = isNotEmpty(),
            ) { copy(entry.entryPath, resources.getString(R.string.files_path_copied)) },
        )
        textPayload?.text?.let { raw ->
            add(
                JAction(stringResource(R.string.files_copy_content), PersonaIcons.copy) {
                    copy(raw, resources.getString(R.string.files_content_copied))
                },
            )
        }
        val gallery = FileDownload.isGalleryMedia(entryDownloadTarget)
        add(
            JAction(
                label = stringResource(if (gallery) R.string.files_save_to_photos else R.string.files_archive_download_entry),
                icon = if (gallery) PersonaIcons.photo else PersonaIcons.down,
                enabled = !downloadBusy,
                separatorBefore = true,
            ) { downloads.saveDefault(entryDownloadTarget) },
        )
        add(
            JAction(
                label = stringResource(R.string.files_save_as),
                icon = PersonaIcons.folder,
                enabled = !downloadBusy,
            ) { downloads.saveAs(entryDownloadTarget) },
        )
        add(
            JAction(
                label = stringResource(R.string.files_share),
                icon = PersonaIcons.share,
                enabled = !downloadBusy,
            ) { downloads.share(entryDownloadTarget) },
        )
        add(
            JAction(
                label = stringResource(R.string.files_archive_download_archive),
                icon = PersonaIcons.archive,
                enabled = !downloadBusy,
                separatorBefore = true,
            ) { downloads.saveDefault(archiveDownloadTarget) },
        )
        add(
            JAction(
                label = stringResource(R.string.files_refresh),
                icon = PersonaIcons.retry,
                separatorBefore = true,
            ) { reloadTick += 1 },
        )
    }

    JPage(
        title = entry.entryName,
        subtitle = entry.entryPath,
        onBack = back,
        actions = {
            FilePreviewDownloadAction(
                target = entryDownloadTarget,
                busy = downloadBusy,
                onSaveDefault = downloads.saveDefault,
                onSaveAs = downloads.saveAs,
                onShare = downloads.share,
            )
            JIconButton(PersonaIcons.moreMenu, stringResource(R.string.files_preview_options), { menuOpen = true })
        },
        bottomBar = downloadProgress?.let { progress -> ({ FileDownloadBar(progress, downloads.coordinator::cancel) }) },
    ) { padding ->
        ArchiveEntryContent(
            load = load,
            entry = entry,
            padding = padding,
            sourceMode = sourceMode,
            htmlPolicy = htmlPolicy,
            images = images,
            controller = controller,
            downloadBusy = downloadBusy,
            onRetryEntry = { reloadTick += 1 },
            onReloadArchive = controller::reloadArchiveFromEntry,
            onDownloadEntry = { downloads.saveDefault(entryDownloadTarget) },
            onDownloadArchive = { downloads.saveDefault(archiveDownloadTarget) },
        )
    }

    if (menuOpen) {
        JActionSheet(options, { menuOpen = false }, title = entry.entryName)
    }
}

@Composable
private fun ArchiveEntryContent(
    load: ArchiveEntryLoad,
    entry: FileSelection.ArchiveEntry,
    padding: PaddingValues,
    sourceMode: Boolean,
    htmlPolicy: HtmlPreview.Policy,
    images: MarkdownImages,
    controller: FilesController,
    downloadBusy: Boolean,
    onRetryEntry: () -> Unit,
    onReloadArchive: () -> Unit,
    onDownloadEntry: () -> Unit,
    onDownloadArchive: () -> Unit,
) {
    when (load) {
        ArchiveEntryLoad.Loading -> LazyColumn(Modifier.fillMaxSize().testTag("archive-entry-loading"), contentPadding = padding) {
            item { JLoading(text = stringResource(R.string.files_archive_reading_entry)) }
        }
        is ArchiveEntryLoad.Failed -> ArchiveProblemPage(
            problem = load.problem,
            padding = padding,
            onRetry = if (load.problem.reloadArchive) onReloadArchive else onRetryEntry,
            onDownloadArchive = if (load.problem.canDownloadArchive) onDownloadArchive else null,
            downloadBusy = downloadBusy,
        )
        is ArchiveEntryLoad.Binary -> {
            val header: LazyListScope.() -> Unit = {
                if (entry.sizeKnown || load.content.size > 0L) {
                    item("size") { FileMeta(load.content.size, truncated = false) }
                }
            }
            LazyColumn(Modifier.fillMaxSize().testTag("archive-entry-binary"), contentPadding = padding) {
                header()
                item {
                    JEmptyState(
                        title = stringResource(
                            if (load.tooLargeForTextPreview) R.string.files_archive_text_too_large_title
                            else R.string.files_archive_binary_entry_title,
                        ),
                        description = if (load.tooLargeForTextPreview) {
                            stringResource(R.string.files_archive_text_too_large_detail)
                        } else {
                            val type = load.content.mime?.takeIf { it.isNotBlank() } ?: stringResource(R.string.files_binary_file)
                            val detail = stringResource(R.string.files_archive_binary_entry_detail)
                            if (entry.sizeKnown || load.content.size > 0L) {
                                "$type · ${fileSize(load.content.size, currentLocale)} · $detail"
                            } else {
                                "$type · $detail"
                            }
                        },
                        icon = PersonaIcons.file,
                        action = {
                            JButton(
                                text = stringResource(R.string.files_archive_download_entry),
                                onClick = onDownloadEntry,
                                modifier = Modifier.testTag("archive-entry-download"),
                                kind = JButtonKind.Secondary,
                                icon = PersonaIcons.down,
                                enabled = !downloadBusy,
                            )
                        },
                    )
                }
            }
        }
        is ArchiveEntryLoad.Text -> ArchiveEntryTextBody(
            content = load.content,
            prettyJson = load.prettyJson,
            padding = padding,
            sourceMode = sourceMode,
            htmlPolicy = htmlPolicy,
            images = images,
            controller = controller,
        )
        is ArchiveEntryLoad.CachedFile -> ArchiveEntryCachedBody(
            content = load.content,
            file = load.file,
            kind = load.kind,
            padding = padding,
        )
    }
}

@Composable
private fun ArchiveEntryTextBody(
    content: SessionFileContent,
    prettyJson: String?,
    padding: PaddingValues,
    sourceMode: Boolean,
    htmlPolicy: HtmlPreview.Policy,
    images: MarkdownImages,
    controller: FilesController,
) {
    val text = content.text.orEmpty()
    val header: LazyListScope.() -> Unit = {
        item("size") { FileMeta(content.size, truncated = false) }
    }
    Box(Modifier.fillMaxSize().testTag("archive-entry-preview")) {
        when {
            FilesPaths.isMarkdown(content.name) && !sourceMode -> FileMarkdown(
                text = text,
                base = FilesPaths.parent(content.path) ?: controller.cwd,
                contentPadding = padding,
                onOpenPath = { controller.push(FileSelection.File(it)) },
                loadImage = images::load,
                header = header,
            )
            TableFiles.isDelimited(content.name) && !sourceMode -> SheetFile(
                file = content,
                contentPadding = padding,
                header = header,
            )
            Notebooks.isNotebook(content.name) && !sourceMode -> NotebookFile(
                text = text,
                base = FilesPaths.parent(content.path) ?: controller.cwd,
                contentPadding = padding,
                header = header,
                onOpenPath = { controller.push(FileSelection.File(it)) },
                loadImage = images::load,
                truncated = false,
            )
            HtmlPreview.isHtml(content.name) && !sourceMode -> Column(Modifier.fillMaxSize().padding(padding)) {
                FileMeta(content.size, truncated = false)
                HtmlFile(content, htmlPolicy, Modifier.weight(1f))
            }
            else -> {
                val shown = if (!sourceMode && prettyJson != null && isJsonFileName(content.name)) prettyJson else text
                FileText(shown, contentPadding = padding, header = header)
            }
        }
    }
}

@Composable
private fun ArchiveEntryCachedBody(
    content: SessionFileContent,
    file: File,
    kind: ArchiveEntryKind,
    padding: PaddingValues,
) {
    val header: LazyListScope.() -> Unit = {
        item("size") { FileMeta(content.size, truncated = false) }
    }
    Box(Modifier.fillMaxSize().testTag("archive-entry-preview")) {
        when (kind) {
            ArchiveEntryKind.Image -> Column(Modifier.fillMaxSize().padding(padding)) {
                FileMeta(content.size, truncated = false)
                FileImage(content, Modifier.weight(1f), whole = file)
            }
            ArchiveEntryKind.Pdf -> PdfPages(
                file = content,
                contentPadding = padding,
                header = header,
                whole = WholeLoad.Ready(file),
            )
            ArchiveEntryKind.Video -> LazyColumn(Modifier.fillMaxSize(), contentPadding = padding) {
                header()
                item("video") {
                    Box(Modifier.padding(horizontal = pagePadding, vertical = Tokens.Space.l), contentAlignment = Alignment.Center) {
                        VideoPlayer(file)
                    }
                }
            }
            ArchiveEntryKind.Audio -> LazyColumn(Modifier.fillMaxSize(), contentPadding = padding) {
                header()
                item("audio") {
                    Box(Modifier.padding(horizontal = pagePadding, vertical = Tokens.Space.l)) {
                        AudioPlayer(content.name, file)
                    }
                }
            }
            ArchiveEntryKind.Workbook -> SheetFile(
                file = content.copy(stream = true),
                contentPadding = padding,
                header = header,
                download = { _, into ->
                    withContext(Dispatchers.IO) {
                        file.inputStream().use { input ->
                            into.outputStream().use { output -> input.copyTo(output) }
                        }
                    }
                },
            )
            ArchiveEntryKind.TextOrBinary -> Unit
        }
    }
}

private suspend fun loadArchiveEntry(
    cacheDir: File,
    entry: FileSelection.ArchiveEntry,
    kind: ArchiveEntryKind,
    controller: FilesController,
): ArchiveEntryLoad = try {
    val virtualPath = "${entry.archivePath}#${entry.entryPath}"
    val resolvedMime = FileDownload.resolveMimeType(entry.entryName, entry.mime)
    if (kind != ArchiveEntryKind.TextOrBinary) {
        val targetFile = withContext(Dispatchers.IO) {
            ArchiveEntryCache.entryFile(cacheDir, entry.archivePath, entry.entryPath, entry.revision, entry.entryName)
        }
        val inline = kind == ArchiveEntryKind.Image || kind == ArchiveEntryKind.Pdf ||
            kind == ArchiveEntryKind.Video || kind == ArchiveEntryKind.Audio
        val actualSize = if (targetFile.isFile && entry.sizeKnown && targetFile.length() == entry.size && entry.size > 0L) {
            targetFile.length()
        } else {
            controller.downloadArchiveEntry(
                archivePath = entry.archivePath,
                entryPath = entry.entryPath,
                revision = entry.revision,
                into = targetFile,
                inline = inline,
            )
        }
        val content = SessionFileContent(
            path = virtualPath,
            name = entry.entryName,
            size = actualSize,
            mime = resolvedMime,
            stream = true,
            revision = entry.revision.ifBlank { null },
        )
        ArchiveEntryLoad.CachedFile(content, targetFile, kind)
    } else if (entry.sizeKnown && entry.size > ARCHIVE_TEXT_PREVIEW_MAX_BYTES) {
        val content = SessionFileContent(
            path = virtualPath,
            name = entry.entryName,
            size = entry.size,
            mime = resolvedMime,
            stream = true,
            revision = entry.revision.ifBlank { null },
        )
        ArchiveEntryLoad.Binary(content, tooLargeForTextPreview = true)
    } else {
        val bounded = readBoundedArchiveEntryBytes(controller, entry, ARCHIVE_TEXT_PREVIEW_MAX_BYTES)
        if (bounded == null) {
            val content = SessionFileContent(
                path = virtualPath,
                name = entry.entryName,
                size = if (entry.sizeKnown) entry.size else ARCHIVE_TEXT_PREVIEW_MAX_BYTES.toLong(),
                mime = resolvedMime,
                stream = true,
                revision = entry.revision.ifBlank { null },
            )
            ArchiveEntryLoad.Binary(content, tooLargeForTextPreview = true)
        } else {
            val decoded = withContext(Dispatchers.Default) { decodeArchivePreviewText(bounded) }
            if (decoded != null) {
                val pretty = if (isJsonFileName(entry.entryName)) {
                    withContext(Dispatchers.Default) { prettyArchiveJson(decoded) }
                } else null
                val content = SessionFileContent(
                    path = virtualPath,
                    name = entry.entryName,
                    size = bounded.size.toLong(),
                    mime = resolvedMime,
                    text = decoded,
                    stream = false,
                    revision = entry.revision.ifBlank { null },
                )
                ArchiveEntryLoad.Text(content, pretty)
            } else {
                val content = SessionFileContent(
                    path = virtualPath,
                    name = entry.entryName,
                    size = bounded.size.toLong(),
                    mime = resolvedMime,
                    stream = true,
                    revision = entry.revision.ifBlank { null },
                )
                ArchiveEntryLoad.Binary(content, tooLargeForTextPreview = false)
            }
        }
    }
} catch (cancelled: CancellationException) {
    throw cancelled
} catch (error: Exception) {
    val problem = ArchiveProblem.of(error, listing = false)
        ?: ArchiveProblem.Failed(listing = false, detail = null)
    ArchiveEntryLoad.Failed(problem)
}

/** Streams at most [maxBytes] of an archive entry into memory, aborting cleanly if larger. */
private suspend fun readBoundedArchiveEntryBytes(
    controller: FilesController,
    entry: FileSelection.ArchiveEntry,
    maxBytes: Int,
): ByteArray? = withContext(Dispatchers.IO) {
    val out = ByteArrayOutputStream(entry.size.coerceIn(0L, 64 * 1024L).toInt())
    var overflow = false
    val boundedStream = object : OutputStream() {
        override fun write(b: Int) {
            if (out.size() >= maxBytes) {
                overflow = true
                throw ArchivePreviewLimitReached()
            }
            out.write(b)
        }

        override fun write(b: ByteArray, off: Int, len: Int) {
            if (out.size() + len > maxBytes) {
                overflow = true
                throw ArchivePreviewLimitReached()
            }
            out.write(b, off, len)
        }
    }
    try {
        val _ = controller.downloadArchiveEntry(
            archivePath = entry.archivePath,
            entryPath = entry.entryPath,
            revision = entry.revision,
            into = boundedStream,
        )
        out.toByteArray()
    } catch (_: ArchivePreviewLimitReached) {
        null
    } catch (error: Exception) {
        if (overflow) null else throw error
    }
}

/** Top-level internal exception (never nested in a class/object) used to short-circuit oversized text streams. */
internal class ArchivePreviewLimitReached : RuntimeException()
