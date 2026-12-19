package persona.feature.files

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import persona.core.contracts.api.SessionArchiveListing
import persona.core.designsystem.FeedbackStyle
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JAction
import persona.core.designsystem.JActionSheet
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JCard
import persona.core.designsystem.JEmptyState
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JIcon
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JLoading
import persona.core.designsystem.JNotice
import persona.core.designsystem.JPage
import persona.core.designsystem.JRow
import persona.core.designsystem.JSearchField
import persona.core.designsystem.JTag
import persona.core.designsystem.LocalAppFeedback
import persona.core.designsystem.LocalizedFormats
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.Tone
import persona.core.designsystem.currentLocale
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.icons.PhIcon
import persona.core.designsystem.pagePadding
import persona.core.designsystem.rememberCopy
import persona.core.designsystem.stableAlpha
import persona.core.designsystem.tone as paletteTone
import java.time.Instant
import java.util.Locale

private const val MAX_ARCHIVE_INDENT = 5
private const val DISABLED_ENTRY_ALPHA = 0.65f

/**
 * Read-only archive directory tree view (`file_archive`): displays archive summary, optional filter/expand
 * controls, collapsible virtualized tree rows with badges, and whole-archive or single-entry download/share.
 */
@Composable
internal fun ArchiveBrowserPage(
    archive: ArchiveBrowserState,
    controller: FilesController,
    downloads: FileDownloadHandle,
    back: () -> Unit,
) {
    val resources = LocalResources.current
    val copy = rememberCopy()
    val downloadProgress by downloads.coordinator.progress.collectAsStateWithLifecycle()
    val downloadBusy = downloadProgress != null
    var menuOpen by remember(archive.path) { mutableStateOf(false) }

    val listing = archive.listing
    val archivePath = listing?.path?.ifBlank { null } ?: archive.path
    val archiveName = listing?.name?.ifBlank { null } ?: FilesPaths.name(archivePath)
    val archiveDownloadTarget = FileDownloadTarget(
        path = archivePath,
        name = archiveName,
        size = listing?.size ?: 0L,
        mime = FileDownload.resolveMimeType(archiveName),
        revision = listing?.revision?.ifBlank { null },
    )

    val options = buildList {
        if (archive.hasFolders && !archive.filtering) {
            val allOpen = archive.allExpanded
            add(
                JAction(
                    label = stringResource(if (allOpen) R.string.files_archive_collapse_all else R.string.files_archive_expand_all),
                    icon = if (allOpen) PersonaIcons.collapse else PersonaIcons.expand,
                ) { controller.setAllArchiveFolders(!allOpen) },
            )
        }
        add(
            JAction(
                label = stringResource(R.string.files_copy_path),
                icon = PersonaIcons.copy,
                separatorBefore = isNotEmpty(),
            ) { copy(archivePath, resources.getString(R.string.files_path_copied)) },
        )
        add(
            JAction(
                label = stringResource(R.string.files_archive_download_archive),
                icon = PersonaIcons.down,
                enabled = !downloadBusy,
                separatorBefore = true,
            ) { downloads.saveDefault(archiveDownloadTarget) },
        )
        add(
            JAction(
                label = stringResource(R.string.files_save_as),
                icon = PersonaIcons.folder,
                enabled = !downloadBusy,
            ) { downloads.saveAs(archiveDownloadTarget) },
        )
        add(
            JAction(
                label = stringResource(R.string.files_archive_share_archive),
                icon = PersonaIcons.share,
                enabled = !downloadBusy,
            ) { downloads.share(archiveDownloadTarget) },
        )
        add(
            JAction(
                label = stringResource(R.string.files_refresh),
                icon = PersonaIcons.retry,
                separatorBefore = true,
            ) { controller.reload() },
        )
    }

    JPage(
        title = archiveName,
        subtitle = archivePath,
        onBack = back,
        actions = {
            FilePreviewDownloadAction(
                target = archiveDownloadTarget,
                busy = downloadBusy,
                onSaveDefault = downloads.saveDefault,
                onSaveAs = downloads.saveAs,
                onShare = downloads.share,
            )
            JIconButton(PersonaIcons.moreMenu, stringResource(R.string.files_preview_options), { menuOpen = true })
        },
        bottomBar = downloadProgress?.let { progress -> ({ FileDownloadBar(progress, downloads.coordinator::cancel) }) },
    ) { padding ->
        when {
            archive.loading -> LazyColumn(Modifier.fillMaxSize().testTag("archive-loading"), contentPadding = padding) {
                item { JLoading(text = stringResource(R.string.files_archive_reading)) }
            }
            archive.problem != null -> ArchiveProblemPage(
                problem = archive.problem,
                padding = padding,
                onRetry = controller::reload,
                onDownloadArchive = if (archive.problem.canDownloadArchive) ({ downloads.saveDefault(archiveDownloadTarget) }) else null,
                downloadBusy = downloadBusy,
            )
            archive.tree != null && listing != null -> {
                if (archive.tree.isEmpty) {
                    ArchiveEmptyView(
                        listing = listing,
                        padding = padding,
                        onDownloadArchive = { downloads.saveDefault(archiveDownloadTarget) },
                        downloadBusy = downloadBusy,
                    )
                } else {
                    ArchiveTreeList(
                        archive = archive,
                        listing = listing,
                        tree = archive.tree,
                        padding = padding,
                        controller = controller,
                        downloads = downloads,
                        downloadBusy = downloadBusy,
                    )
                }
            }
        }
    }

    if (menuOpen) {
        JActionSheet(options, { menuOpen = false }, title = archiveName)
    }
}

@Composable
private fun ArchiveEmptyView(
    listing: SessionArchiveListing,
    padding: PaddingValues,
    onDownloadArchive: () -> Unit,
    downloadBusy: Boolean,
) {
    val locale = currentLocale
    val detail = if (listing.unsafeEntries > 0) {
        pluralStringResource(
            R.plurals.files_archive_unsafe_skipped,
            listing.unsafeEntries,
            LocalizedFormats.number(listing.unsafeEntries, locale),
        )
    } else {
        stringResource(R.string.files_archive_empty_detail)
    }
    LazyColumn(Modifier.fillMaxSize().testTag("archive-empty"), contentPadding = padding) {
        item {
            JEmptyState(
                title = stringResource(R.string.files_archive_empty_title),
                description = detail,
                icon = PersonaIcons.archive,
                action = {
                    JButton(
                        text = stringResource(R.string.files_archive_download_archive),
                        onClick = onDownloadArchive,
                        kind = JButtonKind.Secondary,
                        icon = PersonaIcons.down,
                        enabled = !downloadBusy,
                    )
                },
            )
        }
    }
}

@Composable
private fun ArchiveTreeList(
    archive: ArchiveBrowserState,
    listing: SessionArchiveListing,
    tree: ArchiveTree,
    padding: PaddingValues,
    controller: FilesController,
    downloads: FileDownloadHandle,
    downloadBusy: Boolean,
) {
    val listState = rememberLazyListState(
        initialFirstVisibleItemIndex = archive.scrollIndex,
        initialFirstVisibleItemScrollOffset = archive.scrollOffset,
    )
    DisposableEffect(archive.path, listState) {
        onDispose {
            controller.saveArchiveScroll(listState.firstVisibleItemIndex, listState.firstVisibleItemScrollOffset)
        }
    }

    val now = remember { Instant.now() }
    val feedback = LocalAppFeedback.current
    val resources = LocalResources.current
    val locale = currentLocale
    val copy = rememberCopy()
    val visibleRows = archive.visibleRows

    LazyColumn(
        modifier = Modifier.fillMaxSize().testTag("archive-tree"),
        state = listState,
        contentPadding = PaddingValues(
            start = pagePadding,
            end = pagePadding,
            top = padding.calculateTopPadding() + Tokens.Space.s,
            bottom = padding.calculateBottomPadding() + Tokens.Space.xl,
        ),
    ) {
        item(key = "archive-summary", contentType = "summary") {
            ArchiveSummarySection(listing = listing, files = tree.files, folders = tree.folders)
        }
        if (archive.offersFilter || (archive.hasFolders && !archive.filtering)) {
            item(key = "archive-controls", contentType = "controls") {
                ArchiveControlsBar(
                    offersFilter = archive.offersFilter,
                    filter = archive.filter,
                    onFilterChange = controller::setArchiveFilter,
                    showExpandToggle = archive.hasFolders && !archive.filtering,
                    allExpanded = archive.allExpanded,
                    onToggleExpandAll = { controller.setAllArchiveFolders(!archive.allExpanded) },
                )
            }
        }
        if (visibleRows.isEmpty() && archive.filtering) {
            item(key = "archive-no-matches", contentType = "empty") {
                JEmptyState(
                    title = stringResource(R.string.files_archive_no_matches),
                    description = stringResource(R.string.files_archive_no_matches_detail),
                    icon = PersonaIcons.search,
                    action = {
                        JButton(
                            text = stringResource(R.string.files_archive_clear_filter),
                            onClick = { controller.setArchiveFilter("") },
                            kind = JButtonKind.Secondary,
                        )
                    },
                )
            }
        } else {
            itemsIndexed(
                items = visibleRows,
                key = { _, nodeIndex -> "archive:${tree.nodes[nodeIndex].path}" },
                contentType = { _, nodeIndex -> if (tree.nodes[nodeIndex].isDir) "dir" else "file" },
            ) { rowIndex, nodeIndex ->
                val node = tree.nodes[nodeIndex]
                val block = ArchiveEntryBlock.of(node, listing.maxEntryBytes)
                val isExpanded = node.isDir && (archive.filtering || node.path in archive.expanded)
                val entryTarget = if (!node.isDir && block == null) {
                    FileDownloadTarget.fromArchiveEntry(
                        archivePath = listing.path.ifBlank { archive.path },
                        entryPath = node.path,
                        entryName = node.name,
                        size = node.size,
                        sizeKnown = node.sizeKnown,
                        mime = node.mime,
                        revision = listing.revision,
                    )
                } else null

                JGroupItem(GroupPosition.of(rowIndex, visibleRows.size)) {
                    ArchiveEntryRow(
                        node = node,
                        expanded = isExpanded,
                        filtering = archive.filtering,
                        block = block,
                        now = now,
                        locale = locale,
                        downloadBusy = downloadBusy,
                        onActivate = {
                            when {
                                node.isDir -> controller.toggleArchiveFolder(node.path)
                                block == null -> {
                                    controller.saveArchiveScroll(
                                        listState.firstVisibleItemIndex,
                                        listState.firstVisibleItemScrollOffset,
                                    )
                                    controller.openArchiveEntry(node)
                                }
                                else -> {
                                    val _ = feedback?.notice(block.hint(resources, locale), FeedbackStyle.Info)
                                }
                            }
                        },
                        onCopyPath = { copy(node.path, resources.getString(R.string.files_path_copied)) },
                        onDownload = entryTarget?.let { target -> { downloads.saveDefault(target) } },
                        onSaveAs = entryTarget?.let { target -> { downloads.saveAs(target) } },
                        onShare = entryTarget?.let { target -> { downloads.share(target) } },
                    )
                }
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun ArchiveSummarySection(
    listing: SessionArchiveListing,
    files: Int,
    folders: Int,
) {
    val locale = currentLocale
    val filesText = pluralStringResource(R.plurals.files_archive_files, files, LocalizedFormats.number(files, locale))
    val foldersText = if (folders > 0) {
        pluralStringResource(R.plurals.files_archive_folders, folders, LocalizedFormats.number(folders, locale))
    } else null
    val sizeText = fileSize(listing.size, locale)
    val summaryParts = listOfNotNull(filesText, foldersText, sizeText).joinToString(" · ")

    Column(
        modifier = Modifier
            .fillMaxWidth()
            .padding(bottom = Tokens.Space.s)
            .testTag("archive-summary"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        JCard(Modifier.fillMaxWidth()) {
            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                itemVerticalAlignment = Alignment.CenterVertically,
            ) {
                if (listing.format.isNotBlank()) {
                    JTag(listing.format.uppercase(Locale.ROOT), Tone.Neutral)
                }
                Text(
                    text = summaryParts,
                    style = PersonaTheme.type.caption,
                    color = PersonaTheme.palette.ink2,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
        if (listing.unsafeEntries > 0) {
            JNotice(
                text = pluralStringResource(
                    R.plurals.files_archive_unsafe_skipped,
                    listing.unsafeEntries,
                    LocalizedFormats.number(listing.unsafeEntries, locale),
                ),
                modifier = Modifier.fillMaxWidth().testTag("archive-unsafe-notice"),
                status = Status.Working,
                icon = PersonaIcons.error,
            )
        }
    }
}

@Composable
private fun ArchiveControlsBar(
    offersFilter: Boolean,
    filter: String,
    onFilterChange: (String) -> Unit,
    showExpandToggle: Boolean,
    allExpanded: Boolean,
    onToggleExpandAll: () -> Unit,
) {
    Column(
        modifier = Modifier.fillMaxWidth().padding(bottom = Tokens.Space.s),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
    ) {
        if (offersFilter) {
            JSearchField(
                query = filter,
                onQueryChange = onFilterChange,
                placeholder = stringResource(R.string.files_archive_filter_placeholder),
                modifier = Modifier.fillMaxWidth().testTag("archive-filter"),
                onClear = { onFilterChange("") },
            )
        }
        if (showExpandToggle) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.End,
                verticalAlignment = Alignment.CenterVertically,
            ) {
                JButton(
                    text = stringResource(if (allExpanded) R.string.files_archive_collapse_all else R.string.files_archive_expand_all),
                    onClick = onToggleExpandAll,
                    modifier = Modifier.testTag("archive-expand-toggle"),
                    kind = JButtonKind.Quiet,
                    size = JButtonSize.Small,
                    icon = if (allExpanded) PersonaIcons.collapse else PersonaIcons.expand,
                )
            }
        }
    }
}

@Composable
private fun ArchiveEntryRow(
    node: ArchiveTreeNode,
    expanded: Boolean,
    filtering: Boolean,
    block: ArchiveEntryBlock?,
    now: Instant,
    locale: Locale,
    downloadBusy: Boolean,
    onActivate: () -> Unit,
    onCopyPath: () -> Unit,
    onDownload: (() -> Unit)?,
    onSaveAs: (() -> Unit)?,
    onShare: (() -> Unit)?,
) {
    var menuOpen by remember(node.path) { mutableStateOf(false) }
    val palette = PersonaTheme.palette
    val resources = LocalResources.current
    val readable = !node.isDir && block == null

    val actions = buildList {
        if (node.isDir && !filtering) {
            add(
                JAction(
                    label = stringResource(if (expanded) R.string.files_archive_collapse_folder else R.string.files_archive_expand_folder),
                    icon = if (expanded) PersonaIcons.collapse else PersonaIcons.expand,
                    onClick = onActivate,
                ),
            )
        }
        if (readable) {
            add(JAction(stringResource(R.string.files_archive_open_entry), PersonaIcons.file, onClick = onActivate))
            onDownload?.let {
                add(
                    JAction(
                        label = stringResource(R.string.files_archive_download_entry),
                        icon = PersonaIcons.down,
                        enabled = !downloadBusy,
                        separatorBefore = true,
                        onClick = it,
                    ),
                )
            }
            onSaveAs?.let {
                add(
                    JAction(
                        label = stringResource(R.string.files_save_as),
                        icon = PersonaIcons.folder,
                        enabled = !downloadBusy,
                        onClick = it,
                    ),
                )
            }
            onShare?.let {
                add(
                    JAction(
                        label = stringResource(R.string.files_share),
                        icon = PersonaIcons.share,
                        enabled = !downloadBusy,
                        onClick = it,
                    ),
                )
            }
        }
        add(
            JAction(
                label = stringResource(R.string.files_copy_path),
                icon = PersonaIcons.copy,
                separatorBefore = isNotEmpty(),
                onClick = onCopyPath,
            ),
        )
    }

    val stateDesc = if (node.isDir) {
        stringResource(if (expanded) R.string.files_archive_collapse_folder else R.string.files_archive_expand_folder)
    } else null

    val detail = buildArchiveRowMeta(node, resources, now, locale)
    val indent = Tokens.Space.l * node.depth.coerceAtMost(MAX_ARCHIVE_INDENT)

    JRow(
        modifier = Modifier
            .testTag("archive-row-${node.path}")
            .then(if (stateDesc != null) Modifier.semantics { stateDescription = stateDesc } else Modifier),
        onClick = onActivate,
        onLongClick = { menuOpen = true },
        chevron = false,
        trailing = {
            Row(
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                when (block) {
                    ArchiveEntryBlock.Encrypted -> JTag(stringResource(R.string.files_archive_badge_encrypted), Tone.Caution)
                    is ArchiveEntryBlock.Symlink -> JTag(stringResource(R.string.files_archive_badge_symlink), Tone.Neutral)
                    is ArchiveEntryBlock.TooLarge -> JTag(stringResource(R.string.files_archive_badge_too_large), Tone.Neutral)
                    null -> Unit
                }
                if (readable) {
                    JIconButton(
                        icon = PersonaIcons.moreMenu,
                        contentDescription = stringResource(R.string.files_entry_actions, node.name),
                        onClick = { menuOpen = true },
                    )
                }
            }
        },
    ) {
        if (node.depth > 0) {
            Spacer(Modifier.width(indent))
        }
        Row(
            modifier = Modifier
                .weight(1f)
                .then(if (!node.isDir && !readable) Modifier.stableAlpha(DISABLED_ENTRY_ALPHA) else Modifier),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            if (node.isDir) {
                JIcon(
                    icon = if (expanded) PersonaIcons.expand else PersonaIcons.disclosure,
                    contentDescription = null,
                    size = Tokens.Size.markS,
                    tint = palette.ink3,
                    decorative = true,
                )
            } else {
                Spacer(Modifier.width(Tokens.Size.markS))
            }
            JIcon(
                icon = archiveNodeIcon(node),
                contentDescription = null,
                tint = when {
                    node.isDir -> palette.accent
                    node.encrypted -> palette.paletteTone(Tone.Caution).dot
                    else -> palette.ink2
                },
                decorative = true,
            )
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
                Text(
                    text = node.name,
                    style = if (node.isDir) PersonaTheme.type.bodyStrong else PersonaTheme.type.body,
                    color = if (block == null) palette.ink else palette.ink2,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                if (detail.isNotEmpty()) {
                    Text(
                        text = detail,
                        style = PersonaTheme.type.caption.copy(fontWeight = FontWeight.Normal),
                        color = palette.ink2,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
        }
    }

    if (menuOpen) {
        JActionSheet(actions, { menuOpen = false }, title = node.name)
    }
}

private fun archiveNodeIcon(node: ArchiveTreeNode): PhIcon = when {
    node.isDir -> PersonaIcons.folderFilled
    node.encrypted -> PersonaIcons.locked
    node.symlink -> PersonaIcons.link
    else -> archiveFileIcon(node.name)
}

internal fun archiveFileIcon(name: String): PhIcon = when {
    ArchiveFileType.matches(name) -> PersonaIcons.archive
    FilesPaths.extension(name) in setOf("md", "markdown", "mdx", "txt", "rtf", "pdf") -> PersonaIcons.fileText
    FilesPaths.extension(name) in setOf("png", "jpg", "jpeg", "gif", "webp", "heic", "heif", "bmp", "svg", "avif") -> PersonaIcons.fileImage
    FilesPaths.extension(name) in setOf("mp3", "m4a", "aac", "wav", "ogg", "oga", "opus", "flac") -> PersonaIcons.music
    FilesPaths.extension(name) in setOf("mp4", "m4v", "mov", "webm", "mkv", "avi") -> PersonaIcons.video
    FilesPaths.extension(name) in setOf(
        "kt", "kts", "java", "go", "rs", "swift", "ts", "tsx", "js", "jsx", "py", "rb", "c", "h", "cpp", "m",
        "sh", "zsh", "json", "yaml", "yml", "toml", "xml", "html", "css", "sql", "gradle", "plist",
    ) -> PersonaIcons.agents
    else -> PersonaIcons.file
}

private fun buildArchiveRowMeta(
    node: ArchiveTreeNode,
    resources: android.content.res.Resources,
    now: Instant,
    locale: Locale,
): String {
    val modified = fileDate(resources, node.mtime, now)
    if (node.isDir) {
        val count = resources.getQuantityString(
            R.plurals.files_archive_items,
            node.fileCount,
            LocalizedFormats.number(node.fileCount, locale),
        )
        return listOfNotNull(count, modified).joinToString(" · ")
    }
    if (node.symlink) {
        val targetText = node.linkTarget?.takeIf { it.isNotBlank() }?.let {
            resources.getString(R.string.files_archive_symlink_target, it)
        }
        return listOfNotNull(targetText, modified).joinToString(" · ")
    }
    val sizeText = if (node.sizeKnown) fileSize(node.size, locale) else null
    return listOfNotNull(sizeText, modified).joinToString(" · ")
}

/** Shared plain-language error screen for archive listing and single-entry failures. */
@Composable
internal fun ArchiveProblemPage(
    problem: ArchiveProblem,
    padding: PaddingValues,
    onRetry: (() -> Unit)?,
    onDownloadArchive: (() -> Unit)?,
    downloadBusy: Boolean,
) {
    val resources = LocalResources.current
    val icon = when (problem) {
        ArchiveProblem.Encrypted -> PersonaIcons.locked
        ArchiveProblem.NotFound -> PersonaIcons.file
        ArchiveProblem.Unsupported -> PersonaIcons.archive
        else -> PersonaIcons.error
    }
    LazyColumn(Modifier.fillMaxSize().testTag("archive-problem"), contentPadding = padding) {
        item {
            JEmptyState(
                title = stringResource(problem.titleRes),
                description = problem.message(resources),
                icon = icon,
                action = {
                    Column(
                        horizontalAlignment = Alignment.CenterHorizontally,
                        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                    ) {
                        if (onRetry != null && (problem.retryable || problem.reloadArchive)) {
                            JButton(
                                text = stringResource(if (problem.reloadArchive) R.string.files_archive_reload else R.string.files_retry),
                                onClick = onRetry,
                                modifier = Modifier.testTag("archive-problem-retry"),
                                kind = JButtonKind.Primary,
                                icon = PersonaIcons.retry,
                            )
                        }
                        if (onDownloadArchive != null) {
                            JButton(
                                text = stringResource(R.string.files_archive_download_archive),
                                onClick = onDownloadArchive,
                                modifier = Modifier.testTag("archive-problem-download"),
                                kind = JButtonKind.Secondary,
                                icon = PersonaIcons.down,
                                enabled = !downloadBusy,
                            )
                        }
                    }
                },
            )
        }
    }
}
