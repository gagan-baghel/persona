package persona.module.voice

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.graphics.Matrix
import android.graphics.SurfaceTexture
import android.os.PowerManager
import android.provider.Settings
import android.view.Surface
import android.view.TextureView
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.tween
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.viewinterop.AndroidView
import androidx.core.content.ContextCompat
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner
import persona.core.designsystem.JSegment
import persona.core.designsystem.JSegmented
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.stableAlpha

/**
 * Observes page visibility, battery saver mode, and system animator scale, reporting device video
 * eligibility to [onVisibilityChanged] so `avatar_view` toggles in real time (docs/assistant/voice.md §5.13).
 */
@Composable
internal fun VoiceAvatarDeviceObserver(
    onVisibilityChanged: (pageVisible: Boolean, deviceVideoAllowed: Boolean) -> Unit,
) {
    val context = LocalContext.current
    val lifecycle = LocalLifecycleOwner.current.lifecycle
    val reduceMotion = PersonaTheme.reduceMotion
    var pageVisible by remember { mutableStateOf(lifecycle.currentState.isAtLeast(Lifecycle.State.RESUMED)) }
    var powerSave by remember(context) { mutableStateOf(isPowerSaveActive(context)) }
    var animationsOff by remember(context) { mutableStateOf(areSystemAnimationsOff(context)) }

    DisposableEffect(lifecycle) {
        val observer = LifecycleEventObserver { _, event ->
            when (event) {
                Lifecycle.Event.ON_RESUME -> {
                    pageVisible = true
                    powerSave = isPowerSaveActive(context)
                    animationsOff = areSystemAnimationsOff(context)
                }
                Lifecycle.Event.ON_PAUSE, Lifecycle.Event.ON_STOP -> pageVisible = false
                else -> Unit
            }
        }
        lifecycle.addObserver(observer)
        onDispose { lifecycle.removeObserver(observer) }
    }

    DisposableEffect(context) {
        val receiver = object : BroadcastReceiver() {
            override fun onReceive(ctx: Context?, intent: Intent?) {
                powerSave = isPowerSaveActive(context)
            }
        }
        val registered = runCatching {
            ContextCompat.registerReceiver(
                context,
                receiver,
                IntentFilter(PowerManager.ACTION_POWER_SAVE_MODE_CHANGED),
                ContextCompat.RECEIVER_NOT_EXPORTED,
            )
            true
        }.getOrDefault(false)
        onDispose {
            if (registered) {
                val _ = runCatching { context.unregisterReceiver(receiver) }
            }
        }
    }

    val deviceAllowed = !reduceMotion && !powerSave && !animationsOff
    LaunchedEffect(pageVisible, deviceAllowed) {
        onVisibilityChanged(pageVisible, deviceAllowed)
    }
}

private fun isPowerSaveActive(context: Context): Boolean = runCatching {
    context.getSystemService(PowerManager::class.java)?.isPowerSaveMode == true
}.getOrDefault(false)

private fun areSystemAnimationsOff(context: Context): Boolean = runCatching {
    Settings.Global.getFloat(context.contentResolver, Settings.Global.ANIMATOR_DURATION_SCALE, 1f) == 0f
}.getOrDefault(false)

/** TalkBack description for the avatar stage reflecting its current state (live, poster, starting, or off). */
internal fun avatarStageDescription(avatar: VoiceAvatarSnapshot, text: VoiceText): String = when {
    !avatar.mode.showsVideo || avatar.state == VoiceAvatarState.Off -> text.avatarStateOff
    avatar.videoVisible -> text.avatarStateLive
    avatar.poster is VoiceAvatarPosterState.Ready -> text.avatarStatePoster
    avatar.state == VoiceAvatarState.Starting -> text.avatarStateStarting
    else -> text.avatarLabel
}

/**
 * Three-way presentation mode switch aligned with iOS and Web (#30533, #30462):
 * Full screen / Side by side / Voice only. Built solely from design-system [JSegmented].
 */
@Composable
internal fun VoiceAvatarModeSwitch(
    mode: VoiceAvatarMode,
    text: VoiceText,
    onSelect: (VoiceAvatarMode) -> Unit,
    modifier: Modifier = Modifier,
) {
    val modes = VoiceAvatarMode.entries
    val segments = remember(text) { modes.map { JSegment(text.avatarModeName(it)) } }
    val selectedIndex = modes.indexOf(mode).coerceAtLeast(0)
    val scroll = rememberScrollState()
    Box(
        modifier
            .fillMaxWidth()
            .padding(horizontal = Tokens.Space.page, vertical = Tokens.Space.xs)
            .semantics { contentDescription = text.avatarModeLabel },
        contentAlignment = Alignment.Center,
    ) {
        JSegmented(
            options = segments,
            selected = selectedIndex,
            onSelect = { idx -> onSelect(modes[idx]) },
            modifier = Modifier
                .testTag("voice-avatar-mode")
                .horizontalScroll(scroll),
            compact = true,
            revealIn = scroll,
        )
    }
}

/**
 * Renders the voice conversation body when an avatar was negotiated on protocol 2, resolving the
 * active placement through [VoiceAvatarLayout.shownPlace]:
 * - [VoiceAvatarLayout.Place.Cover] (Full screen): avatar stage fits cleanly inside the call area with
 *   a matching edge backdrop and a high-contrast bottom scrim for status and captions.
 * - [VoiceAvatarLayout.Place.Banner] (Side by side, narrow): centred aspect-fit avatar frame above
 *   status and captions (zero jump across portrait, square, and landscape shapes).
 * - [VoiceAvatarLayout.Place.Column] (Side by side, wide): avatar column beside status and captions.
 * - [VoiceAvatarLayout.Place.None] (Voice only, or neither video nor poster available): falls back
 *   to the classic [VoiceOrb] + [VoiceStatus] + captions.
 */
@Composable
internal fun VoiceAvatarConversationBody(
    talk: VoiceState,
    text: VoiceText,
    padding: PaddingValues,
    level: () -> Float,
    onSelectMode: (VoiceAvatarMode) -> Unit,
    onAttachSurface: (Surface?) -> Unit,
    onInterrupt: () -> Unit,
    captions: @Composable (Modifier, PaddingValues) -> Unit,
    livePreviewFrame: ImageBitmap? = null,
) {
    val avatar = talk.avatar
    BoxWithConstraints(
        Modifier
            .fillMaxSize()
            .padding(top = padding.calculateTopPadding()),
    ) {
        val pageWidth = constraints.maxWidth.toFloat()
        val pageHeight = constraints.maxHeight.toFloat()
        val videoPossible = avatar.state != VoiceAvatarState.Off && avatar.deviceVideoAllowed
        val place = VoiceAvatarLayout.shownPlace(
            mode = avatar.mode,
            negotiated = avatar.negotiated,
            videoPossible = videoPossible,
            posterCovers = avatar.poster.covers,
            pageWidth = pageWidth,
            pageHeight = pageHeight,
        )
        Column(Modifier.fillMaxSize()) {
            VoiceAvatarModeSwitch(mode = avatar.mode, text = text, onSelect = onSelectMode)
            when (place) {
                VoiceAvatarLayout.Place.Cover -> AvatarCoverBody(
                    talk = talk,
                    text = text,
                    bottomPadding = padding.calculateBottomPadding(),
                    level = level,
                    onAttachSurface = onAttachSurface,
                    onInterrupt = onInterrupt,
                    captions = captions,
                    livePreviewFrame = livePreviewFrame,
                    modifier = Modifier.weight(1f),
                )
                VoiceAvatarLayout.Place.Banner -> AvatarBannerBody(
                    talk = talk,
                    text = text,
                    bottomPadding = padding.calculateBottomPadding(),
                    level = level,
                    onAttachSurface = onAttachSurface,
                    onInterrupt = onInterrupt,
                    captions = captions,
                    livePreviewFrame = livePreviewFrame,
                    modifier = Modifier.weight(1f),
                )
                VoiceAvatarLayout.Place.Column -> AvatarColumnBody(
                    talk = talk,
                    text = text,
                    bottomPadding = padding.calculateBottomPadding(),
                    level = level,
                    onAttachSurface = onAttachSurface,
                    onInterrupt = onInterrupt,
                    captions = captions,
                    livePreviewFrame = livePreviewFrame,
                    modifier = Modifier.weight(1f),
                )
                VoiceAvatarLayout.Place.None -> Column(Modifier.weight(1f).fillMaxWidth()) {
                    VoiceOrb(
                        orbMode(talk),
                        Modifier.fillMaxWidth().weight(0.44f).padding(vertical = Tokens.Space.l),
                        level = level,
                    )
                    VoiceStatus(statusText(talk, text), error = talk.error)
                    captions(Modifier.fillMaxWidth().weight(0.56f), PaddingValues(bottom = padding.calculateBottomPadding()))
                }
            }
        }
    }
}

@Composable
private fun AvatarCoverBody(
    talk: VoiceState,
    text: VoiceText,
    bottomPadding: Dp,
    level: () -> Float,
    onAttachSurface: (Surface?) -> Unit,
    onInterrupt: () -> Unit,
    captions: @Composable (Modifier, PaddingValues) -> Unit,
    livePreviewFrame: ImageBitmap?,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    val stageBackdrop = talk.avatar.backdropArgb?.let { Color(it) } ?: palette.surface
    val scrim = Brush.verticalGradient(
        0.0f to palette.background.copy(alpha = 0f),
        0.14f to palette.background.copy(alpha = 0.90f),
        0.36f to palette.background.copy(alpha = 0.96f),
        1.0f to palette.background,
    )
    Box(
        modifier
            .fillMaxSize()
            .background(stageBackdrop),
    ) {
        VoiceAvatarFrame(
            talk = talk,
            text = text,
            level = level,
            onAttachSurface = onAttachSurface,
            onInterrupt = onInterrupt,
            livePreviewFrame = livePreviewFrame,
            rounded = false,
            modifier = Modifier
                .fillMaxSize()
                .padding(bottom = bottomPadding),
        )
        Column(
            Modifier
                .align(Alignment.BottomCenter)
                .fillMaxWidth()
                .background(scrim)
                .padding(top = Tokens.Space.xl, bottom = bottomPadding),
        ) {
            VoiceStatus(statusText(talk, text), error = talk.error)
            Spacer(Modifier.height(Tokens.Space.xs))
            captions(
                Modifier
                    .fillMaxWidth()
                    .height(Tokens.Size.box150),
                PaddingValues(bottom = Tokens.Space.xs),
            )
        }
    }
}

@Composable
private fun AvatarBannerBody(
    talk: VoiceState,
    text: VoiceText,
    bottomPadding: Dp,
    level: () -> Float,
    onAttachSurface: (Surface?) -> Unit,
    onInterrupt: () -> Unit,
    captions: @Composable (Modifier, PaddingValues) -> Unit,
    livePreviewFrame: ImageBitmap?,
    modifier: Modifier = Modifier,
) {
    Column(
        modifier.fillMaxSize(),
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        VoiceAvatarFrame(
            talk = talk,
            text = text,
            level = level,
            onAttachSurface = onAttachSurface,
            onInterrupt = onInterrupt,
            livePreviewFrame = livePreviewFrame,
            rounded = true,
            modifier = Modifier
                .fillMaxWidth()
                .weight(VoiceAvatarLayout.BANNER_SHARE)
                .padding(horizontal = Tokens.Space.page, vertical = Tokens.Space.xs),
        )
        Spacer(Modifier.height(Tokens.Space.xs))
        VoiceStatus(statusText(talk, text), error = talk.error)
        captions(
            Modifier
                .fillMaxWidth()
                .weight(1f - VoiceAvatarLayout.BANNER_SHARE),
            PaddingValues(bottom = bottomPadding),
        )
    }
}

@Composable
private fun AvatarColumnBody(
    talk: VoiceState,
    text: VoiceText,
    bottomPadding: Dp,
    level: () -> Float,
    onAttachSurface: (Surface?) -> Unit,
    onInterrupt: () -> Unit,
    captions: @Composable (Modifier, PaddingValues) -> Unit,
    livePreviewFrame: ImageBitmap?,
    modifier: Modifier = Modifier,
) {
    Row(
        modifier
            .fillMaxSize()
            .padding(horizontal = Tokens.Space.page, vertical = Tokens.Space.s),
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.m),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        VoiceAvatarFrame(
            talk = talk,
            text = text,
            level = level,
            onAttachSurface = onAttachSurface,
            onInterrupt = onInterrupt,
            livePreviewFrame = livePreviewFrame,
            rounded = true,
            modifier = Modifier
                .weight(VoiceAvatarLayout.COLUMN_MAX_SHARE)
                .fillMaxHeight()
                .padding(bottom = bottomPadding),
        )
        Column(
            Modifier
                .weight(1f - VoiceAvatarLayout.COLUMN_MAX_SHARE)
                .fillMaxHeight(),
        ) {
            VoiceStatus(statusText(talk, text), error = talk.error)
            captions(Modifier.fillMaxWidth().weight(1f), PaddingValues(bottom = bottomPadding))
        }
    }
}

/**
 * Single aspect-fit centred box computed via [VoiceAvatarLayout.fit] inside its available space,
 * holding the poster, live H.264 video surface, and VoiceOrb fallback in the exact same frame so
 * portrait (e.g. 448×768), square (512×512), and landscape avatars never stretch or jump on the first frame.
 */
@Composable
internal fun VoiceAvatarFrame(
    talk: VoiceState,
    text: VoiceText,
    level: () -> Float,
    onAttachSurface: (Surface?) -> Unit,
    onInterrupt: () -> Unit,
    rounded: Boolean,
    modifier: Modifier = Modifier,
    livePreviewFrame: ImageBitmap? = null,
) {
    val avatar = talk.avatar
    val palette = PersonaTheme.palette
    val density = LocalDensity.current
    val shape = if (rounded) RoundedCornerShape(Tokens.Radius.card) else RoundedCornerShape(Tokens.Space.flush)
    val backdropColor = avatar.backdropArgb?.let { Color(it) } ?: palette.surface
    val stageDescription = avatarStageDescription(avatar, text)
    val videoAlpha by animateFloatAsState(
        targetValue = if (avatar.videoVisible) 1f else 0f,
        animationSpec = tween(PersonaTheme.motion.standard),
        label = "avatar-video-alpha",
    )
    val poster = avatar.poster
    val canTapInterrupt = talk.phase == VoiceState.Phase.Live && talk.speaking
    val interactive = if (canTapInterrupt) {
        Modifier.clickable(role = Role.Button, onClick = onInterrupt)
    } else {
        Modifier
    }

    BoxWithConstraints(modifier, contentAlignment = Alignment.Center) {
        val fitted = VoiceAvatarLayout.fit(
            areaWidth = constraints.maxWidth.toFloat(),
            areaHeight = constraints.maxHeight.toFloat(),
            aspect = avatar.aspect,
        )
        val boxModifier = with(density) {
            Modifier.size(fitted.width.toDp(), fitted.height.toDp())
        }
        Box(
            boxModifier
                .testTag("voice-avatar-stage")
                .clip(shape)
                .background(backdropColor)
                .then(interactive)
                .semantics(mergeDescendants = true) { contentDescription = stageDescription },
            contentAlignment = Alignment.Center,
        ) {
            when (poster) {
                is VoiceAvatarPosterState.Ready -> Image(
                    bitmap = poster.image.bitmap,
                    contentDescription = null,
                    contentScale = ContentScale.Fit,
                    alignment = Alignment.Center,
                    modifier = Modifier
                        .testTag("voice-avatar-poster")
                        .fillMaxSize(),
                )
                VoiceAvatarPosterState.Loading -> {
                    // Plain backdrop while the named poster loads (avoids flashing VoiceOrb; voice.md §5.13).
                    Box(Modifier.fillMaxSize())
                }
                VoiceAvatarPosterState.None, VoiceAvatarPosterState.Failed -> {
                    if (!avatar.videoVisible) {
                        VoiceOrb(orbMode(talk), Modifier.fillMaxSize(), level = level)
                    }
                }
            }

            if (livePreviewFrame != null && avatar.videoVisible) {
                Image(
                    bitmap = livePreviewFrame,
                    contentDescription = null,
                    contentScale = ContentScale.Fit,
                    alignment = Alignment.Center,
                    modifier = Modifier
                        .testTag("voice-avatar-video")
                        .fillMaxSize()
                        .stableAlpha(videoAlpha),
                )
            } else if (avatar.videoWanted) {
                AvatarVideoTextureView(
                    videoSize = avatar.decodedSize ?: avatar.announcedSize,
                    onAttachSurface = onAttachSurface,
                    modifier = Modifier
                        .testTag("voice-avatar-video")
                        .fillMaxSize()
                        .stableAlpha(videoAlpha),
                )
            }
        }
    }
}

/**
 * Hardware-accelerated [TextureView] hosting the decoded H.264 [Surface], applying an aspect-fit
 * centred transform matrix whenever view or video frame dimensions change. Uses [rememberUpdatedState]
 * so `SurfaceTextureListener` callbacks always observe the latest `videoSize` and `onAttachSurface`.
 */
@Composable
private fun AvatarVideoTextureView(
    videoSize: VoiceAvatarVideoSize?,
    onAttachSurface: (Surface?) -> Unit,
    modifier: Modifier = Modifier,
) {
    val currentVideoSize by rememberUpdatedState(videoSize)
    val currentOnAttachSurface by rememberUpdatedState(onAttachSurface)
    var activeSurface by remember { mutableStateOf<Surface?>(null) }
    DisposableEffect(Unit) {
        onDispose {
            currentOnAttachSurface(null)
            activeSurface?.release()
            activeSurface = null
        }
    }
    AndroidView(
        modifier = modifier,
        factory = { context ->
            TextureView(context).apply {
                isOpaque = false
                surfaceTextureListener = object : TextureView.SurfaceTextureListener {
                    override fun onSurfaceTextureAvailable(st: SurfaceTexture, width: Int, height: Int) {
                        applyAspectFitTransform(this@apply, width, height, currentVideoSize)
                        val created = Surface(st)
                        activeSurface?.release()
                        activeSurface = created
                        currentOnAttachSurface(created)
                    }

                    override fun onSurfaceTextureSizeChanged(st: SurfaceTexture, width: Int, height: Int) {
                        applyAspectFitTransform(this@apply, width, height, currentVideoSize)
                    }

                    override fun onSurfaceTextureDestroyed(st: SurfaceTexture): Boolean {
                        currentOnAttachSurface(null)
                        activeSurface?.release()
                        activeSurface = null
                        return true
                    }

                    override fun onSurfaceTextureUpdated(st: SurfaceTexture) = Unit
                }
            }
        },
        update = { view ->
            if (view.width > 0 && view.height > 0) {
                applyAspectFitTransform(view, view.width, view.height, currentVideoSize)
            }
        },
    )
}

/** Computes a centred aspect-fit transform matrix for [TextureView] so portrait and square video never distort. */
internal fun applyAspectFitTransform(view: TextureView, viewWidth: Int, viewHeight: Int, videoSize: VoiceAvatarVideoSize?) {
    if (viewWidth <= 0 || viewHeight <= 0) return
    val srcW = (videoSize?.width ?: viewWidth).toFloat()
    val srcH = (videoSize?.height ?: viewHeight).toFloat()
    if (srcW <= 0f || srcH <= 0f) return
    val fitted = VoiceAvatarLayout.fit(viewWidth.toFloat(), viewHeight.toFloat(), srcW / srcH)
    val sx = fitted.width / viewWidth.toFloat()
    val sy = fitted.height / viewHeight.toFloat()
    val matrix = Matrix().apply {
        setScale(sx, sy, viewWidth / 2f, viewHeight / 2f)
    }
    view.setTransform(matrix)
}
