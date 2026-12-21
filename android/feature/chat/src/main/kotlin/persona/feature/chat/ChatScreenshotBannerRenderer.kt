package persona.feature.chat

import android.content.Context
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.Canvas
import android.graphics.Paint
import android.graphics.Path
import android.graphics.Rect
import android.graphics.RectF
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.remember
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.graphics.layer.GraphicsLayer
import androidx.compose.ui.graphics.toArgb
import androidx.compose.ui.layout.Layout
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.unit.Constraints
import androidx.compose.ui.unit.Density
import androidx.compose.ui.unit.Dp
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.withContext
import persona.core.contracts.api.HubManager
import persona.core.designsystem.AppStyle
import persona.core.designsystem.JDivider
import persona.core.designsystem.JManagerAvatar
import persona.core.designsystem.LocalGlassSource
import persona.core.designsystem.PersonaBrandLockupBanner
import persona.core.designsystem.PersonaFace
import persona.core.designsystem.PersonaState
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import java.io.File
import java.io.FileOutputStream
import kotlin.math.max
import kotlin.math.min
import kotlin.math.roundToInt

/** Resolved assistant identity drawn in the leading slot of the screenshot brand banner (#9578, #10175). */
@Immutable
internal data class ScreenshotAssistantIdentity(
    val displayName: String,
    /** Non-null only when a multi-assistant hub's active manager is not the default assistant. */
    val nonDefaultManager: HubManager? = null,
)

/** Rendered branded screenshot file ready for one-tap Share or Save. */
@Immutable
internal data class BrandedScreenshotFile(
    val file: File,
    val widthPx: Int,
    val heightPx: Int,
)

/**
 * Composes a single branded chat screenshot PNG with [PersonaBrandLockupBanner] at the top
 * (#9578, #10175), reusing #9470's [ExportRenderBlock] building blocks without modifying
 * `#9470`'s exported picture signature (`ExportBrandFooter`).
 */
internal object ChatScreenshotBannerRenderer {
    const val OUTPUT_DIR = "shared/screenshot-banner"
    const val MAX_SCREENSHOT_MESSAGES = 6
    const val MAX_THUMBNAIL_SIDE_PX = 240

    fun outputFolder(context: Context): File = File(context.cacheDir, OUTPUT_DIR)

    /**
     * Composes the captured banner PNG and message block PNGs into a single phone-width PNG file
     * under `cache/shared/screenshot-banner/`, recycling every intermediate bitmap promptly.
     */
    suspend fun writeBrandedScreenshot(
        bannerPng: ByteArray,
        blocks: List<CapturedExportBlock>,
        widthPx: Int,
        scale: Int,
        colors: ExportCanvasColors,
        folder: File,
        maxHeightPxOverride: Int? = null,
    ): BrandedScreenshotFile = withContext(Dispatchers.Default) {
        ensureActive()
        val cardInsetPx = (Tokens.Space.Standard.m.value * scale).roundToInt()
        val marginPx = (Tokens.Space.Standard.l.value * scale).roundToInt()
        val topPadPx = (Tokens.Space.Standard.l.value * scale).roundToInt()
        val bottomPadPx = (Tokens.Space.Standard.l.value * scale).roundToInt()
        val bannerGapPx = (Tokens.Space.Standard.l.value * scale).roundToInt()
        val cornerRadiusPx = Tokens.Radius.Standard.panel.value * scale
        val borderWidthPx = max(1f, scale * 0.5f)
        val maxTotalPx = maxHeightPxOverride ?: ExportPages.maxPageHeightPx(widthPx)

        val runFolder = File(folder, "run-${System.nanoTime()}")
        withContext(Dispatchers.IO) {
            folder.mkdirs()
            runFolder.mkdirs()
        }

        var bannerBitmap: Bitmap? = null
        var pageBitmap: Bitmap? = null
        try {
            bannerBitmap = BitmapFactory.decodeByteArray(bannerPng, 0, bannerPng.size)
            val bannerHeightPx = bannerBitmap?.height ?: 0
            val fixedChromePx = 2 * cardInsetPx + topPadPx + bannerHeightPx + bannerGapPx + bottomPadPx
            val availableBodyPx = max(1, maxTotalPx - fixedChromePx)

            // Fit as many blocks as fit cleanly inside the bounded bitmap ceiling.
            var bodyHeightPx = 0
            val included = ArrayList<Pair<CapturedExportBlock, Int>>(blocks.size)
            for ((index, block) in blocks.withIndex()) {
                val gap = if (index == 0) 0 else block.gapBeforePx
                val remaining = availableBodyPx - bodyHeightPx - gap
                if (remaining <= 0) break
                val drawHeight = min(block.heightPx, remaining)
                included += block to drawHeight
                bodyHeightPx += gap + drawHeight
                if (drawHeight < block.heightPx) break
            }

            val cardHeightPx = topPadPx + bannerHeightPx + (if (included.isNotEmpty()) bannerGapPx + bodyHeightPx else 0) + bottomPadPx
            val totalHeightPx = cardHeightPx + 2 * cardInsetPx
            val created = Bitmap.createBitmap(widthPx, totalHeightPx, Bitmap.Config.ARGB_8888)
            pageBitmap = created
            val canvas = Canvas(created)
            canvas.drawColor(colors.backdropArgb)

            val cardRect = RectF(
                cardInsetPx.toFloat(),
                cardInsetPx.toFloat(),
                (widthPx - cardInsetPx).toFloat(),
                (cardInsetPx + cardHeightPx).toFloat(),
            )
            val cardPath = Path().apply {
                addRoundRect(cardRect, cornerRadiusPx, cornerRadiusPx, Path.Direction.CW)
            }
            val cardPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
                color = colors.cardArgb
                style = Paint.Style.FILL
            }
            canvas.drawPath(cardPath, cardPaint)

            canvas.save()
            canvas.clipPath(cardPath)
            var y = cardInsetPx + topPadPx
            if (bannerBitmap != null) {
                canvas.drawBitmap(bannerBitmap, (cardInsetPx + marginPx).toFloat(), y.toFloat(), null)
                y += bannerHeightPx
            }
            if (included.isNotEmpty()) {
                y += bannerGapPx
                for ((index, entry) in included.withIndex()) {
                    ensureActive()
                    val (block, drawHeight) = entry
                    if (index > 0) y += block.gapBeforePx
                    var decoded: Bitmap? = null
                    try {
                        decoded = BitmapFactory.decodeByteArray(block.pngBytes, 0, block.pngBytes.size)
                        if (decoded != null && drawHeight > 0) {
                            val srcH = drawHeight.coerceAtMost(decoded.height)
                            val srcRect = Rect(0, 0, decoded.width, srcH)
                            val dstRect = Rect(
                                cardInsetPx + marginPx,
                                y,
                                cardInsetPx + marginPx + decoded.width,
                                y + srcH,
                            )
                            canvas.drawBitmap(decoded, srcRect, dstRect, null)
                        }
                    } finally {
                        decoded?.let { if (!it.isRecycled) it.recycle() }
                    }
                    y += drawHeight
                }
            }
            canvas.restore()

            val borderPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
                color = colors.borderArgb
                style = Paint.Style.STROKE
                strokeWidth = borderWidthPx
            }
            canvas.drawPath(cardPath, borderPaint)

            val file = File(runFolder, "Persona-screenshot.png")
            withContext(Dispatchers.IO) {
                val tmp = File(runFolder, ".Persona-screenshot.png.tmp")
                FileOutputStream(tmp).use { stream ->
                    check(created.compress(Bitmap.CompressFormat.PNG, 100, stream)) { "PNG compression failed" }
                }
                if (file.exists()) file.delete()
                if (!tmp.renameTo(file)) {
                    tmp.copyTo(file, overwrite = true)
                    tmp.delete()
                }
                ChatExportRenderer.pruneStaleRuns(folder = folder, keep = runFolder)
            }
            BrandedScreenshotFile(file = file, widthPx = widthPx, heightPx = totalHeightPx)
        } finally {
            bannerBitmap?.let { if (!it.isRecycled) it.recycle() }
            pageBitmap?.let { if (!it.isRecycled) it.recycle() }
        }
    }

    /** Decodes a small preview thumbnail from [file] for the floating Share/Save bar. */
    suspend fun decodeThumbnail(file: File, maxSidePx: Int = MAX_THUMBNAIL_SIDE_PX): Bitmap? = withContext(Dispatchers.IO) {
        if (!file.exists()) return@withContext null
        val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
        BitmapFactory.decodeFile(file.absolutePath, bounds)
        if (bounds.outWidth <= 0 || bounds.outHeight <= 0) return@withContext null
        val longest = max(bounds.outWidth, bounds.outHeight)
        var sample = 1
        while (longest / (sample * 2) >= maxSidePx) sample *= 2
        val opts = BitmapFactory.Options().apply {
            inSampleSize = sample
            inPreferredConfig = Bitmap.Config.RGB_565
        }
        BitmapFactory.decodeFile(file.absolutePath, opts)
    }
}

/** Top header rendered into branded chat screenshots: [PersonaBrandLockupBanner] over a subtle divider. */
@Composable
internal fun ScreenshotBannerHeader(
    identity: ScreenshotAssistantIdentity,
    modifier: Modifier = Modifier,
) {
    Column(
        modifier = modifier
            .fillMaxWidth()
            .testTag("chat-screenshot-banner-header"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
    ) {
        PersonaBrandLockupBanner(
            name = identity.displayName,
            avatar = { size -> ScreenshotAssistantAvatar(identity, size) },
        )
        JDivider()
    }
}

@Composable
internal fun ScreenshotAssistantAvatar(identity: ScreenshotAssistantIdentity, size: Dp) {
    val manager = identity.nonDefaultManager
    if (manager != null) {
        JManagerAvatar(manager = manager, isDefault = false, size = size)
    } else {
        PersonaFace(PersonaState.Idle, size = size)
    }
}

/**
 * Complete branded chat screenshot card preview: [ScreenshotBannerHeader] at the top followed by
 * the captured conversation messages in the active [AppStyle] and light/dark theme.
 * Used directly by tests and visual verification screenshots alongside offscreen PNG staging.
 */
@Composable
internal fun BrandedScreenshotCard(
    identity: ScreenshotAssistantIdentity,
    blocks: List<ExportRenderBlock>,
    markdownCache: ChatMarkdownCache,
    dark: Boolean,
    style: AppStyle,
    modifier: Modifier = Modifier,
) {
    CompositionLocalProvider(
        LocalInPicture provides true,
        LocalGlassSource provides null,
        LocalChatRowActions provides null,
        LocalChatMarkdownCache provides markdownCache,
    ) {
        PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
            val palette = PersonaTheme.palette
            val shape = RoundedCornerShape(Tokens.Radius.panel)
            Box(
                modifier = modifier
                    .fillMaxWidth()
                    .background(palette.sunken)
                    .padding(Tokens.Space.m)
                    .testTag("branded-screenshot-card"),
            ) {
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .clip(shape)
                        .background(palette.background)
                        .border(Tokens.Size.hairline, palette.line, shape)
                        .padding(Tokens.Space.l),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.l),
                ) {
                    ScreenshotBannerHeader(identity)
                    blocks.forEach { block ->
                        ExportBlockView(block)
                    }
                }
            }
        }
    }
}

/**
 * Hidden offscreen staging layout (1x1 px, unclipped) that records [ScreenshotBannerHeader] and
 * every [ExportRenderBlock] into bounded [GraphicsLayer]s at exact phone export width & scale.
 */
@Composable
internal fun ScreenshotBannerStage(
    identity: ScreenshotAssistantIdentity,
    blocks: List<ExportRenderBlock>,
    bannerLayer: GraphicsLayer,
    blockLayers: List<GraphicsLayer>,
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
    val columnWidthPx = ((exportWidthDp - 2f * cardInsetDp - 2f * marginDp) * exportScale).roundToInt().coerceAtLeast(1)
    val expectedLayers = blocks.size + 1
    val recorded = remember(identity, blocks, expectedLayers) { HashSet<Int>(expectedLayers) }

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
                modifier = Modifier.testTag("screenshot-banner-stage").clearAndSetSemantics {},
                content = {
                    Box(
                        Modifier.drawWithContent {
                            if (0 !in recorded && size.width >= 1f && size.height >= 1f) {
                                bannerLayer.record { this@drawWithContent.drawContent() }
                                if (recorded.add(0) && recorded.size >= expectedLayers) onAllRecorded()
                            }
                        },
                    ) {
                        ScreenshotBannerHeader(identity)
                    }
                    blocks.forEachIndexed { index, block ->
                        val layer = blockLayers[index]
                        val slot = index + 1
                        Box(
                            Modifier.drawWithContent {
                                if (slot !in recorded && size.width >= 1f && size.height >= 1f) {
                                    layer.record { this@drawWithContent.drawContent() }
                                    if (recorded.add(slot) && recorded.size >= expectedLayers) onAllRecorded()
                                }
                            },
                        ) {
                            ExportBlockView(block)
                        }
                    }
                },
            ) { measurables, _ ->
                val blockConstraints = Constraints(minWidth = columnWidthPx, maxWidth = columnWidthPx)
                val placeables = measurables.map { it.measure(blockConstraints) }
                placeables.forEachIndexed { slot, placeable ->
                    if (slot > 0 && placeable.height <= 0) {
                        emptyBlocks.add(slot - 1)
                        if (recorded.add(slot) && recorded.size >= expectedLayers) onAllRecorded()
                    }
                }
                layout(1, 1) {
                    placeables.forEach { it.place(0, 0) }
                }
            }
        }
    }
}
