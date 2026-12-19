package persona.feature.chat

import android.content.Context
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.BitmapRegionDecoder
import android.graphics.Canvas
import android.graphics.Paint
import android.graphics.Path
import android.graphics.Rect
import android.graphics.RectF
import android.os.Build
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.Immutable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.graphics.layer.GraphicsLayer
import androidx.compose.ui.graphics.toArgb
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.layout.Layout
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Constraints
import androidx.compose.ui.unit.Density
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.isActive
import kotlinx.coroutines.withContext
import persona.core.designsystem.AppStyle
import persona.core.designsystem.ContentTokens
import persona.core.designsystem.JAgentMark
import persona.core.designsystem.JAvatar
import persona.core.designsystem.JDivider
import persona.core.designsystem.JIcon
import persona.core.designsystem.LocalGlassSource
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.ReadingContent
import persona.core.designsystem.Tokens
import persona.core.designsystem.UserBubbleFrame
import persona.core.designsystem.icons.PersonaIcons
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.FileOutputStream
import kotlin.math.ceil
import kotlin.math.max
import kotlin.math.min
import kotlin.math.roundToInt

/** One rendered PNG page of a multi-message image export. */
@Immutable
internal data class ExportPageFile(
    val pageNumber: Int,
    val totalPages: Int,
    val file: File,
    val widthPx: Int,
    val heightPx: Int,
)

/** One crisp vertical slice of an exported PNG page for memory-safe LazyColumn preview. */
@Immutable
internal data class ExportPreviewTile(
    val page: ExportPageFile,
    val tileIndex: Int,
    val totalTiles: Int,
    val srcTopPx: Int,
    val srcBottomPx: Int,
) {
    val heightPx: Int get() = (srcBottomPx - srcTopPx).coerceAtLeast(1)
}

/** One discrete visual block rendered into its own bounded GraphicsLayer before pagination. */
internal sealed interface ExportRenderBlock {
    val key: String
    val gapBeforeDp: Float

    data class Heading(
        override val key: String,
        val title: String,
        val subtitle: String,
    ) : ExportRenderBlock {
        override val gapBeforeDp: Float = 0f
    }

    data class UserBubble(
        override val key: String,
        val message: ExportMessage,
        val photos: List<Bitmap>,
        override val gapBeforeDp: Float,
    ) : ExportRenderBlock

    data class AssistantFirst(
        override val key: String,
        val message: ExportMessage,
        val piece: ExportParts.Piece?,
        override val gapBeforeDp: Float,
    ) : ExportRenderBlock

    data class AssistantPart(
        override val key: String,
        val piece: ExportParts.Piece,
        override val gapBeforeDp: Float,
    ) : ExportRenderBlock
}

/** Palette colors resolved in Compose and handed to the off-main-thread Canvas page composer. */
internal data class ExportCanvasColors(
    val backdropArgb: Int,
    val cardArgb: Int,
    val borderArgb: Int,
)

/** A captured block compressed to PNG bytes to keep memory bounded on long conversations. */
internal data class CapturedExportBlock(
    val pngBytes: ByteArray,
    val widthPx: Int,
    val heightPx: Int,
    val gapBeforePx: Int,
    val blankRows: List<Int>,
)

/** Computed page plan ready to render final numbered footers and compose PNG files. */
internal data class PlannedExportPages(
    val slicesByPage: List<List<ExportPages.Slice>>,
    val capturedBlocks: List<CapturedExportBlock>,
    val widthPx: Int,
    val scale: Int,
    val colors: ExportCanvasColors,
    val cardInsetPx: Int,
    val marginPx: Int,
    val topPadPx: Int,
    val bottomPadPx: Int,
    val footerGapPx: Int,
    val footerProbeHeightPx: Int,
)

/**
 * Offscreen block composer and ~16,000px paginator for Export image (#9470).
 * Captures each block independently, immediately compresses to PNG + recycles bitmaps, splits across
 * safe block or blank-row boundaries, and writes final numbered PNG pages to `cache/shared/chat-export/`.
 */
internal object ChatExportRenderer {
    const val EXPORT_DIR = "shared/chat-export"
    const val MAX_PHOTOS_PER_MESSAGE = 4
    const val MAX_PREVIEW_TILE_PX = 2_048
    const val STALE_RUN_TTL_MS = 15L * 60L * 1_000L
    const val MAX_RECENT_RUNS = 8

    fun outputFolder(context: Context): File = File(context.cacheDir, EXPORT_DIR)

    /** Builds the ordered list of renderable blocks from resolved [messages]. */
    fun buildBlocks(
        messages: List<ExportMessage>,
        title: String,
        subtitle: String,
        showHeading: Boolean,
        photosByMessageId: Map<String, List<Bitmap>> = emptyMap(),
    ): List<ExportRenderBlock> {
        val blocks = mutableListOf<ExportRenderBlock>()
        if (showHeading && (title.isNotBlank() || subtitle.isNotBlank())) {
            blocks += ExportRenderBlock.Heading(key = "heading", title = title, subtitle = subtitle)
        }
        val messageGap = Tokens.Space.Standard.l.value
        val partGap = Tokens.Space.Standard.m.value
        val codeGap = Tokens.Space.Standard.xxs.value
        for ((mIndex, message) in messages.withIndex()) {
            val gap = if (blocks.isEmpty()) 0f else messageGap
            if (message.isUser) {
                val resolvedPhotos = photosByMessageId[message.id].orEmpty().take(MAX_PHOTOS_PER_MESSAGE)
                // Skip user messages whose sanitized body is empty and that carry no images so staging never sees a 0px block.
                if (resolvedPhotos.isEmpty() && message.text.isBlank() && !message.hasImages) {
                    continue
                }
                blocks += ExportRenderBlock.UserBubble(
                    key = "user-$mIndex-${message.id}",
                    message = message,
                    photos = resolvedPhotos,
                    gapBeforeDp = gap,
                )
                continue
            }
            val pieces = ExportParts.of(message.text)
            if (pieces.isEmpty()) {
                blocks += ExportRenderBlock.AssistantFirst(
                    key = "reply-$mIndex-${message.id}-empty",
                    message = message,
                    piece = null,
                    gapBeforeDp = gap,
                )
            } else {
                pieces.forEachIndexed { pIndex, piece ->
                    if (pIndex == 0) {
                        blocks += ExportRenderBlock.AssistantFirst(
                            key = "reply-$mIndex-${message.id}-0",
                            message = message,
                            piece = piece,
                            gapBeforeDp = gap,
                        )
                    } else {
                        val followsCode = pieces[pIndex - 1].isCodePiece && piece.isCodePiece
                        blocks += ExportRenderBlock.AssistantPart(
                            key = "reply-$mIndex-${message.id}-$pIndex",
                            piece = piece,
                            gapBeforeDp = if (followsCode) codeGap else partGap,
                        )
                    }
                }
            }
        }
        return blocks
    }

    /** Pre-parses all Markdown pieces off the main thread so staging Compose renders synchronously on frame 1. */
    suspend fun prewarmMarkdown(blocks: List<ExportRenderBlock>): ChatMarkdownCache = withContext(Dispatchers.Default) {
        val cache = ChatMarkdownCache()
        val entries = buildList {
            for (block in blocks) {
                when (block) {
                    is ExportRenderBlock.AssistantFirst -> block.piece?.let { add(block.key to it.markdown) }
                    is ExportRenderBlock.AssistantPart -> add(block.key to block.piece.markdown)
                    else -> Unit
                }
            }
        }
        cache.keep(entries.map { it.first })
        for ((id, md) in entries) {
            cache.parse(id, md, streaming = false)
        }
        cache
    }

    /** Loads up to [MAX_PHOTOS_PER_MESSAGE] user photos per message, downsampled to fit the export column. */
    suspend fun loadUserPhotos(
        messages: List<ExportMessage>,
        columnWidthPx: Int,
        photos: AttachedPhotos?,
    ): Map<String, List<Bitmap>> {
        if (photos == null) return emptyMap()
        val maxSide = max(columnWidthPx, 640)
        return withContext(Dispatchers.IO) {
            val out = LinkedHashMap<String, List<Bitmap>>()
            var inProgress: MutableList<Bitmap>? = null
            try {
                for (message in messages) {
                    ensureActive()
                    if (!message.isUser || message.photos.isEmpty()) continue
                    val loaded = mutableListOf<Bitmap>()
                    inProgress = loaded
                    for (path in message.photos.take(MAX_PHOTOS_PER_MESSAGE)) {
                        ensureActive()
                        try {
                            val rawBytes = photos.bytes(path)
                            val decoded = decodeSampledBitmap(rawBytes, maxSide)
                            if (decoded != null) loaded += decoded
                        } catch (cancelled: CancellationException) {
                            throw cancelled
                        } catch (_: Exception) {
                            // Missing or unreadable photo does not block exporting the rest of the message.
                        }
                    }
                    inProgress = null
                    if (loaded.isNotEmpty()) out[message.id] = loaded
                }
                ensureActive()
                out
            } catch (cancelled: CancellationException) {
                inProgress?.forEach { if (!it.isRecycled) it.recycle() }
                out.values.forEach { list -> list.forEach { if (!it.isRecycled) it.recycle() } }
                out.clear()
                throw cancelled
            }
        }
    }

    /** Computes the vertical content room available per page for a given width, scale, and footer height. */
    fun computeRoomPx(
        widthPx: Int,
        scale: Int,
        footerHeightPx: Int,
        maxPageHeightPxOverride: Int? = null,
    ): Int {
        val cardInsetPx = (Tokens.Space.Standard.m.value * scale).roundToInt()
        val topPadPx = (Tokens.Space.Standard.xl.value * scale).roundToInt()
        val bottomPadPx = (Tokens.Space.Standard.l.value * scale).roundToInt()
        val footerGapPx = (Tokens.Space.Standard.l.value * scale).roundToInt()
        val maxPagePx = maxPageHeightPxOverride ?: ExportPages.maxPageHeightPx(widthPx)
        val chromePx = 2 * cardInsetPx + topPadPx + bottomPadPx + footerGapPx + footerHeightPx
        return max(ExportPages.LEAST_DP * scale, maxPagePx - chromePx)
    }

    /** Compresses a captured block bitmap to PNG bytes, extracts blank rows if taller than [roomPx], and recycles it. */
    suspend fun captureToPng(
        bitmap: Bitmap,
        gapBeforePx: Int,
        roomPx: Int,
    ): CapturedExportBlock = try {
        withContext(Dispatchers.Default) {
            val software = ensureSoftwareBitmap(bitmap)
            try {
                val w = software.width
                val h = software.height
                val blanks = if (h > roomPx) ExportSlicer.blankRows(software) else emptyList()
                val bytes = ByteArrayOutputStream().use { stream ->
                    software.compress(Bitmap.CompressFormat.PNG, 100, stream)
                    stream.toByteArray()
                }
                CapturedExportBlock(
                    pngBytes = bytes,
                    widthPx = w,
                    heightPx = h,
                    gapBeforePx = gapBeforePx,
                    blankRows = blanks,
                )
            } finally {
                if (software !== bitmap && !software.isRecycled) software.recycle()
            }
        }
    } finally {
        if (!bitmap.isRecycled) bitmap.recycle()
    }

    /** Encodes a footer bitmap to PNG bytes and recycles it immediately, even if cancelled before dispatch. */
    suspend fun encodeFooterPng(bitmap: Bitmap): Pair<ByteArray, Int> = try {
        withContext(Dispatchers.Default) {
            val software = ensureSoftwareBitmap(bitmap)
            try {
                val height = software.height
                val bytes = ByteArrayOutputStream().use { stream ->
                    software.compress(Bitmap.CompressFormat.PNG, 100, stream)
                    stream.toByteArray()
                }
                bytes to height
            } finally {
                if (software !== bitmap && !software.isRecycled) software.recycle()
            }
        }
    } finally {
        if (!bitmap.isRecycled) bitmap.recycle()
    }

    /** Plans page slices from already-captured blocks. */
    fun planPages(
        capturedBlocks: List<CapturedExportBlock>,
        footerProbeHeightPx: Int,
        widthPx: Int,
        scale: Int,
        colors: ExportCanvasColors,
        maxPageHeightPxOverride: Int? = null,
    ): PlannedExportPages {
        val cardInsetPx = (Tokens.Space.Standard.m.value * scale).roundToInt()
        val marginPx = (Tokens.Space.Standard.l.value * scale).roundToInt()
        val topPadPx = (Tokens.Space.Standard.xl.value * scale).roundToInt()
        val bottomPadPx = (Tokens.Space.Standard.l.value * scale).roundToInt()
        val footerGapPx = (Tokens.Space.Standard.l.value * scale).roundToInt()
        val roomPx = computeRoomPx(widthPx, scale, footerProbeHeightPx, maxPageHeightPxOverride)
        val leastPx = (ExportPages.LEAST_DP * scale).coerceAtMost(roomPx)
        val slicesByPage = ExportPages.split(
            heights = capturedBlocks.map { it.heightPx },
            gaps = capturedBlocks.map { it.gapBeforePx },
            room = roomPx,
            least = leastPx,
        ) { blockIndex, from, limit ->
            ExportSlicer.bestCut(capturedBlocks[blockIndex].blankRows, from, limit, leastPx)
        }
        return PlannedExportPages(
            slicesByPage = slicesByPage,
            capturedBlocks = capturedBlocks,
            widthPx = widthPx,
            scale = scale,
            colors = colors,
            cardInsetPx = cardInsetPx,
            marginPx = marginPx,
            topPadPx = topPadPx,
            bottomPadPx = bottomPadPx,
            footerGapPx = footerGapPx,
            footerProbeHeightPx = footerProbeHeightPx,
        )
    }

    /**
     * Composes each planned page with its footer PNG into [folder], recycling every intermediate
     * and page bitmap immediately after writing to disk.
     */
    suspend fun writePages(
        plan: PlannedExportPages,
        footerPngs: List<ByteArray>,
        folder: File,
    ): List<ExportPageFile> = withContext(Dispatchers.Default) {
        val totalPages = plan.slicesByPage.size
        if (totalPages == 0) return@withContext emptyList()
        val cornerRadiusPx = Tokens.Radius.panel.value * plan.scale
        val borderWidthPx = max(1f, plan.scale * 0.5f)

        val runFolder = File(folder, "run-${System.nanoTime()}")
        withContext(Dispatchers.IO) {
            folder.mkdirs()
            runFolder.mkdirs()
        }

        val out = mutableListOf<ExportPageFile>()
        for ((pageIndex, slices) in plan.slicesByPage.withIndex()) {
            ensureActive()
            val footerBytes = footerPngs.getOrElse(pageIndex) { footerPngs.last() }
            var footerBitmap: Bitmap? = null
            var pageBitmap: Bitmap? = null
            try {
                footerBitmap = BitmapFactory.decodeByteArray(footerBytes, 0, footerBytes.size)
                val footerHeightPx = footerBitmap?.height ?: plan.footerProbeHeightPx

                var contentHeightPx = 0
                slices.forEachIndexed { idx, slice ->
                    if (idx > 0) contentHeightPx += plan.capturedBlocks[slice.block].gapBeforePx
                    contentHeightPx += slice.height
                }
                val cardHeightPx = plan.topPadPx + contentHeightPx + plan.footerGapPx + footerHeightPx + plan.bottomPadPx
                val totalHeightPx = cardHeightPx + 2 * plan.cardInsetPx
                val createdPage = Bitmap.createBitmap(plan.widthPx, totalHeightPx, Bitmap.Config.ARGB_8888)
                pageBitmap = createdPage
                val canvas = Canvas(createdPage)
                canvas.drawColor(plan.colors.backdropArgb)

                val cardRect = RectF(
                    plan.cardInsetPx.toFloat(),
                    plan.cardInsetPx.toFloat(),
                    (plan.widthPx - plan.cardInsetPx).toFloat(),
                    (plan.cardInsetPx + cardHeightPx).toFloat(),
                )
                val cardPath = Path().apply {
                    addRoundRect(cardRect, cornerRadiusPx, cornerRadiusPx, Path.Direction.CW)
                }

                val cardPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
                    color = plan.colors.cardArgb
                    style = Paint.Style.FILL
                }
                canvas.drawPath(cardPath, cardPaint)

                canvas.save()
                canvas.clipPath(cardPath)
                var y = plan.cardInsetPx + plan.topPadPx
                var decodedIndex = -1
                var decodedBitmap: Bitmap? = null
                try {
                    for ((idx, slice) in slices.withIndex()) {
                        if (idx > 0) y += plan.capturedBlocks[slice.block].gapBeforePx
                        if (decodedIndex != slice.block) {
                            decodedBitmap?.recycle()
                            val bytes = plan.capturedBlocks[slice.block].pngBytes
                            decodedBitmap = BitmapFactory.decodeByteArray(bytes, 0, bytes.size)
                            decodedIndex = slice.block
                        }
                        val srcBmp = decodedBitmap
                        if (srcBmp != null) {
                            val safeFrom = slice.from.coerceIn(0, srcBmp.height)
                            val safeTo = slice.to.coerceIn(safeFrom, srcBmp.height)
                            val sliceH = safeTo - safeFrom
                            if (sliceH > 0) {
                                val srcRect = Rect(0, safeFrom, srcBmp.width, safeTo)
                                val dstRect = Rect(
                                    plan.cardInsetPx + plan.marginPx,
                                    y,
                                    plan.cardInsetPx + plan.marginPx + srcBmp.width,
                                    y + sliceH,
                                )
                                canvas.drawBitmap(srcBmp, srcRect, dstRect, null)
                            }
                        }
                        y += slice.height
                    }
                } finally {
                    decodedBitmap?.let { if (!it.isRecycled) it.recycle() }
                }

                if (footerBitmap != null) {
                    val footerTop = plan.cardInsetPx + cardHeightPx - plan.bottomPadPx - footerHeightPx
                    canvas.drawBitmap(footerBitmap, plan.cardInsetPx.toFloat(), footerTop.toFloat(), null)
                }
                canvas.restore()

                val borderPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
                    color = plan.colors.borderArgb
                    style = Paint.Style.STROKE
                    strokeWidth = borderWidthPx
                }
                canvas.drawPath(cardPath, borderPaint)

                val file = File(runFolder, "Persona-${pageIndex + 1}.png")
                withContext(Dispatchers.IO) {
                    val tmp = File(runFolder, ".Persona-${pageIndex + 1}.png.tmp")
                    FileOutputStream(tmp).use { stream ->
                        check(createdPage.compress(Bitmap.CompressFormat.PNG, 100, stream)) { "PNG compression failed" }
                    }
                    if (file.exists()) file.delete()
                    if (!tmp.renameTo(file)) {
                        tmp.copyTo(file, overwrite = true)
                        tmp.delete()
                    }
                }
                out += ExportPageFile(
                    pageNumber = pageIndex + 1,
                    totalPages = totalPages,
                    file = file,
                    widthPx = plan.widthPx,
                    heightPx = totalHeightPx,
                )
            } finally {
                footerBitmap?.let { if (!it.isRecycled) it.recycle() }
                pageBitmap?.let { if (!it.isRecycled) it.recycle() }
            }
        }
        // Keep recent runs alive while external Share Sheet targets read their FileProvider URIs; prune only stale/excess runs.
        withContext(Dispatchers.IO) {
            pruneStaleRuns(folder = folder, keep = runFolder)
        }
        out
    }

    /**
     * Deletes export run directories older than [ttlMs] or exceeding [maxRecentRuns], leaving recent runs
     * intact so external Share Sheet targets reading `FileProvider` URIs do not race with option toggles.
     */
    internal fun pruneStaleRuns(
        folder: File,
        keep: File,
        nowMs: Long = System.currentTimeMillis(),
        ttlMs: Long = STALE_RUN_TTL_MS,
        maxRecentRuns: Int = MAX_RECENT_RUNS,
    ) {
        val entries = folder.listFiles()?.filter { it != keep } ?: return
        val sorted = entries.sortedByDescending { it.lastModified() }
        val keepOthers = (maxRecentRuns - 1).coerceAtLeast(0)
        sorted.forEachIndexed { index, entry ->
            val ageMs = nowMs - entry.lastModified()
            if (ageMs >= ttlMs || index >= keepOthers) {
                entry.deleteRecursively()
            }
        }
    }

    /** Computes a width-only `inSampleSize` so tall single-page previews stay crisp without horizontal blur. */
    fun previewSampleSize(imageWidthPx: Int, targetWidthPx: Int): Int {
        if (imageWidthPx <= 0 || targetWidthPx <= 0) return 1
        var sample = 1
        while (imageWidthPx / (sample * 2) >= targetWidthPx) {
            sample *= 2
        }
        return sample
    }

    /** Splits a saved PNG page into crisp vertical preview tiles capped at [maxTileDecodedHeightPx] each. */
    fun previewTiles(
        page: ExportPageFile,
        targetWidthPx: Int,
        maxTileDecodedHeightPx: Int = MAX_PREVIEW_TILE_PX,
    ): List<ExportPreviewTile> {
        val height = page.heightPx
        if (height <= 0) return emptyList()
        val sample = previewSampleSize(page.widthPx, targetWidthPx)
        val stepSrcPx = max(1, maxTileDecodedHeightPx * sample)
        if (height <= stepSrcPx) {
            return listOf(ExportPreviewTile(page, tileIndex = 0, totalTiles = 1, srcTopPx = 0, srcBottomPx = height))
        }
        val count = ceil(height.toDouble() / stepSrcPx.toDouble()).toInt()
        return List(count) { idx ->
            val top = idx * stepSrcPx
            val bottom = min(height, top + stepSrcPx)
            ExportPreviewTile(page, tileIndex = idx, totalTiles = count, srcTopPx = top, srcBottomPx = bottom)
        }
    }

    /**
     * Decodes a crisp vertical tile `[srcTopPx, srcBottomPx)` of a saved PNG page at width-matched resolution,
     * recycling the decoded bitmap automatically if cancelled before handoff.
     */
    suspend fun decodePreviewTile(
        file: File,
        srcTopPx: Int,
        srcBottomPx: Int,
        targetWidthPx: Int,
    ): Bitmap? = withContext(Dispatchers.IO) {
        if (!file.exists() || targetWidthPx <= 0 || srcBottomPx <= srcTopPx) return@withContext null
        ensureActive()
        val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
        BitmapFactory.decodeFile(file.absolutePath, bounds)
        if (bounds.outWidth <= 0 || bounds.outHeight <= 0) return@withContext null
        val safeTop = srcTopPx.coerceIn(0, bounds.outHeight)
        val safeBottom = srcBottomPx.coerceIn(safeTop, bounds.outHeight)
        if (safeBottom <= safeTop) return@withContext null
        val sample = previewSampleSize(bounds.outWidth, targetWidthPx)
        val opts = BitmapFactory.Options().apply {
            inSampleSize = sample
            inPreferredConfig = Bitmap.Config.RGB_565
        }
        val fullPage = safeTop == 0 && safeBottom == bounds.outHeight
        var decoded: Bitmap? = null
        try {
            decoded = if (fullPage) {
                BitmapFactory.decodeFile(file.absolutePath, opts)
            } else {
                decodeRegionOrCrop(file, Rect(0, safeTop, bounds.outWidth, safeBottom), opts, bounds.outHeight)
            }
            if (!coroutineContext.isActive) {
                decoded?.let { if (!it.isRecycled) it.recycle() }
                decoded = null
                throw CancellationException()
            }
            val out = decoded
            decoded = null
            out
        } finally {
            decoded?.let { if (!it.isRecycled) it.recycle() }
        }
    }

    private fun decodeRegionOrCrop(
        file: File,
        region: Rect,
        opts: BitmapFactory.Options,
        fullHeightPx: Int,
    ): Bitmap? {
        var decoder: BitmapRegionDecoder? = null
        try {
            decoder = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
                BitmapRegionDecoder.newInstance(file.absolutePath)
            } else {
                @Suppress("DEPRECATION")
                BitmapRegionDecoder.newInstance(file.absolutePath, false)
            }
            val tile = decoder.decodeRegion(region, opts)
            if (tile != null) return tile
        } catch (_: Exception) {
            // Fall through when BitmapRegionDecoder is unavailable (e.g. unit-test shadows).
        } finally {
            decoder?.recycle()
        }
        val full = BitmapFactory.decodeFile(file.absolutePath, opts) ?: return null
        try {
            val scaleY = full.height.toFloat() / fullHeightPx.toFloat()
            val y0 = (region.top * scaleY).roundToInt().coerceIn(0, (full.height - 1).coerceAtLeast(0))
            val y1 = (region.bottom * scaleY).roundToInt().coerceIn(y0 + 1, full.height)
            return Bitmap.createBitmap(full, 0, y0, full.width, y1 - y0)
        } finally {
            if (!full.isRecycled) full.recycle()
        }
    }

    private fun decodeSampledBitmap(bytes: ByteArray, maxSidePx: Int): Bitmap? {
        val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
        BitmapFactory.decodeByteArray(bytes, 0, bytes.size, bounds)
        if (bounds.outWidth <= 0 || bounds.outHeight <= 0) return null
        val longest = max(bounds.outWidth, bounds.outHeight)
        var sample = 1
        while (longest / (sample * 2) >= maxSidePx) sample *= 2
        val opts = BitmapFactory.Options().apply { inSampleSize = sample }
        return BitmapFactory.decodeByteArray(bytes, 0, bytes.size, opts)
    }

    private fun ensureSoftwareBitmap(bitmap: Bitmap): Bitmap {
        if (bitmap.config != Bitmap.Config.HARDWARE) return bitmap
        return bitmap.copy(Bitmap.Config.ARGB_8888, false)
    }
}

/**
 * Phase-1 staging layout: measures each content block and the unnumbered single-page footer at exact
 * export width and scale, stacked at `(0, 0)` behind the opaque preview page.
 */
@Composable
internal fun ExportBlockStage(
    blocks: List<ExportRenderBlock>,
    blockLayers: List<GraphicsLayer>,
    singleFooterLayer: GraphicsLayer,
    exportWidthDp: Float,
    exportScale: Int,
    dark: Boolean,
    style: AppStyle,
    markdownCache: ChatMarkdownCache,
    emptyBlocks: MutableSet<Int>,
    onColorsResolved: (ExportCanvasColors) -> Unit,
    onAllRecorded: () -> Unit,
) {
    val cardInsetDp = Tokens.Space.Standard.m.value
    val marginDp = Tokens.Space.Standard.l.value
    val cardWidthPx = ((exportWidthDp - 2f * cardInsetDp) * exportScale).roundToInt().coerceAtLeast(1)
    val columnWidthPx = ((exportWidthDp - 2f * cardInsetDp - 2f * marginDp) * exportScale).roundToInt().coerceAtLeast(1)
    val expectedLayers = blocks.size + 1
    val recorded = androidx.compose.runtime.remember(blocks, expectedLayers) { HashSet<Int>(expectedLayers) }

    CompositionLocalProvider(
        LocalDensity provides Density(density = exportScale.toFloat(), fontScale = 1f),
        LocalInPicture provides true,
        LocalGlassSource provides null,
        LocalChatRowActions provides null,
        LocalChatMarkdownCache provides markdownCache,
    ) {
        PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
            val palette = PersonaTheme.palette
            onColorsResolved(
                ExportCanvasColors(
                    backdropArgb = palette.sunken.toArgb(),
                    cardArgb = palette.background.toArgb(),
                    borderArgb = palette.line.toArgb(),
                ),
            )
            Layout(
                modifier = Modifier.testTag("export-stage").clearAndSetSemantics {},
                content = {
                    blocks.forEachIndexed { index, block ->
                        val layer = blockLayers[index]
                        Box(
                            Modifier.drawWithContent {
                                if (index !in recorded && size.width >= 1f && size.height >= 1f) {
                                    layer.record { this@drawWithContent.drawContent() }
                                    if (recorded.add(index) && recorded.size >= expectedLayers) onAllRecorded()
                                }
                            },
                        ) {
                            ExportBlockView(block)
                        }
                    }
                    Box(
                        Modifier.drawWithContent {
                            if (blocks.size !in recorded && size.width >= 1f && size.height >= 1f) {
                                singleFooterLayer.record { this@drawWithContent.drawContent() }
                                if (recorded.add(blocks.size) && recorded.size >= expectedLayers) onAllRecorded()
                            }
                        },
                    ) {
                        ExportBrandFooter(pageLabel = null)
                    }
                },
            ) { measurables, _ ->
                val blockConstraints = Constraints(minWidth = columnWidthPx, maxWidth = columnWidthPx)
                val footerConstraints = Constraints(minWidth = cardWidthPx, maxWidth = cardWidthPx)
                val blockCount = blocks.size
                val placeables = measurables.mapIndexed { index, measurable ->
                    measurable.measure(if (index < blockCount) blockConstraints else footerConstraints)
                }
                // Defensively mark any 0-height block as empty so staging can never stall waiting for drawWithContent.
                placeables.forEachIndexed { index, placeable ->
                    if (index < blockCount && placeable.height <= 0) {
                        emptyBlocks.add(index)
                        if (recorded.add(index) && recorded.size >= expectedLayers) onAllRecorded()
                    }
                }
                layout(1, 1) {
                    placeables.forEach { it.place(0, 0) }
                }
            }
        }
    }
}

/**
 * Phase-2 staging layout (mounted only when pagination produces 2+ pages): renders exact numbered
 * footers `"1/N".."N/N"` at the card width.
 */
@Composable
internal fun ExportPagedFooterStage(
    totalPages: Int,
    footerLayers: List<GraphicsLayer>,
    exportWidthDp: Float,
    exportScale: Int,
    dark: Boolean,
    style: AppStyle,
    onAllRecorded: () -> Unit,
) {
    val cardInsetDp = Tokens.Space.Standard.m.value
    val cardWidthPx = ((exportWidthDp - 2f * cardInsetDp) * exportScale).roundToInt().coerceAtLeast(1)
    val recorded = androidx.compose.runtime.remember(totalPages) { HashSet<Int>(totalPages) }

    CompositionLocalProvider(
        LocalDensity provides Density(density = exportScale.toFloat(), fontScale = 1f),
        LocalInPicture provides true,
        LocalGlassSource provides null,
    ) {
        PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
            Layout(
                modifier = Modifier.testTag("export-stage").clearAndSetSemantics {},
                content = {
                    for (index in 0 until totalPages) {
                        val layer = footerLayers[index]
                        Box(
                            Modifier.drawWithContent {
                                if (index !in recorded && size.width >= 1f && size.height >= 1f) {
                                    layer.record { this@drawWithContent.drawContent() }
                                    if (recorded.add(index) && recorded.size >= totalPages) onAllRecorded()
                                }
                            },
                        ) {
                            ExportBrandFooter(pageLabel = "${index + 1}/$totalPages")
                        }
                    }
                },
            ) { measurables, _ ->
                val footerConstraints = Constraints(minWidth = cardWidthPx, maxWidth = cardWidthPx)
                val placeables = measurables.map { it.measure(footerConstraints) }
                layout(1, 1) {
                    placeables.forEach { it.place(0, 0) }
                }
            }
        }
    }
}

@Composable
internal fun ExportBlockView(block: ExportRenderBlock) {
    when (block) {
        is ExportRenderBlock.Heading -> ExportHeadingBlock(block.title, block.subtitle)
        is ExportRenderBlock.UserBubble -> ExportUserBubbleBlock(block.message, block.photos)
        is ExportRenderBlock.AssistantFirst -> Column(
            Modifier.fillMaxWidth(),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            ExportAuthorRow(block.message)
            block.piece?.let { piece ->
                ReadingContent {
                    ChatMarkdown(
                        text = piece.markdown,
                        id = block.key,
                        selectable = false,
                        bodyStyle = PersonaTheme.type.callout,
                        color = PersonaTheme.palette.ink,
                        streaming = false,
                    )
                }
            }
        }
        is ExportRenderBlock.AssistantPart -> ReadingContent {
            ChatMarkdown(
                text = block.piece.markdown,
                id = block.key,
                selectable = false,
                bodyStyle = PersonaTheme.type.callout,
                color = PersonaTheme.palette.ink,
                streaming = false,
            )
        }
    }
}

@Composable
internal fun ExportHeadingBlock(title: String, subtitle: String) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
        if (title.isNotBlank()) {
            Text(
                text = title,
                style = type.title,
                color = palette.ink,
            )
        }
        if (subtitle.isNotBlank()) {
            Text(
                text = subtitle,
                style = type.caption,
                color = palette.ink2,
            )
        }
        JDivider(Modifier.padding(top = Tokens.Space.s))
    }
}

@Composable
internal fun ExportAuthorRow(message: ExportMessage) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    Row(
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.sm),
    ) {
        val mark = message.mark
        when {
            message.role == ForwardMessage.Role.Persona ->
                JAvatar("", size = ContentTokens.smallAvatar, icon = PersonaIcons.persona)
            mark != null -> Box(
                Modifier
                    .size(ContentTokens.smallAvatar)
                    .clip(CircleShape)
                    .background(palette.surfaceStrong),
                contentAlignment = Alignment.Center,
            ) {
                JAgentMark(mark, size = Tokens.Size.markS)
            }
            else -> JAvatar(message.author, size = ContentTokens.smallAvatar)
        }
        Text(
            text = message.author,
            style = type.caption.copy(fontWeight = FontWeight.SemiBold),
            color = palette.ink2,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
    }
}

@Composable
internal fun ExportUserBubbleBlock(message: ExportMessage, photos: List<Bitmap>) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    val bubbleText = when {
        message.text.isNotBlank() -> message.text
        photos.isEmpty() && message.hasImages -> stringResource(R.string.chat_export_image_placeholder)
        else -> ""
    }
    Column(
        Modifier.fillMaxWidth(),
        horizontalAlignment = Alignment.End,
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
    ) {
        if (photos.isNotEmpty()) {
            ExportPhotoGrid(photos)
        }
        if (bubbleText.isNotBlank()) {
            UserBubbleFrame(own = true) {
                ReadingContent {
                    Text(
                        text = bubbleText,
                        style = type.callout,
                        color = palette.userBubbleText ?: palette.ink,
                    )
                }
            }
        }
    }
}

@Composable
private fun ExportPhotoGrid(photos: List<Bitmap>) {
    val columns = if (photos.size == 1) 1 else 2
    val rows = ceil(photos.size.toDouble() / columns).toInt()
    Column(
        horizontalAlignment = Alignment.End,
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
    ) {
        for (r in 0 until rows) {
            Row(horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                for (c in 0 until columns) {
                    val idx = r * columns + c
                    if (idx >= photos.size) break
                    val bmp = photos[idx]
                    val tileMod = if (photos.size == 1) {
                        Modifier
                            .fillMaxWidth(0.75f)
                            .heightIn(max = ContentTokens.mediaPreviewMaxHeight)
                    } else {
                        Modifier.size(Tokens.Size.box120)
                    }
                    Image(
                        bitmap = bmp.asImageBitmap(),
                        contentDescription = null,
                        contentScale = ContentScale.Crop,
                        modifier = tileMod.clip(RoundedCornerShape(Tokens.Radius.control)),
                    )
                }
            }
        }
    }
}

/**
 * Quiet official Persona brand footer (aligns with iOS `ExportFooter` / `PersonaBrandLockup` `.mark`
 * and Android `MessageShare.kt`): always displays the official Persona mark and `"Persona"`, plus
 * optional page number `"1/3"` when paginated.
 */
@Composable
internal fun ExportBrandFooter(pageLabel: String?) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    Column(
        Modifier
            .fillMaxWidth()
            .padding(horizontal = Tokens.Space.l),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        JDivider()
        Row(
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.sm),
        ) {
            JIcon(PersonaIcons.ai, null, size = Tokens.Size.markXS, tint = palette.ink3)
            Text(
                text = stringResource(R.string.chat_export_brand),
                style = type.micro.copy(fontWeight = FontWeight.SemiBold),
                color = palette.ink3,
                maxLines = 1,
            )
            if (!pageLabel.isNullOrBlank()) {
                Text(
                    text = "· $pageLabel",
                    style = type.micro,
                    color = palette.ink3,
                    maxLines = 1,
                )
            }
        }
    }
}
