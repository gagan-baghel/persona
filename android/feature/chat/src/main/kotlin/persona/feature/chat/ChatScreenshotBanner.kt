package persona.feature.chat

import android.app.Activity
import android.content.Context
import android.content.ContextWrapper
import android.content.res.Resources
import android.graphics.Bitmap
import android.os.Build
import android.os.SystemClock
import androidx.annotation.RequiresApi
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.compositionLocalOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.graphics.rememberGraphicsLayer
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextOverflow
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import kotlinx.coroutines.yield
import persona.core.chatlist.ChatListState
import persona.core.contracts.Item
import persona.core.contracts.Machine
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ChatRepository
import persona.core.contracts.api.CurrentAssistant
import persona.core.contracts.api.ManagerRoster
import persona.core.designsystem.FeedbackNotice
import persona.core.designsystem.FeedbackStyle
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JCard
import persona.core.designsystem.JIcon
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JSpinner
import persona.core.designsystem.JToastHost
import persona.core.designsystem.LocalAppStyleStore
import persona.core.designsystem.LocalManagerRoster
import persona.core.designsystem.LocalPersonaName
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.assistantDisplayName
import persona.core.designsystem.currentAssistant
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.isScreenshotBannerSupported
import persona.core.designsystem.rememberToastState
import persona.core.domain.lines.ChatLine
import persona.feature.chat.media.MediaShare
import java.io.File
import kotlin.math.roundToInt

/**
 * Abstraction over Android 14+ (`API 34+`) `Activity.ScreenCaptureCallback` (#9578).
 * Inject a fake via [LocalScreenCaptureObserver] in tests to deterministically drive capture events.
 */
internal interface ScreenCaptureObserver {
    fun register(onCapture: () -> Unit): AutoCloseable
}

/** Optional test override for chat screenshot detection. */
internal val LocalScreenCaptureObserver = compositionLocalOf<ScreenCaptureObserver?> { null }

/**
 * Registers/unregisters `Activity.ScreenCaptureCallback` on Android 14+ (API 34+) using the normal
 * install-time permission `DETECT_SCREEN_CAPTURE` (no runtime prompt). Safely degrades to a no-op
 * on Android 13 and earlier.
 */
internal class ActivityScreenCaptureObserver(
    private val activity: Activity,
    private val sdkInt: Int = Build.VERSION.SDK_INT,
) : ScreenCaptureObserver {
    override fun register(onCapture: () -> Unit): AutoCloseable {
        if (!isScreenshotBannerSupported(sdkInt)) return AutoCloseable {}
        return registerApi34(activity, onCapture)
    }

    @RequiresApi(Build.VERSION_CODES.UPSIDE_DOWN_CAKE)
    private fun registerApi34(activity: Activity, onCapture: () -> Unit): AutoCloseable {
        val callback = Activity.ScreenCaptureCallback { onCapture() }
        val registered = try {
            activity.registerScreenCaptureCallback(activity.mainExecutor, callback)
            true
        } catch (_: SecurityException) {
            false
        } catch (_: IllegalStateException) {
            false
        } catch (_: UnsupportedOperationException) {
            false
        }
        if (!registered) return AutoCloseable {}
        return AutoCloseable {
            try {
                activity.unregisterScreenCaptureCallback(callback)
            } catch (_: IllegalStateException) {
                // Activity already finishing or callback already removed.
            } catch (_: IllegalArgumentException) {
                // Callback was not registered.
            }
        }
    }
}

/** Resolves the current assistant's avatar & display name for both Assistant and Agent chats (#9578, #10175). */
internal fun resolveScreenshotAssistantIdentity(
    session: Session?,
    roster: ManagerRoster?,
    choice: CurrentAssistant,
    personaName: String,
): ScreenshotAssistantIdentity {
    val targetId = session?.manager?.takeIf(String::isNotBlank) ?: choice.id
    val displayName = roster.assistantDisplayName(targetId, personaName)
    val nonDefaultManager = if (roster != null && roster.isMulti) {
        roster.manager(targetId)?.takeUnless { it.id == roster.defaultId }
    } else {
        null
    }
    return ScreenshotAssistantIdentity(
        displayName = displayName,
        nonDefaultManager = nonDefaultManager,
    )
}

/**
 * Selects the pickable chat messages currently visible on screen (in original chat order), falling
 * back to the latest [maxMessages] pickable messages when no visible row resolves to a message.
 */
internal fun collectScreenshotTargets(
    visibleKeys: List<Any>,
    linesByKey: Map<Any, ChatLine>,
    timeline: List<Item>,
    textUpdates: Map<String, ChatTextUpdate> = emptyMap(),
    canonicalIds: Map<String, String> = emptyMap(),
    resources: Resources? = null,
    maxMessages: Int = ChatScreenshotBannerRenderer.MAX_SCREENSHOT_MESSAGES,
): List<MessageTarget> {
    val visibleItemIds = LinkedHashSet<String>()
    for (rawKey in visibleKeys) {
        val line = linesByKey[transcriptLineKey(rawKey)] ?: continue
        when (line) {
            is ChatLine.Row -> line.row.item?.item?.id?.let(visibleItemIds::add)
            is ChatLine.UserImages -> line.images.forEach { visibleItemIds.add(it.id) }
            else -> line.seenItem()?.id?.let(visibleItemIds::add)
        }
    }
    val allPickable = PickQuestions.pickableTargets(timeline, textUpdates, canonicalIds, resources)
    if (allPickable.isEmpty()) return emptyList()
    val visibleTargets = if (visibleItemIds.isNotEmpty()) {
        allPickable.filter { it.id in visibleItemIds }
    } else {
        emptyList()
    }
    val chosen = visibleTargets.ifEmpty { allPickable }
    return if (chosen.size > maxMessages) chosen.takeLast(maxMessages) else chosen
}

private class ScreenshotColorHolder(var value: ExportCanvasColors? = null)

private data class CaptureRequest(
    val runId: Int,
    val sessionKey: SessionKey,
)

private data class ScreenshotStageJob(
    val runId: Int,
    val sessionKey: SessionKey,
    val identity: ScreenshotAssistantIdentity,
    val blocks: List<ExportRenderBlock>,
    val markdownCache: ChatMarkdownCache,
    val widthDp: Float,
    val scale: Int,
)

private sealed interface ScreenshotOverlayState {
    data object Hidden : ScreenshotOverlayState
    data object Preparing : ScreenshotOverlayState
    data class Ready(val output: BrandedScreenshotFile, val thumbnail: ImageBitmap?) : ScreenshotOverlayState
}

private fun recycleStagePhotos(blocks: List<ExportRenderBlock>) {
    blocks.forEach { block ->
        if (block is ExportRenderBlock.UserBubble) {
            block.photos.forEach { if (!it.isRecycled) it.recycle() }
        }
    }
}

private const val CAPTURE_DEBOUNCE_MS = 600L
private const val OVERLAY_AUTO_DISMISS_MS = 12_000L

/**
 * Observes system screenshots while the user is actively viewing an Assistant or Agent chat and
 * the Settings › Appearance toggle is enabled (#9578, #10175). When triggered, synthesizes a
 * branded copy with [PersonaBrandLockupBanner] at the top off the main thread and surfaces a
 * lightweight, dismissible Share / Save bar that never alters the user's original system screenshot.
 */
@Composable
internal fun ChatScreenshotBannerHost(
    key: SessionKey,
    session: Session?,
    machine: Machine?,
    renderStyle: ChatRenderStyle,
    repository: ChatRepository,
    chatListState: ChatListState,
    lines: List<ChatLine>,
    timeline: List<Item>,
    textUpdates: Map<String, ChatTextUpdate>,
    canonicalIds: Map<String, String>,
    blocked: Boolean,
    onShareFiles: ((List<File>) -> Boolean)? = null,
    onSaveBytes: (suspend (ByteArray) -> Boolean)? = null,
) {
    val context = LocalContext.current
    val resources = LocalResources.current
    val density = LocalDensity.current
    val config = LocalConfiguration.current
    val dark = PersonaTheme.darkTheme
    val style = PersonaTheme.style
    val scope = rememberCoroutineScope()
    val toast = rememberToastState()

    val styleStore = LocalAppStyleStore.current
    val enabled = styleStore?.screenshotBannerEnabled?.collectAsState()?.value == true
    val roster = LocalManagerRoster.current
    val assistantChoice = currentAssistant()
    val personaName = LocalPersonaName.current
    val photoReader = LocalChatRowActions.current?.photos

    val injectedObserver = LocalScreenCaptureObserver.current
    val observer = remember(context, injectedObserver) {
        injectedObserver ?: context.findActivity()?.let(::ActivityScreenCaptureObserver)
    }

    val lifecycleOwner = LocalLifecycleOwner.current
    var lifecycleStarted by remember(lifecycleOwner) {
        mutableStateOf(lifecycleOwner.lifecycle.currentState.isAtLeast(Lifecycle.State.STARTED))
    }
    DisposableEffect(lifecycleOwner) {
        val lifecycleObserver = LifecycleEventObserver { _, event ->
            when (event) {
                Lifecycle.Event.ON_START -> lifecycleStarted = true
                Lifecycle.Event.ON_STOP -> lifecycleStarted = false
                else -> Unit
            }
        }
        lifecycleOwner.lifecycle.addObserver(lifecycleObserver)
        onDispose { lifecycleOwner.lifecycle.removeObserver(lifecycleObserver) }
    }

    var pendingCapture by remember { mutableStateOf<CaptureRequest?>(null) }
    val nextRunId = remember { intArrayOf(0) }
    var stageJob by remember { mutableStateOf<ScreenshotStageJob?>(null) }
    var stageLaidOutRun by remember { mutableIntStateOf(0) }
    var overlayState by remember { mutableStateOf<ScreenshotOverlayState>(ScreenshotOverlayState.Hidden) }
    var actionBusy by remember { mutableStateOf(false) }
    var saveJob by remember { mutableStateOf<Job?>(null) }
    val resolvedColorsRef = remember { ScreenshotColorHolder() }
    val lastCaptureAt = remember { longArrayOf(0L) }

    fun dismissOverlay() {
        // Clearing pendingCapture immediately cancels any in-flight synthesis LaunchedEffect so a
        // dismissed Preparing state or a previous session's job can never resurface.
        // Thumbnail is a Compose ImageBitmap reclaimed by GC/NativeAllocationRegistry once Compose drops
        // its frame reference; never synchronously recycle a Bitmap still referenced by RenderThread.
        pendingCapture = null
        overlayState = ScreenshotOverlayState.Hidden
        stageJob = null
    }

    DisposableEffect(Unit) {
        onDispose {
            saveJob?.cancel()
            saveJob = null
            dismissOverlay()
        }
    }

    LaunchedEffect(key) {
        saveJob?.cancel()
        saveJob = null
        actionBusy = false
        lastCaptureAt[0] = 0L
        dismissOverlay()
    }

    LaunchedEffect(enabled, blocked) {
        if (!enabled || blocked) dismissOverlay()
    }

    val currentKey by rememberUpdatedState(key)
    val shouldObserve = enabled && !blocked && lifecycleStarted
    val triggerCapture by rememberUpdatedState(newValue = {
        val now = SystemClock.elapsedRealtime()
        if (lastCaptureAt[0] == 0L || now - lastCaptureAt[0] >= CAPTURE_DEBOUNCE_MS) {
            lastCaptureAt[0] = now
            nextRunId[0] += 1
            pendingCapture = CaptureRequest(runId = nextRunId[0], sessionKey = currentKey)
        }
    })

    DisposableEffect(observer, shouldObserve) {
        if (observer == null || !shouldObserve) {
            onDispose { }
        } else {
            val registration = observer.register { triggerCapture() }
            onDispose { registration.close() }
        }
    }

    val exportWidthDp = ExportPages.exportWidthDp(config.screenWidthDp.toFloat())
    val exportScale = ExportPages.exportScale(density.density)
    val columnWidthPx = ((exportWidthDp - 2f * Tokens.Space.Standard.m.value - 2f * Tokens.Space.Standard.l.value) * exportScale)
        .roundToInt()
        .coerceAtLeast(1)

    LaunchedEffect(pendingCapture, key, enabled, blocked) {
        val request = pendingCapture ?: return@LaunchedEffect
        if (request.sessionKey != key || !enabled || blocked) return@LaunchedEffect
        val runId = request.runId
        overlayState = ScreenshotOverlayState.Preparing
        stageJob = null
        var loadedPhotos: Map<String, List<Bitmap>> = emptyMap()
        try {
            val visibleKeys = chatListState.list.layoutInfo.visibleItemsInfo.map { it.key }
            val linesByKey = lines.associateBy { it.contentKey as Any }
            val targets = collectScreenshotTargets(
                visibleKeys = visibleKeys,
                linesByKey = linesByKey,
                timeline = timeline,
                textUpdates = textUpdates,
                canonicalIds = canonicalIds,
                resources = resources,
            )
            if (targets.isEmpty()) {
                if (pendingCapture?.runId == runId) pendingCapture = null
                overlayState = ScreenshotOverlayState.Hidden
                return@LaunchedEffect
            }
            val messages = resolveExportMessages(
                targets = targets,
                key = key,
                session = session,
                machine = machine,
                style = renderStyle,
                repository = repository,
                resources = resources,
                personaName = personaName,
            )
            if (messages.isEmpty()) {
                if (pendingCapture?.runId == runId) pendingCapture = null
                overlayState = ScreenshotOverlayState.Hidden
                return@LaunchedEffect
            }
            loadedPhotos = ChatExportRenderer.loadUserPhotos(
                messages = messages,
                columnWidthPx = columnWidthPx,
                photos = photoReader,
            )
            val blocks = ChatExportRenderer.buildBlocks(
                messages = messages,
                title = "",
                subtitle = "",
                showHeading = false,
                photosByMessageId = loadedPhotos,
            )
            if (blocks.isEmpty()) {
                loadedPhotos.values.forEach { list -> list.forEach { if (!it.isRecycled) it.recycle() } }
                if (pendingCapture?.runId == runId) pendingCapture = null
                overlayState = ScreenshotOverlayState.Hidden
                return@LaunchedEffect
            }
            val markdownCache = ChatExportRenderer.prewarmMarkdown(blocks)
            val identity = resolveScreenshotAssistantIdentity(session, roster, assistantChoice, personaName)
            stageLaidOutRun = 0
            stageJob = ScreenshotStageJob(
                runId = runId,
                sessionKey = key,
                identity = identity,
                blocks = blocks,
                markdownCache = markdownCache,
                widthDp = exportWidthDp,
                scale = exportScale,
            )
            if (pendingCapture?.runId == runId) pendingCapture = null
        } catch (cancelled: CancellationException) {
            loadedPhotos.values.forEach { list -> list.forEach { if (!it.isRecycled) it.recycle() } }
            throw cancelled
        } catch (_: Exception) {
            loadedPhotos.values.forEach { list -> list.forEach { if (!it.isRecycled) it.recycle() } }
            if (pendingCapture?.runId == runId) pendingCapture = null
            overlayState = ScreenshotOverlayState.Hidden
            toast.show(FeedbackNotice(resources.getString(R.string.chat_screenshot_banner_render_failed), style = FeedbackStyle.Error))
        }
    }

    // Auto-dismiss once ready and idle so the floating bar never lingers indefinitely.
    LaunchedEffect(overlayState, actionBusy) {
        if (overlayState is ScreenshotOverlayState.Ready && !actionBusy) {
            delay(OVERLAY_AUTO_DISMISS_MS)
            dismissOverlay()
        }
    }

    // Recycle any user-photo bitmaps held by stageJob once the stage unmounts on every exit path
    // (normal completion, exception, cancellation, dismiss, session switch, disabled, or blocked).
    DisposableEffect(stageJob) {
        val ownedStage = stageJob
        onDispose {
            if (ownedStage != null) recycleStagePhotos(ownedStage.blocks)
        }
    }

    val activeStage = stageJob?.takeIf { it.sessionKey == key && enabled && !blocked }
    if (activeStage != null) {
        key(activeStage.runId) {
            val bannerLayer = rememberGraphicsLayer()
            val blockLayers = List(activeStage.blocks.size) { rememberGraphicsLayer() }
            val emptyBlocks = remember(activeStage.runId) { HashSet<Int>() }
            ScreenshotBannerStage(
                identity = activeStage.identity,
                blocks = activeStage.blocks,
                bannerLayer = bannerLayer,
                blockLayers = blockLayers,
                exportWidthDp = activeStage.widthDp,
                exportScale = activeStage.scale,
                dark = dark,
                style = style,
                markdownCache = activeStage.markdownCache,
                emptyBlocks = emptyBlocks,
                onColorsResolved = { resolvedColorsRef.value = it },
                onAllRecorded = {
                    if (stageLaidOutRun != activeStage.runId) stageLaidOutRun = activeStage.runId
                },
            )
            LaunchedEffect(activeStage.runId, stageLaidOutRun, key, enabled, blocked) {
                if (stageLaidOutRun != activeStage.runId || !enabled || blocked) return@LaunchedEffect
                yield()
                try {
                    val colors = resolvedColorsRef.value ?: error("Screenshot palette unresolved")
                    val stageWidthPx = (activeStage.widthDp * activeStage.scale).roundToInt().coerceAtLeast(1)
                    val bannerBmp = withContext(Dispatchers.Main) {
                        bannerLayer.toImageBitmap().asAndroidBitmap()
                    }
                    val (bannerPng, _) = ChatExportRenderer.encodeFooterPng(bannerBmp)
                    val roomPx = ExportPages.maxPageHeightPx(stageWidthPx)
                    val captured = ArrayList<CapturedExportBlock>(activeStage.blocks.size)
                    for (index in activeStage.blocks.indices) {
                        if (index in emptyBlocks) continue
                        val block = activeStage.blocks[index]
                        val bmp = withContext(Dispatchers.Main) {
                            blockLayers[index].toImageBitmap().asAndroidBitmap()
                        }
                        val gapPx = (block.gapBeforeDp * activeStage.scale).roundToInt()
                        captured += ChatExportRenderer.captureToPng(bmp, gapPx, roomPx)
                    }
                    val folder = ChatScreenshotBannerRenderer.outputFolder(context)
                    val output = ChatScreenshotBannerRenderer.writeBrandedScreenshot(
                        bannerPng = bannerPng,
                        blocks = captured,
                        widthPx = stageWidthPx,
                        scale = activeStage.scale,
                        colors = colors,
                        folder = folder,
                    )
                    val thumbnail = ChatScreenshotBannerRenderer.decodeThumbnail(output.file)?.asImageBitmap()
                    if (stageJob?.runId == activeStage.runId) stageJob = null
                    overlayState = ScreenshotOverlayState.Ready(output = output, thumbnail = thumbnail)
                } catch (cancelled: CancellationException) {
                    if (stageJob?.runId == activeStage.runId) stageJob = null
                    throw cancelled
                } catch (_: Exception) {
                    if (stageJob?.runId == activeStage.runId) stageJob = null
                    overlayState = ScreenshotOverlayState.Hidden
                    toast.show(FeedbackNotice(resources.getString(R.string.chat_screenshot_banner_render_failed), style = FeedbackStyle.Error))
                }
            }
        }
    }

    val state = overlayState
    if (state != ScreenshotOverlayState.Hidden || toast.current != null) {
        Box(
            modifier = Modifier
                .fillMaxSize()
                .statusBarsPadding()
                .padding(horizontal = Tokens.Space.page, vertical = Tokens.Space.s),
        ) {
            Column(
                modifier = Modifier.align(Alignment.TopCenter),
                horizontalAlignment = Alignment.CenterHorizontally,
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                if (state != ScreenshotOverlayState.Hidden) {
                    ScreenshotBannerOverlay(
                        state = state,
                        busy = actionBusy,
                        onShare = { output ->
                            if (actionBusy) return@ScreenshotBannerOverlay
                            val shared = onShareFiles?.invoke(listOf(output.file))
                                ?: MediaShare.shareImageFiles(context, listOf(output.file))
                            if (!shared) {
                                toast.show(FeedbackNotice(resources.getString(R.string.chat_screenshot_banner_share_failed), style = FeedbackStyle.Error))
                            }
                        },
                        onSave = { output ->
                            if (actionBusy) return@ScreenshotBannerOverlay
                            actionBusy = true
                            saveJob?.cancel()
                            saveJob = scope.launch {
                                try {
                                    val bytes = withContext(Dispatchers.IO) { output.file.readBytes() }
                                    val saved = onSaveBytes?.invoke(bytes) ?: MediaShare.saveImage(context, bytes)
                                    toast.show(
                                        if (saved) FeedbackNotice(resources.getString(R.string.chat_screenshot_banner_saved), style = FeedbackStyle.Success)
                                        else FeedbackNotice(resources.getString(R.string.chat_screenshot_banner_save_failed), style = FeedbackStyle.Error),
                                    )
                                } catch (cancelled: CancellationException) {
                                    throw cancelled
                                } catch (_: Exception) {
                                    toast.show(FeedbackNotice(resources.getString(R.string.chat_screenshot_banner_save_failed), style = FeedbackStyle.Error))
                                } finally {
                                    actionBusy = false
                                }
                            }
                        },
                        onDismiss = ::dismissOverlay,
                    )
                }
                JToastHost(toast)
            }
        }
    }
}

/**
 * Lightweight, dismissible floating Share / Save bar shown at the top of the chat after a system
 * screenshot is detected (clear of Android's bottom-left system screenshot preview and composer).
 */
@Composable
private fun ScreenshotBannerOverlay(
    state: ScreenshotOverlayState,
    busy: Boolean,
    onShare: (BrandedScreenshotFile) -> Unit,
    onSave: (BrandedScreenshotFile) -> Unit,
    onDismiss: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    val thumbShape = RoundedCornerShape(Tokens.Radius.control)

    JCard(
        modifier = modifier
            .fillMaxWidth()
            .widthIn(max = Tokens.Size.readable)
            .testTag("chat-screenshot-banner-overlay"),
        padding = Tokens.Space.m,
    ) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.m),
        ) {
            Box(
                modifier = Modifier
                    .size(Tokens.Size.box64)
                    .clip(thumbShape)
                    .background(palette.surfaceStrong)
                    .border(Tokens.Size.hairline, palette.line, thumbShape),
                contentAlignment = Alignment.Center,
            ) {
                when (state) {
                    ScreenshotOverlayState.Preparing -> JSpinner(Modifier.size(Tokens.Size.iconXS))
                    is ScreenshotOverlayState.Ready -> {
                        val thumb = state.thumbnail
                        if (thumb != null) {
                            Image(
                                bitmap = thumb,
                                contentDescription = stringResource(R.string.chat_screenshot_banner_preview_desc),
                                alignment = Alignment.TopCenter,
                                contentScale = ContentScale.Crop,
                                modifier = Modifier.fillMaxSize(),
                            )
                        } else {
                            JIcon(
                                icon = PersonaIcons.photo,
                                contentDescription = null,
                                size = Tokens.Size.iconXS,
                                tint = palette.ink2,
                            )
                        }
                    }
                    ScreenshotOverlayState.Hidden -> Unit
                }
            }

            Column(
                modifier = Modifier.weight(1f),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                Text(
                    text = stringResource(
                        if (state is ScreenshotOverlayState.Ready) R.string.chat_screenshot_banner_ready
                        else R.string.chat_screenshot_banner_preparing,
                    ),
                    style = type.callout,
                    color = palette.ink,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                if (state is ScreenshotOverlayState.Ready) {
                    Row(
                        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        JButton(
                            text = stringResource(R.string.chat_screenshot_banner_share),
                            onClick = { onShare(state.output) },
                            modifier = Modifier.testTag("chat-screenshot-banner-share"),
                            kind = JButtonKind.Primary,
                            size = JButtonSize.Small,
                            icon = PersonaIcons.share,
                            enabled = !busy,
                        )
                        JButton(
                            text = stringResource(R.string.chat_screenshot_banner_save),
                            onClick = { onSave(state.output) },
                            modifier = Modifier.testTag("chat-screenshot-banner-save"),
                            kind = JButtonKind.Secondary,
                            size = JButtonSize.Small,
                            icon = PersonaIcons.down,
                            enabled = !busy,
                        )
                    }
                }
            }

            JIconButton(
                icon = PersonaIcons.close,
                contentDescription = stringResource(R.string.chat_screenshot_banner_close),
                onClick = onDismiss,
                modifier = Modifier.testTag("chat-screenshot-banner-dismiss"),
                raised = false,
            )
        }
    }
}

private tailrec fun Context.findActivity(): Activity? = when (this) {
    is Activity -> this
    is ContextWrapper -> baseContext.findActivity()
    else -> null
}
