package persona.feature.chat

import android.graphics.Bitmap
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.RectangleShape
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.graphics.layer.GraphicsLayer
import androidx.compose.ui.graphics.rememberGraphicsLayer
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import kotlinx.coroutines.yield
import persona.core.designsystem.FeedbackNotice
import persona.core.designsystem.FeedbackStyle
import persona.core.designsystem.JBottomBar
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JCard
import persona.core.designsystem.JChip
import persona.core.designsystem.JDivider
import persona.core.designsystem.JFullScreen
import persona.core.designsystem.JPage
import persona.core.designsystem.JSpinner
import persona.core.designsystem.JSwitchRow
import persona.core.designsystem.JToastHost
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.currentLocale
import persona.core.designsystem.hardwareShortcutDismiss
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.operationFeedback
import persona.core.designsystem.rememberToastState
import persona.core.designsystem.resolve
import persona.core.designsystem.stableAlpha
import persona.feature.chat.media.MediaShare
import java.io.File
import kotlin.math.roundToInt

/**
 * Full-screen preview and permission-free PNG share sheet for picked chat messages (#9470).
 * Aligns with iOS `ChatExportSheet`: live phone-width rendered pages, Title and date toggle,
 * Include questions toggle (when picked replies have unselected questions), multi-page previews,
 * and system Share Sheet handoff (`ACTION_SEND` / `ACTION_SEND_MULTIPLE` via `FileProvider`).
 */
@Composable
internal fun ChatExportPage(
    title: String,
    agent: String,
    offersQuestions: Boolean,
    includeQuestions: Boolean,
    onToggleIncludeQuestions: (Boolean) -> Boolean,
    loadMessages: suspend (includeQuestions: Boolean) -> List<ExportMessage>,
    photos: AttachedPhotos? = null,
    preferences: ChatExportPreferences? = null,
    onDismiss: () -> Unit,
) {
    JFullScreen(onDismiss) {
        Box(Modifier.fillMaxSize().hardwareShortcutDismiss(onDismiss)) {
            ChatExportContent(
                title = title,
                agent = agent,
                offersQuestions = offersQuestions,
                includeQuestions = includeQuestions,
                onToggleIncludeQuestions = onToggleIncludeQuestions,
                loadMessages = loadMessages,
                photos = photos,
                preferences = preferences,
                onDismiss = onDismiss,
            )
        }
    }
}

private class ExportColorHolder(var value: ExportCanvasColors? = null)

private sealed interface ExportStageState {
    data object Idle : ExportStageState

    data class Phase1Blocks(
        val runId: Int,
        val blocks: List<ExportRenderBlock>,
        val markdownCache: ChatMarkdownCache,
        val widthDp: Float,
        val scale: Int,
    ) : ExportStageState

    data class Phase2Footers(
        val runId: Int,
        val plan: PlannedExportPages,
        val widthDp: Float,
        val scale: Int,
    ) : ExportStageState
}

/** [ChatExportPage] body, directly testable with controlled [maxPageHeightPxOverride] and [onShareFiles]. */
@Composable
internal fun ChatExportContent(
    title: String,
    agent: String,
    offersQuestions: Boolean,
    includeQuestions: Boolean,
    onToggleIncludeQuestions: (Boolean) -> Boolean,
    loadMessages: suspend (includeQuestions: Boolean) -> List<ExportMessage>,
    photos: AttachedPhotos? = null,
    preferences: ChatExportPreferences? = null,
    maxPageHeightPxOverride: Int? = null,
    onShareFiles: ((List<File>) -> Boolean)? = null,
    onDismiss: () -> Unit,
) {
    val context = LocalContext.current
    val resources = LocalResources.current
    val locale = currentLocale
    val density = LocalDensity.current
    val config = LocalConfiguration.current
    val dark = PersonaTheme.darkTheme
    val style = PersonaTheme.style
    val toast = rememberToastState()
    val scope = rememberCoroutineScope()
    val listState = rememberLazyListState()

    val resolvedPrefs = remember(context, preferences) {
        preferences ?: SharedPreferencesChatExportPreferences(context)
    }
    var showHeading by remember(resolvedPrefs) { mutableStateOf(resolvedPrefs.showHeading()) }
    var attempt by remember { mutableIntStateOf(0) }
    var working by remember { mutableStateOf(true) }
    var failed by remember { mutableStateOf<String?>(null) }
    var pages by remember { mutableStateOf<List<ExportPageFile>>(emptyList()) }
    var renderRevision by remember { mutableIntStateOf(0) }
    var stageState by remember { mutableStateOf<ExportStageState>(ExportStageState.Idle) }
    var stageLaidOutRun by remember { mutableIntStateOf(0) }
    var footerLaidOutRun by remember { mutableIntStateOf(0) }
    val resolvedColorsRef = remember { ExportColorHolder() }

    // Cache loaded message bodies by includeQuestions flag so toggling Title and date never re-fetches.
    val messageCache = remember { mutableMapOf<Boolean, List<ExportMessage>>() }
    val photoCache = remember { mutableMapOf<Boolean, Map<String, List<Bitmap>>>() }
    DisposableEffect(Unit) {
        onDispose {
            photoCache.values.forEach { map -> map.values.forEach { list -> list.forEach { if (!it.isRecycled) it.recycle() } } }
            photoCache.clear()
        }
    }

    val effectiveInclude = offersQuestions && includeQuestions
    val exportWidthDp = ExportPages.exportWidthDp(config.screenWidthDp.toFloat())
    val exportScale = ExportPages.exportScale(density.density)
    val exportWidthPx = (exportWidthDp * exportScale).roundToInt()
    val columnWidthPx = ((exportWidthDp - 2f * Tokens.Space.Standard.m.value - 2f * Tokens.Space.Standard.l.value) * exportScale)
        .roundToInt()
        .coerceAtLeast(1)

    // Kick off Phase 1 whenever options, theme, style, or retry count change.
    LaunchedEffect(effectiveInclude, showHeading, dark, style, exportWidthDp, exportScale, attempt) {
        working = true
        failed = null
        val runId = renderRevision + 1
        renderRevision = runId
        stageState = ExportStageState.Idle
        try {
            val resolvedMessages = messageCache[effectiveInclude] ?: loadMessages(effectiveInclude).also {
                messageCache[effectiveInclude] = it
            }
            if (resolvedMessages.isEmpty()) {
                pages = emptyList()
                working = false
                return@LaunchedEffect
            }
            val loadedPhotos = photoCache[effectiveInclude] ?: ChatExportRenderer.loadUserPhotos(
                messages = resolvedMessages,
                columnWidthPx = columnWidthPx,
                photos = photos,
            ).also { photoCache[effectiveInclude] = it }

            val subtitle = ExportSubtitle.format(resolvedMessages, agent, locale)
            val blocks = ChatExportRenderer.buildBlocks(
                messages = resolvedMessages,
                title = title,
                subtitle = subtitle,
                showHeading = showHeading,
                photosByMessageId = loadedPhotos,
            )
            if (blocks.isEmpty()) {
                pages = emptyList()
                working = false
                return@LaunchedEffect
            }
            val markdownCache = ChatExportRenderer.prewarmMarkdown(blocks)
            stageLaidOutRun = 0
            footerLaidOutRun = 0
            stageState = ExportStageState.Phase1Blocks(
                runId = runId,
                blocks = blocks,
                markdownCache = markdownCache,
                widthDp = exportWidthDp,
                scale = exportScale,
            )
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (e: Exception) {
            stageState = ExportStageState.Idle
            failed = operationFeedback(e).text.resolve(resources)
            working = false
        }
    }

    Box(Modifier.fillMaxSize().testTag("chat-export-page")) {
        // Hidden staging layer behind the opaque JPage so GraphicsLayers record reliably without clipping.
        when (val stage = stageState) {
            ExportStageState.Idle -> Unit
            is ExportStageState.Phase1Blocks -> key(stage.runId) {
                val blockLayers = List(stage.blocks.size) { rememberGraphicsLayer() }
                val singleFooterLayer = rememberGraphicsLayer()
                val emptyBlocks = remember(stage.runId) { HashSet<Int>() }
                ExportBlockStage(
                    blocks = stage.blocks,
                    blockLayers = blockLayers,
                    singleFooterLayer = singleFooterLayer,
                    exportWidthDp = stage.widthDp,
                    exportScale = stage.scale,
                    dark = dark,
                    style = style,
                    markdownCache = stage.markdownCache,
                    emptyBlocks = emptyBlocks,
                    onColorsResolved = { resolvedColorsRef.value = it },
                    onAllRecorded = {
                        if (stageLaidOutRun != stage.runId) stageLaidOutRun = stage.runId
                    },
                )
                LaunchedEffect(stage.runId, stageLaidOutRun) {
                    if (stageLaidOutRun != stage.runId) return@LaunchedEffect
                    yield()
                    try {
                        val colors = resolvedColorsRef.value ?: error("Export palette unresolved")
                        val singleFooterBmp = withContext(Dispatchers.Main) {
                            singleFooterLayer.toImageBitmap().asAndroidBitmap()
                        }
                        val (singleFooterPng, footerHeightPx) = ChatExportRenderer.encodeFooterPng(singleFooterBmp)
                        val roomPx = ChatExportRenderer.computeRoomPx(
                            widthPx = exportWidthPx,
                            scale = stage.scale,
                            footerHeightPx = footerHeightPx,
                            maxPageHeightPxOverride = maxPageHeightPxOverride,
                        )
                        val captured = ArrayList<CapturedExportBlock>(stage.blocks.size)
                        for (index in stage.blocks.indices) {
                            if (index in emptyBlocks) continue
                            val block = stage.blocks[index]
                            val bmp = withContext(Dispatchers.Main) {
                                blockLayers[index].toImageBitmap().asAndroidBitmap()
                            }
                            val gapPx = (block.gapBeforeDp * stage.scale).roundToInt()
                            captured += ChatExportRenderer.captureToPng(bmp, gapPx, roomPx)
                        }
                        if (captured.isEmpty()) {
                            pages = emptyList()
                            stageState = ExportStageState.Idle
                            working = false
                            return@LaunchedEffect
                        }
                        val plan = ChatExportRenderer.planPages(
                            capturedBlocks = captured,
                            footerProbeHeightPx = footerHeightPx,
                            widthPx = exportWidthPx,
                            scale = stage.scale,
                            colors = colors,
                            maxPageHeightPxOverride = maxPageHeightPxOverride,
                        )
                        if (plan.slicesByPage.size <= 1) {
                            val folder = ChatExportRenderer.outputFolder(context)
                            val written = ChatExportRenderer.writePages(plan, listOf(singleFooterPng), folder)
                            pages = written
                            stageState = ExportStageState.Idle
                            working = false
                        } else {
                            stageState = ExportStageState.Phase2Footers(
                                runId = stage.runId,
                                plan = plan,
                                widthDp = stage.widthDp,
                                scale = stage.scale,
                            )
                        }
                    } catch (cancelled: CancellationException) {
                        throw cancelled
                    } catch (e: Exception) {
                        stageState = ExportStageState.Idle
                        failed = e.localizedMessage?.takeIf(String::isNotBlank) ?: operationFeedback(e).text.resolve(resources)
                        working = false
                    }
                }
            }
            is ExportStageState.Phase2Footers -> key("footers-${stage.runId}") {
                val total = stage.plan.slicesByPage.size
                val footerLayers = List(total) { rememberGraphicsLayer() }
                ExportPagedFooterStage(
                    totalPages = total,
                    footerLayers = footerLayers,
                    exportWidthDp = stage.widthDp,
                    exportScale = stage.scale,
                    dark = dark,
                    style = style,
                    onAllRecorded = {
                        if (footerLaidOutRun != stage.runId) footerLaidOutRun = stage.runId
                    },
                )
                LaunchedEffect(stage.runId, footerLaidOutRun) {
                    if (footerLaidOutRun != stage.runId) return@LaunchedEffect
                    yield()
                    try {
                        val footerPngs = ArrayList<ByteArray>(total)
                        for (index in 0 until total) {
                            val footerBmp = withContext(Dispatchers.Main) {
                                footerLayers[index].toImageBitmap().asAndroidBitmap()
                            }
                            val (bytes, _) = ChatExportRenderer.encodeFooterPng(footerBmp)
                            footerPngs += bytes
                        }
                        val folder = ChatExportRenderer.outputFolder(context)
                        val written = ChatExportRenderer.writePages(stage.plan, footerPngs, folder)
                        pages = written
                        stageState = ExportStageState.Idle
                        working = false
                    } catch (cancelled: CancellationException) {
                        throw cancelled
                    } catch (e: Exception) {
                        stageState = ExportStageState.Idle
                        failed = e.localizedMessage?.takeIf(String::isNotBlank) ?: operationFeedback(e).text.resolve(resources)
                        working = false
                    }
                }
            }
        }

        // Foreground opaque preview page.
        JPage(
            title = stringResource(R.string.chat_export_title),
            onBack = onDismiss,
            bottomBar = {
                JBottomBar {
                    Column(
                        Modifier.fillMaxWidth(),
                        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                    ) {
                        JCard(padding = Tokens.Space.flush) {
                            if (offersQuestions) {
                                JSwitchRow(
                                    title = stringResource(R.string.chat_export_include_questions),
                                    subtitle = stringResource(R.string.chat_export_include_questions_hint),
                                    checked = includeQuestions,
                                    onCheckedChange = { on ->
                                        if (!onToggleIncludeQuestions(on)) {
                                            toast.show(
                                                FeedbackNotice(
                                                    resources.getString(R.string.chat_export_select_limit, ForwardMessage.MOST),
                                                    style = FeedbackStyle.Error,
                                                ),
                                            )
                                        }
                                    },
                                    modifier = Modifier.testTag("export-toggle-questions"),
                                )
                                JDivider()
                            }
                            JSwitchRow(
                                title = stringResource(R.string.chat_export_title_and_date),
                                checked = showHeading,
                                onCheckedChange = { on ->
                                    showHeading = on
                                    resolvedPrefs.setShowHeading(on)
                                },
                                modifier = Modifier.testTag("export-toggle-heading"),
                            )
                        }
                        val shareLabel = if (pages.size > 1) {
                            stringResource(R.string.chat_export_share_count, pages.size)
                        } else {
                            stringResource(R.string.chat_export_share)
                        }
                        JButton(
                            text = shareLabel,
                            onClick = {
                                val files = pages.map { it.file }
                                val ok = onShareFiles?.invoke(files) ?: MediaShare.shareImageFiles(context, files)
                                if (!ok) {
                                    toast.show(
                                        FeedbackNotice(
                                            resources.getString(R.string.chat_viewer_share_failed),
                                            style = FeedbackStyle.Error,
                                        ),
                                    )
                                }
                            },
                            modifier = Modifier.fillMaxWidth().testTag("export-share-button"),
                            size = JButtonSize.Large,
                            icon = PersonaIcons.share,
                            enabled = !working && pages.isNotEmpty(),
                        )
                    }
                }
            },
        ) { padding ->
            Box(
                Modifier
                    .fillMaxSize()
                    .background(PersonaTheme.palette.background)
                    .padding(padding),
            ) {
                if (failed != null && !working) {
                    Column(
                        Modifier
                            .align(Alignment.Center)
                            .padding(Tokens.Space.xl),
                        horizontalAlignment = Alignment.CenterHorizontally,
                        verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
                    ) {
                        Text(
                            text = stringResource(R.string.chat_export_failed),
                            style = PersonaTheme.type.bodyStrong,
                            color = PersonaTheme.palette.ink,
                            textAlign = TextAlign.Center,
                        )
                        Text(
                            text = failed.orEmpty(),
                            style = PersonaTheme.type.caption,
                            color = PersonaTheme.palette.ink2,
                            textAlign = TextAlign.Center,
                        )
                        JButton(
                            text = stringResource(R.string.chat_export_retry),
                            onClick = { attempt++ },
                            modifier = Modifier.testTag("export-retry-button"),
                            size = JButtonSize.Medium,
                            icon = PersonaIcons.retry,
                        )
                    }
                } else {
                    ExportPagesPreviewBody(
                        pages = pages,
                        revision = renderRevision,
                        working = working,
                        listState = listState,
                        onJumpToIndex = { index -> scope.launch { listState.animateScrollToItem(index) } },
                    )
                    if (working) {
                        Column(
                            Modifier.align(Alignment.Center).testTag("export-working"),
                            horizontalAlignment = Alignment.CenterHorizontally,
                            verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                        ) {
                            JSpinner()
                            Text(
                                text = stringResource(R.string.chat_export_generating),
                                style = PersonaTheme.type.caption,
                                color = PersonaTheme.palette.ink2,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                    }
                }
            }
        }
        JToastHost(toast, Modifier.align(Alignment.TopCenter))
    }
}

private sealed interface ExportPreviewRow {
    val key: String
    val pageIndex: Int

    data class PageHeading(
        override val key: String,
        override val pageIndex: Int,
        val page: ExportPageFile,
    ) : ExportPreviewRow

    data class PageTile(
        override val key: String,
        override val pageIndex: Int,
        val tile: ExportPreviewTile,
        val addTopGap: Boolean,
    ) : ExportPreviewRow
}

@Composable
private fun ExportPagesPreviewBody(
    pages: List<ExportPageFile>,
    revision: Int,
    working: Boolean,
    listState: androidx.compose.foundation.lazy.LazyListState,
    onJumpToIndex: (Int) -> Unit,
) {
    val density = LocalDensity.current
    val config = LocalConfiguration.current
    val pageHorizontalPadPx = with(density) { (Tokens.Space.page * 2).roundToPx() }
    val fallbackWidthPx = with(density) {
        ((config.screenWidthDp.toFloat() - Tokens.Space.page.value * 2f) * density.density)
            .roundToInt()
            .coerceAtLeast(1)
    }
    var containerWidthPx by remember { mutableIntStateOf(0) }
    val targetWidthPx = (containerWidthPx - pageHorizontalPadPx).takeIf { it > 0 } ?: fallbackWidthPx

    val (rows, pageStartIndices) = remember(pages, revision, targetWidthPx) {
        val outRows = mutableListOf<ExportPreviewRow>()
        val starts = ArrayList<Int>(pages.size)
        pages.forEachIndexed { pageIndex, page ->
            starts += outRows.size
            if (page.totalPages > 1) {
                outRows += ExportPreviewRow.PageHeading(
                    key = "$revision-head-${page.pageNumber}",
                    pageIndex = pageIndex,
                    page = page,
                )
            }
            val tiles = ChatExportRenderer.previewTiles(page, targetWidthPx)
            tiles.forEachIndexed { tileIdx, tile ->
                outRows += ExportPreviewRow.PageTile(
                    key = "$revision-p${page.pageNumber}-t$tileIdx",
                    pageIndex = pageIndex,
                    tile = tile,
                    addTopGap = page.totalPages == 1 && pageIndex > 0 && tileIdx == 0,
                )
            }
        }
        outRows to starts
    }

    val visiblePageIndex = rows.getOrNull(listState.firstVisibleItemIndex)?.pageIndex ?: 0

    Column(Modifier.fillMaxSize().stableAlpha(if (working) 0.45f else 1f)) {
        if (pages.size > 1) {
            LazyRow(
                modifier = Modifier
                    .fillMaxWidth()
                    .testTag("export-page-strip")
                    .padding(top = Tokens.Space.s),
                contentPadding = PaddingValues(horizontal = Tokens.Space.page),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                itemsIndexed(pages, key = { _, p -> "chip-${p.pageNumber}" }) { index, page ->
                    JChip(
                        text = "${page.pageNumber}/${page.totalPages}",
                        selected = visiblePageIndex == index,
                        onClick = { onJumpToIndex(pageStartIndices.getOrElse(index) { 0 }) },
                        modifier = Modifier.testTag("export-page-chip-${page.pageNumber}"),
                    )
                }
            }
        }
        LazyColumn(
            state = listState,
            modifier = Modifier
                .fillMaxSize()
                .onSizeChanged { if (it.width > 0) containerWidthPx = it.width }
                .testTag("export-preview-list"),
            contentPadding = PaddingValues(
                horizontal = Tokens.Space.page,
                vertical = Tokens.Space.m,
            ),
            verticalArrangement = Arrangement.Top,
            horizontalAlignment = Alignment.CenterHorizontally,
        ) {
            itemsIndexed(rows, key = { _, row -> row.key }) { _, row ->
                when (row) {
                    is ExportPreviewRow.PageHeading -> Text(
                        text = stringResource(R.string.chat_export_page_of, row.page.pageNumber, row.page.totalPages),
                        style = PersonaTheme.type.caption,
                        color = PersonaTheme.palette.ink2,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier
                            .padding(
                                top = if (row.pageIndex > 0) Tokens.Space.m else Tokens.Space.flush,
                                bottom = Tokens.Space.xs,
                            )
                            .testTag("export-page-heading-${row.page.pageNumber}"),
                    )
                    is ExportPreviewRow.PageTile -> ExportPageTileItem(
                        tile = row.tile,
                        revision = revision,
                        targetWidthPx = targetWidthPx,
                        addTopGap = row.addTopGap,
                    )
                }
            }
        }
    }
}

@Composable
private fun ExportPageTileItem(
    tile: ExportPreviewTile,
    revision: Int,
    targetWidthPx: Int,
    addTopGap: Boolean,
) {
    val palette = PersonaTheme.palette
    val page = tile.page
    val pageLabel = stringResource(R.string.chat_export_page_label, page.pageNumber)
    var bitmap by remember(page.file.absolutePath, tile.tileIndex, revision) { mutableStateOf<Bitmap?>(null) }

    LaunchedEffect(page.file.absolutePath, tile.tileIndex, revision, targetWidthPx) {
        if (targetWidthPx <= 0) return@LaunchedEffect
        var decoded: Bitmap? = null
        try {
            decoded = ChatExportRenderer.decodePreviewTile(
                file = page.file,
                srcTopPx = tile.srcTopPx,
                srcBottomPx = tile.srcBottomPx,
                targetWidthPx = targetWidthPx,
            )
            if (!isActive) {
                decoded?.let { if (!it.isRecycled) it.recycle() }
                decoded = null
                return@LaunchedEffect
            }
            val previous = bitmap
            bitmap = decoded
            decoded = null
            if (previous != null && previous !== bitmap && !previous.isRecycled) {
                previous.recycle()
            }
        } finally {
            decoded?.let { if (!it.isRecycled) it.recycle() }
        }
    }
    DisposableEffect(page.file.absolutePath, tile.tileIndex, revision) {
        onDispose {
            bitmap?.let { if (!it.isRecycled) it.recycle() }
            bitmap = null
        }
    }

    val aspect = (page.widthPx.toFloat() / tile.heightPx.toFloat()).coerceIn(0.05f, 8f)
    val radius = Tokens.Radius.card
    val shape = when {
        tile.totalTiles == 1 -> RoundedCornerShape(radius)
        tile.tileIndex == 0 -> RoundedCornerShape(topStart = radius, topEnd = radius)
        tile.tileIndex == tile.totalTiles - 1 -> RoundedCornerShape(bottomStart = radius, bottomEnd = radius)
        else -> RectangleShape
    }
    val tileTag = when {
        tile.tileIndex == 0 -> if (bitmap != null) "export-page-ready-${page.pageNumber}" else "export-page-loading-${page.pageNumber}"
        else -> "export-page-${page.pageNumber}-tile-${tile.tileIndex}"
    }
    val imageTag = if (tile.tileIndex == 0) "export-page-${page.pageNumber}" else "export-page-${page.pageNumber}-tile-img-${tile.tileIndex}"

    Box(
        Modifier
            .fillMaxWidth()
            .padding(top = if (addTopGap) Tokens.Space.m else Tokens.Space.flush)
            .aspectRatio(aspect)
            .clip(shape)
            .background(palette.surface)
            .then(if (tile.totalTiles == 1) Modifier.border(Tokens.Size.hairline, palette.line, shape) else Modifier)
            .testTag(tileTag)
            .semantics {
                if (tile.tileIndex == 0) {
                    contentDescription = pageLabel
                    role = Role.Image
                }
            },
        contentAlignment = Alignment.Center,
    ) {
        val previewBitmap = bitmap
        if (previewBitmap != null && !previewBitmap.isRecycled) {
            Image(
                bitmap = previewBitmap.asImageBitmap(),
                contentDescription = null,
                contentScale = ContentScale.FillWidth,
                modifier = Modifier.fillMaxSize().testTag(imageTag),
            )
        }
    }
}
