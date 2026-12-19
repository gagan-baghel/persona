package persona.spacepro.ui

import android.annotation.SuppressLint
import android.graphics.Color as AndroidColor
import android.os.Handler
import android.os.Looper
import android.webkit.JavascriptInterface
import android.webkit.WebView
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.defaultMinSize
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.key.KeyEventType
import androidx.compose.ui.input.key.onPreviewKeyEvent
import androidx.compose.ui.input.key.type
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import com.pico.spatial.ui.design.Button
import com.pico.spatial.ui.design.ButtonDefaults
import com.pico.spatial.ui.design.PicoTheme
import com.pico.spatial.ui.design.Text
import com.pico.spatial.ui.design.TextField
import com.pico.spatial.ui.design.TitleBar
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.withContext
import persona.spacepro.R
import persona.spacepro.remote.HubScreenPage
import persona.spacepro.remote.ScreenKeysyms
import persona.spacepro.remote.ScreenPageEvent
import persona.spacepro.remote.ScreenPageEvents
import persona.spacepro.remote.ScreenPageScripts
import persona.spacepro.remote.ScreenPhase
import persona.spacepro.state.RemoteScreenShortcutAction
import persona.spacepro.state.RemoteScreenTarget
import persona.spacepro.state.SpatialAppController
import persona.spacepro.state.SpatialKeyboardShortcuts
import persona.spacepro.state.WorkspaceMode
import persona.spacepro.state.toRemoteScreenWindowSlice

/** Pure clamped zoom policy for comfortable 1.75 m spatial Remote Screen inspection. */
object RemoteScreenZoom {
    const val MIN = 1.0f
    const val MAX = 2.0f
    const val STEP = 0.25f

    fun clamp(value: Float): Float = if (value.isFinite()) value.coerceIn(MIN, MAX) else MIN
    fun zoomIn(current: Float): Float = clamp(current + STEP)
    fun zoomOut(current: Float): Float = clamp(current - STEP)
}

/**
 * Independent floating spatial Remote Screen / VNC WindowContainer (`persona_remote_screen_window`).
 * Renders live hub-relayed `/screen/<machine>` streams via the shared [PinnedHubTlsGate]
 * or a clearly scoped offline Demo spatial display preview.
 */
@Composable
fun RemoteScreenWindow(
    controller: SpatialAppController,
    boundMachineId: String? = null,
    bundleHubGen: Long? = null,
    bundleFocusEpoch: Long? = null,
    bundleLayoutVersion: Long? = null,
    bundleLaunchToken: Long? = null,
    modifier: Modifier = Modifier,
) {
    val initialSlice = remember(controller, boundMachineId, bundleFocusEpoch) {
        controller.state.value.toRemoteScreenWindowSlice(boundMachineId, bundleFocusEpoch)
    }
    val sliceFlow = remember(controller, boundMachineId, bundleFocusEpoch) {
        controller.state.map { it.toRemoteScreenWindowSlice(boundMachineId, bundleFocusEpoch) }.distinctUntilChanged()
    }
    val slice by sliceFlow.collectAsState(initial = initialSlice)
    val palette = LocalSpatialPalette.current
    val hostContext = LocalContext.current
    // Bind this window to its originating hub generation (from the launch bundle, or the first
    // connected hub after cold start) so hub replacement with an identical machine ID never rebinds it.
    var boundHubGen by remember(controller, boundMachineId, bundleHubGen) {
        mutableStateOf(
            bundleHubGen?.takeIf { it > 0L }
                ?: if (initialSlice.workspaceMode != WorkspaceMode.Unpaired) initialSlice.hubGeneration else null,
        )
    }
    var boundFocusEpoch by remember(controller, boundMachineId, bundleHubGen, bundleFocusEpoch) {
        mutableStateOf(
            bundleFocusEpoch
                ?: if (initialSlice.workspaceMode != WorkspaceMode.Unpaired) initialSlice.remoteScreenFocusEpoch else null,
        )
    }
    if (boundHubGen == null && slice.workspaceMode != WorkspaceMode.Unpaired) {
        boundHubGen = slice.hubGeneration
    } else if (boundHubGen != null &&
        slice.workspaceMode == WorkspaceMode.Demo &&
        boundHubGen != slice.hubGeneration &&
        boundHubGen in slice.demoSessionGens
    ) {
        // Rebind seamlessly across in-place Demo language refreshes without allowing cross-hub rebinding.
        boundHubGen = slice.hubGeneration
    }
    if (boundFocusEpoch == null && slice.workspaceMode != WorkspaceMode.Unpaired) {
        boundFocusEpoch = slice.remoteScreenFocusEpoch
    }
    val hubMismatched = boundHubGen != null &&
        slice.workspaceMode != WorkspaceMode.Unpaired &&
        slice.hubGeneration != boundHubGen
    val focusExcluded = slice.focusExcluded ||
        (boundFocusEpoch != null && boundFocusEpoch!! < slice.remoteScreenFocusEpoch)
    val activeAttachGen = boundHubGen?.takeIf {
        it == slice.hubGeneration && slice.workspaceMode != WorkspaceMode.Unpaired && !focusExcluded
    }
    val stableMachineId = boundMachineId ?: if (hubMismatched || focusExcluded) null else slice.target?.machineId
    var attachedWindowId by remember(stableMachineId, activeAttachGen, boundFocusEpoch, bundleLayoutVersion, bundleLaunchToken, focusExcluded) {
        mutableStateOf<Long?>(null)
    }
    val windowInteractive = DetachedWindowLaunchGate.isInteractive(
        hubMismatched = hubMismatched,
        focusExcluded = focusExcluded,
        bundleLayoutVersion = bundleLayoutVersion,
        hasAttachTarget = stableMachineId != null && activeAttachGen != null,
        attachedWindowId = attachedWindowId,
    )
    val target = if (windowInteractive) slice.target else null
    val sessionScopeKey = boundHubGen to stableMachineId
    var reloadNonce by remember(sessionScopeKey) { mutableIntStateOf(0) }
    var zoom by remember(sessionScopeKey) { mutableFloatStateOf(RemoteScreenZoom.MIN) }
    val page = remember(sessionScopeKey) { ScreenPageHandle() }
    var typing by remember(sessionScopeKey) { mutableStateOf(false) }
    var typed by remember(sessionScopeKey) { mutableStateOf("") }
    val liveTypedEditNonce = remember(sessionScopeKey) { java.util.concurrent.atomic.AtomicInteger(0) }
    var keysNote by remember(sessionScopeKey) { mutableStateOf<ScreenPageScripts.KeysNote?>(null) }
    val currentSessionScopeKey by rememberUpdatedState(sessionScopeKey)

    LaunchedEffect(focusExcluded, stableMachineId, boundFocusEpoch) {
        if (focusExcluded && stableMachineId != null) {
            controller.closeExcludedRemoteScreenWindowIfStale(
                context = hostContext,
                machineId = stableMachineId,
                excludedFocusEpoch = boundFocusEpoch,
            )
        }
    }

    val lastAttachedRef = remember(controller, stableMachineId, bundleLayoutVersion, bundleLaunchToken) {
        mutableStateOf<Pair<Long, Long>?>(null)
    }

    DisposableEffect(controller, stableMachineId, bundleLayoutVersion, bundleLaunchToken) {
        onDispose {
            val last = lastAttachedRef.value
            if (stableMachineId != null && last != null) {
                controller.detachRemoteScreenWindow(
                    machineId = stableMachineId,
                    expectedHubGen = last.first,
                    attachmentId = last.second,
                    finalContainerDispose = true,
                )
            } else if (stableMachineId != null && bundleLaunchToken != null) {
                controller.retireUnattachedRemoteScreenLaunch(
                    machineId = stableMachineId,
                    launchToken = bundleLaunchToken,
                )
            }
        }
    }

    DisposableEffect(stableMachineId, activeAttachGen, boundFocusEpoch, bundleLayoutVersion, bundleLaunchToken, focusExcluded) {
        val attachedId = if (stableMachineId != null && activeAttachGen != null && !focusExcluded) {
            controller.attachRemoteScreenWindow(
                machineId = stableMachineId,
                expectedHubGen = activeAttachGen,
                launchFocusEpoch = boundFocusEpoch,
                launchLayoutVersion = bundleLayoutVersion,
                launchToken = bundleLaunchToken,
            )
        } else {
            null
        }
        attachedWindowId = attachedId
        if (attachedId != null && activeAttachGen != null) {
            lastAttachedRef.value = activeAttachGen to attachedId
        }
        if (attachedId == null && stableMachineId != null && activeAttachGen != null && bundleLayoutVersion != null && !focusExcluded) {
            controller.closeRevokedRemoteScreenWindowIfStale(hostContext, stableMachineId)
        }
        onDispose {
            attachedWindowId = null
            if (stableMachineId != null && activeAttachGen != null && attachedId != null) {
                controller.detachRemoteScreenWindow(
                    machineId = stableMachineId,
                    expectedHubGen = activeAttachGen,
                    attachmentId = attachedId,
                )
            }
        }
    }

    LaunchedEffect(stableMachineId, activeAttachGen, boundFocusEpoch, windowInteractive, target == null, attachedWindowId, slice.remoteScreenRouteEpoch) {
        val attId = attachedWindowId
        if (windowInteractive && target == null && stableMachineId != null && activeAttachGen != null && attId != null) {
            controller.resetRemoteScreenPhase(
                machineId = stableMachineId,
                expectedHubGen = activeAttachGen,
                expectedFocusEpoch = boundFocusEpoch,
                attachmentId = attId,
                expectedRouteEpoch = slice.remoteScreenRouteEpoch,
            )
        }
    }

    // Track this individual window's own live WebView phase so an overlapping Live sibling never hides
    // this window's Reconnect button or falsely enables keyboard controls on a failed/closed stream.
    val activeRouteEpoch = slice.remoteScreenRouteEpoch
    val currentRouteEpoch by rememberUpdatedState(activeRouteEpoch)
    val currentReloadNonce by rememberUpdatedState(reloadNonce)
    val currentAttachedWindowId by rememberUpdatedState(attachedWindowId)
    var localPhase by remember(
        sessionScopeKey,
        attachedWindowId,
        target?.hubUrl,
        target?.bearerToken,
        target?.hubFingerprint,
        activeRouteEpoch,
        reloadNonce,
    ) {
        mutableStateOf(ScreenPhase.Unknown)
    }
    val effectiveTarget = if (target != null && !target.demoMode) target.copy(phase = localPhase) else target
    val screenPhase = effectiveTarget?.phase
    LaunchedEffect(sessionScopeKey, screenPhase) {
        if (screenPhase != null) keysNote = ScreenPageScripts.keysNoteAfterPhase(keysNote, screenPhase)
    }

    val canType = effectiveTarget != null && !effectiveTarget.demoMode && !effectiveTarget.viewOnly
    val keysReachPage = effectiveTarget != null && !effectiveTarget.demoMode && !effectiveTarget.viewOnly && effectiveTarget.phase.takesKeys
    val sendTyped: () -> Unit = {
        val text = typed
        val capturedScope = sessionScopeKey
        val capturedNonce = liveTypedEditNonce.get()
        if (text.isNotEmpty() && keysReachPage) {
            page.evaluate(ScreenPageScripts.sendKeys(ScreenKeysyms.ofText(text, enter = true))) { result ->
                if (currentSessionScopeKey != capturedScope) return@evaluate
                val outcome = ScreenPageScripts.keysResult(result)
                keysNote = ScreenPageScripts.keysNote(outcome, typedText = true)
                if (outcome == ScreenPageScripts.KeysResult.Sent &&
                    liveTypedEditNonce.get() == capturedNonce &&
                    typed == text
                ) {
                    typed = ""
                }
            }
        }
    }
    val pressChord: (Int) -> Unit = { keysym ->
        val capturedScope = sessionScopeKey
        if (keysReachPage) {
            val modifiers = if (ScreenKeysyms.isStandaloneKey(keysym)) {
                IntArray(0)
            } else {
                intArrayOf(ScreenKeysyms.shortcutModifier(effectiveTarget.os))
            }
            page.evaluate(ScreenPageScripts.pressKey(keysym, modifiers)) { result ->
                if (currentSessionScopeKey != capturedScope) return@evaluate
                keysNote = ScreenPageScripts.keysNote(ScreenPageScripts.keysResult(result), typedText = false)
            }
        }
    }

    Column(
        modifier = modifier
            .fillMaxSize()
            .adaptiveGlassSurface(fill = palette.windowGlass, rim = palette.rimLight, radius = SpatialTokens.WindowRadius)
            .onPreviewKeyEvent { event ->
                if (event.type != KeyEventType.KeyDown) return@onPreviewKeyEvent false
                val native = event.nativeKeyEvent
                val action = SpatialKeyboardShortcuts.resolveRemoteScreen(
                    keyCode = native.keyCode,
                    metaPressed = native.isMetaPressed,
                    ctrlPressed = native.isCtrlPressed,
                    altPressed = native.isAltPressed,
                    typingBarOpen = typing,
                ) ?: return@onPreviewKeyEvent false
                when (action) {
                    RemoteScreenShortcutAction.ZoomIn -> zoom = RemoteScreenZoom.zoomIn(zoom)
                    RemoteScreenShortcutAction.ZoomOut -> zoom = RemoteScreenZoom.zoomOut(zoom)
                    RemoteScreenShortcutAction.ZoomReset -> zoom = RemoteScreenZoom.MIN
                    RemoteScreenShortcutAction.Reload -> {
                        keysNote = null
                        localPhase = ScreenPhase.Unknown
                        val attId = attachedWindowId
                        if (windowInteractive && effectiveTarget != null && activeAttachGen != null && attId != null) {
                            controller.resetRemoteScreenPhase(
                                machineId = effectiveTarget.machineId,
                                expectedHubGen = activeAttachGen,
                                expectedFocusEpoch = boundFocusEpoch,
                                attachmentId = attId,
                                expectedRouteEpoch = activeRouteEpoch,
                            )
                        }
                        reloadNonce++
                    }
                    RemoteScreenShortcutAction.DismissTopLayer -> typing = false
                }
                true
            },
        verticalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin),
    ) {
        TitleBar(
            title = {
                Text(
                    text = if (target != null) {
                        stringResource(R.string.spacepro_remote_screen_title, target.machineName)
                    } else {
                        stringResource(R.string.spacepro_open_remote_screen)
                    },
                    style = spatialTitleStyle(),
                    maxLines = 1,
                )
            },
            trailingActions = {
                if (effectiveTarget != null) {
                    Row(
                        horizontalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        val phaseWords = if (effectiveTarget.demoMode) null else phaseWordsRes(effectiveTarget.phase)
                        if (phaseWords != null) {
                            Text(
                                text = stringResource(phaseWords),
                                style = spatialMetaStyle(),
                                color = PicoTheme.colorScheme.labelSecondary,
                                maxLines = 1,
                            )
                        }
                        val secondaryColors = ButtonDefaults.buttonColors(
                            containerColor = palette.controlFill,
                            contentColor = palette.primaryInk,
                        )
                        if (!effectiveTarget.demoMode) {
                            Button(
                                onClick = { zoom = RemoteScreenZoom.zoomOut(zoom) },
                                enabled = zoom > RemoteScreenZoom.MIN,
                                size = ButtonDefaults.Regular,
                                modifier = Modifier.spatialCompactHitTarget(),
                                colors = secondaryColors,
                            ) { Text(text = "−", style = spatialBodyStyle(), maxLines = 1) }
                            Button(
                                onClick = { zoom = RemoteScreenZoom.MIN },
                                enabled = zoom != RemoteScreenZoom.MIN,
                                size = ButtonDefaults.Regular,
                                modifier = Modifier.spatialCompactHitTarget(),
                                colors = secondaryColors,
                            ) { Text(text = "${(zoom * 100).toInt()}%", style = spatialMetaStyle(), maxLines = 1) }
                            Button(
                                onClick = { zoom = RemoteScreenZoom.zoomIn(zoom) },
                                enabled = zoom < RemoteScreenZoom.MAX,
                                size = ButtonDefaults.Regular,
                                modifier = Modifier.spatialCompactHitTarget(),
                                colors = secondaryColors,
                            ) { Text(text = "+", style = spatialBodyStyle(), maxLines = 1) }
                        }
                        Button(
                            onClick = {
                                activeAttachGen?.let { gen ->
                                    controller.focusComputerAgents(effectiveTarget.machineId, expectedHubGen = gen)
                                }
                            },
                            size = ButtonDefaults.Regular,
                            modifier = Modifier.spatialCompactHitTarget(),
                            colors = secondaryColors,
                            leadingIcon = { SpatialLeadingIcon(R.drawable.ic_spacepro_agents) },
                        ) {
                            Text(text = stringResource(R.string.spacepro_remote_screen_sessions), style = spatialMetaStyle(), maxLines = 1)
                        }
                        if (canType) {
                            Button(
                                onClick = {
                                    typing = !typing
                                    if (!typing) page.refocus()
                                },
                                size = ButtonDefaults.Regular,
                                modifier = Modifier.spatialHitTarget(),
                                leadingIcon = { SpatialLeadingIcon(R.drawable.ic_spacepro_keyboard) },
                            ) {
                                Text(text = stringResource(R.string.spacepro_remote_screen_type), style = spatialBodyStyle(), maxLines = 1)
                            }
                        }
                        Button(
                            onClick = {
                                activeAttachGen?.let { gen ->
                                    controller.toggleRemoteScreenViewOnly(effectiveTarget.machineId, expectedHubGen = gen)
                                }
                            },
                            size = ButtonDefaults.Regular,
                            modifier = Modifier.spatialHitTarget(),
                            colors = ButtonDefaults.buttonColors(
                                containerColor = if (effectiveTarget.viewOnly) PicoTheme.colorScheme.fillSecondary else PicoTheme.colorScheme.fillPrimary,
                                contentColor = if (effectiveTarget.viewOnly) PicoTheme.colorScheme.labelPrimary else PicoTheme.colorScheme.labelPrimaryLight,
                            ),
                        ) {
                            Text(
                                text = stringResource(
                                    if (effectiveTarget.viewOnly) R.string.spacepro_remote_screen_view_only
                                    else R.string.spacepro_remote_screen_control,
                                ),
                                style = spatialBodyStyle(),
                                maxLines = 1,
                            )
                        }
                        if (!effectiveTarget.demoMode && effectiveTarget.phase.offersReconnect) {
                            Button(
                                onClick = {
                                    keysNote = null
                                    localPhase = ScreenPhase.Unknown
                                    val attId = attachedWindowId
                                    if (windowInteractive && activeAttachGen != null && attId != null) {
                                        controller.setRemoteScreenPhase(
                                            machineId = effectiveTarget.machineId,
                                            phase = ScreenPhase.Unknown,
                                            expectedHubGen = activeAttachGen,
                                            expectedFocusEpoch = boundFocusEpoch,
                                            attachmentId = attId,
                                            expectedRouteEpoch = activeRouteEpoch,
                                        )
                                    }
                                    reloadNonce++
                                },
                                size = ButtonDefaults.Regular,
                                modifier = Modifier.spatialHitTarget(),
                                leadingIcon = { SpatialLeadingIcon(R.drawable.ic_spacepro_refresh) },
                            ) {
                                Text(text = stringResource(R.string.spacepro_remote_screen_reconnect), style = spatialBodyStyle(), maxLines = 1)
                            }
                        }
                    }
                }
            },
        )

        if (effectiveTarget == null) {
            Box(modifier = Modifier.weight(1f).fillMaxWidth().padding(32.dp), contentAlignment = Alignment.Center) {
                Text(
                    text = stringResource(
                        when {
                            hubMismatched -> R.string.spacepro_remote_screen_empty
                            slice.boundMachineOffline -> R.string.spacepro_remote_screen_offline_machine
                            boundMachineId == null || !slice.hasCredentials -> R.string.spacepro_remote_screen_empty
                            slice.machinesEmpty -> R.string.spacepro_remote_screen_waiting_machine
                            else -> R.string.spacepro_remote_screen_unknown_machine
                        },
                    ),
                    style = spatialBodyStyle(),
                    color = PicoTheme.colorScheme.labelSecondary,
                )
            }
            return
        }

        RemoteScreenErgonomicsStrip(
            target = effectiveTarget,
            zoom = zoom,
            onSelectZoom = { zoom = it },
            modifier = Modifier.padding(horizontal = SpatialTokens.WindowContentInset),
        )

        if (canType && typing) {
            RemoteScreenTypeBar(
                typed = typed,
                keysNote = keysNote,
                keysReachPage = keysReachPage,
                onTypedChange = {
                    typed = it
                    liveTypedEditNonce.incrementAndGet()
                },
                onSend = sendTyped,
                onChord = pressChord,
                usesCtrl = ScreenKeysyms.shortcutModifier(effectiveTarget.os) == ScreenKeysyms.CONTROL_L,
                modifier = Modifier.fillMaxWidth().padding(horizontal = SpatialTokens.WindowContentInset),
            )
        }

        Box(
            modifier = Modifier
                .weight(1f)
                .fillMaxWidth()
                .padding(
                    start = SpatialTokens.WindowContentInset,
                    end = SpatialTokens.WindowContentInset,
                    bottom = SpatialTokens.WindowContentInset,
                )
                .clip(RoundedCornerShape(SpatialTokens.CardRadius)),
        ) {
            val hubUrl = effectiveTarget.hubUrl
            val bearer = effectiveTarget.bearerToken
            if (!effectiveTarget.demoMode && !hubUrl.isNullOrBlank() && !bearer.isNullOrBlank()) {
                // Key the authenticated WebView subtree and bootstrap handoff by activeRouteEpoch so
                // even a rapid A -> B -> A route bounce destroys the prior WebView/bridge and binds
                // a fresh instance to the new route epoch.
                key(activeRouteEpoch) {
                    PinnedHubTlsGate(
                        hubUrl = hubUrl,
                        hubFingerprint = effectiveTarget.hubFingerprint,
                        systemTrusted = effectiveTarget.systemTrusted,
                        reloadNonce = reloadNonce,
                        checkingTextRes = R.string.spacepro_connecting_badge,
                        modifier = Modifier.fillMaxSize(),
                    ) { expectedPin ->
                        // Keep the active authenticated stream identity independent of display-name renames so
                        // authoritative machine renames update the native title without rebuilding the live WebView.
                        val streamUrl = remember(hubUrl, effectiveTarget.machineId, activeRouteEpoch, reloadNonce) {
                            HubScreenPage.url(
                                hubBaseUrl = hubUrl,
                                machineId = effectiveTarget.machineId,
                                machineName = effectiveTarget.machineName,
                                reload = reloadNonce,
                            )
                        }
                        var handoff by remember(hubUrl, bearer, streamUrl, activeRouteEpoch, reloadNonce) {
                            mutableStateOf<WebViewBootstrapHandoff?>(null)
                        }
                        var handoffFailed by remember(hubUrl, bearer, streamUrl, activeRouteEpoch, reloadNonce) {
                            mutableStateOf(false)
                        }
                        LaunchedEffect(hubUrl, bearer, streamUrl, activeRouteEpoch, reloadNonce) {
                            handoff = null
                            handoffFailed = false
                            val session = withContext(Dispatchers.IO) {
                                controller.prepareWebViewSession(
                                    hubUrl = hubUrl,
                                    fallbackToken = bearer,
                                    forceRefresh = reloadNonce > 0,
                                )
                            }
                            val created = session?.let { WebViewBootstrapHandoff.create(hubUrl, streamUrl, it) }
                            if (created == null) {
                                handoffFailed = true
                            } else {
                                handoff = created
                            }
                        }
                        val activeHandoff = handoff
                        when {
                            handoffFailed -> Box(
                                modifier = Modifier
                                    .fillMaxSize()
                                    .readingSurface(fill = palette.canvasSurface)
                                    .padding(24.dp),
                                contentAlignment = Alignment.Center,
                            ) {
                                Text(
                                    text = stringResource(R.string.spacepro_remote_screen_pin_failed),
                                    style = spatialBodyStyle(),
                                    color = palette.dangerAccent,
                                )
                            }
                            activeHandoff == null -> Box(
                                modifier = Modifier
                                    .fillMaxSize()
                                    .readingSurface(fill = palette.canvasSurface)
                                    .padding(24.dp),
                                contentAlignment = Alignment.Center,
                            ) {
                                Text(
                                    text = stringResource(R.string.spacepro_connecting_badge),
                                    style = spatialBodyStyle(),
                                    color = PicoTheme.colorScheme.labelSecondary,
                                )
                            }
                            else -> HubRemoteScreenWebView(
                                allowedHubUrl = hubUrl,
                                bootstrap = activeHandoff,
                                viewOnly = effectiveTarget.viewOnly,
                                phaseTakesKeys = effectiveTarget.phase.takesKeys,
                                hubFingerprint = expectedPin,
                                routeEpoch = activeRouteEpoch,
                                reloadNonce = reloadNonce,
                                page = page,
                                onPhase = { phase ->
                                    val attId = attachedWindowId
                                    if (windowInteractive &&
                                        currentSessionScopeKey == sessionScopeKey &&
                                        currentRouteEpoch == activeRouteEpoch &&
                                        currentReloadNonce == reloadNonce &&
                                        currentAttachedWindowId == attId &&
                                        activeAttachGen != null &&
                                        attId != null
                                    ) {
                                        localPhase = phase
                                        controller.setRemoteScreenPhase(
                                            machineId = effectiveTarget.machineId,
                                            phase = phase,
                                            expectedHubGen = activeAttachGen,
                                            expectedFocusEpoch = boundFocusEpoch,
                                            attachmentId = attId,
                                            expectedRouteEpoch = activeRouteEpoch,
                                        )
                                    }
                                },
                                modifier = Modifier
                                    .fillMaxSize()
                                    .graphicsLayer(scaleX = zoom, scaleY = zoom),
                            )
                        }
                    }
                }
            } else {
                DemoRemoteScreenCanvas(
                    target = effectiveTarget,
                    modifier = Modifier
                        .fillMaxSize()
                        .graphicsLayer(scaleX = zoom, scaleY = zoom),
                )
            }
        }
    }
}

private fun phaseWordsRes(phase: ScreenPhase): Int? = when (phase) {
    ScreenPhase.Checking, ScreenPhase.Connecting -> R.string.spacepro_remote_screen_phase_connecting
    ScreenPhase.SignIn -> R.string.spacepro_remote_screen_phase_signin
    ScreenPhase.Live -> R.string.spacepro_remote_screen_phase_live
    ScreenPhase.Closed -> R.string.spacepro_remote_screen_phase_closed
    ScreenPhase.Blocked -> R.string.spacepro_remote_screen_phase_blocked
    ScreenPhase.Unknown -> null
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun RemoteScreenTypeBar(
    typed: String,
    keysNote: ScreenPageScripts.KeysNote?,
    keysReachPage: Boolean,
    onTypedChange: (String) -> Unit,
    onSend: () -> Unit,
    onChord: (Int) -> Unit,
    usesCtrl: Boolean,
    modifier: Modifier = Modifier,
) {
    val palette = LocalSpatialPalette.current
    Column(modifier = modifier, verticalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin)) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin),
        ) {
            TextField(
                value = typed,
                onValueChange = onTypedChange,
                modifier = Modifier.weight(1f).defaultMinSize(minHeight = SpatialTokens.HitMin),
                placeholder = { Text(text = stringResource(R.string.spacepro_remote_screen_type_hint), style = spatialMetaStyle()) },
                singleLine = true,
                keyboardOptions = KeyboardOptions(imeAction = ImeAction.Send),
                keyboardActions = KeyboardActions(onSend = { onSend() }),
            )
            Button(
                onClick = onSend,
                enabled = typed.isNotEmpty() && keysReachPage,
                size = ButtonDefaults.Regular,
                modifier = Modifier.spatialHitTarget(),
                colors = ButtonDefaults.buttonColors(
                    containerColor = PicoTheme.colorScheme.fillPrimary,
                    contentColor = PicoTheme.colorScheme.labelPrimaryLight,
                ),
                leadingIcon = { SpatialLeadingIcon(R.drawable.ic_spacepro_send) },
            ) {
                Text(text = stringResource(R.string.spacepro_remote_screen_send), style = spatialBodyStyle(), maxLines = 1)
            }
        }
        FlowRow(
            horizontalArrangement = Arrangement.spacedBy(SpatialTokens.GapCozy),
            verticalArrangement = Arrangement.spacedBy(SpatialTokens.GapCozy),
        ) {
            val copyLabel = if (usesCtrl) R.string.spacepro_remote_screen_key_ctrl_c else R.string.spacepro_remote_screen_key_cmd_c
            val pasteLabel = if (usesCtrl) R.string.spacepro_remote_screen_key_ctrl_v else R.string.spacepro_remote_screen_key_cmd_v
            val undoLabel = if (usesCtrl) R.string.spacepro_remote_screen_key_ctrl_z else R.string.spacepro_remote_screen_key_cmd_z
            ChordButton(copyLabel, keysReachPage) { onChord('c'.code) }
            ChordButton(pasteLabel, keysReachPage) { onChord('v'.code) }
            ChordButton(undoLabel, keysReachPage) { onChord('z'.code) }
            ChordButton(R.string.spacepro_key_esc, keysReachPage) { onChord(ScreenKeysyms.ESCAPE) }
            ChordButton(R.string.spacepro_key_tab, keysReachPage) { onChord(ScreenKeysyms.TAB) }
            ChordButton(R.string.spacepro_remote_screen_key_left, keysReachPage) { onChord(ScreenKeysyms.LEFT) }
            ChordButton(R.string.spacepro_remote_screen_key_up, keysReachPage) { onChord(ScreenKeysyms.UP) }
            ChordButton(R.string.spacepro_remote_screen_key_down, keysReachPage) { onChord(ScreenKeysyms.DOWN) }
            ChordButton(R.string.spacepro_remote_screen_key_right, keysReachPage) { onChord(ScreenKeysyms.RIGHT) }
            if (keysNote != null) {
                Text(
                    text = stringResource(
                        when (keysNote) {
                            ScreenPageScripts.KeysNote.HubTooOld -> R.string.spacepro_remote_screen_hub_too_old
                            ScreenPageScripts.KeysNote.TextKept -> R.string.spacepro_remote_screen_type_not_ready
                            ScreenPageScripts.KeysNote.TryAgain -> R.string.spacepro_remote_screen_keys_not_ready
                        },
                    ),
                    style = spatialMetaStyle(),
                    color = palette.cautionText,
                )
            }
        }
    }
}

@Composable
private fun ChordButton(label: Int, enabled: Boolean, onClick: () -> Unit) {
    Button(
        onClick = onClick,
        enabled = enabled,
        size = ButtonDefaults.Regular,
        modifier = Modifier.spatialHitTarget(),
    ) { Text(text = stringResource(label), style = spatialMetaStyle(), maxLines = 1) }
}

private class ScreenPageHandle {
    var webView: WebView? = null
        private set
    private var control: Boolean? = null

    fun attach(view: WebView) {
        webView = view
        control = null
    }

    fun reloaded() {
        control = null
    }

    fun detach(view: WebView) {
        if (webView === view) webView = null
    }

    /** Sends JS `setControl` and updates Android focus only when [on] actually changes (zero per-recomposition JS churn). */
    fun applyControl(view: WebView, on: Boolean, sendJs: Boolean = true) {
        if (control == on) return
        control = on
        if (sendJs) {
            view.evaluateJavascript(ScreenPageScripts.setControl(on), null)
        }
        if (on) {
            view.evaluateJavascript(ScreenPageScripts.focus(), null)
            view.requestFocus()
        } else {
            view.clearFocus()
        }
    }

    fun refocus() {
        val view = webView ?: return
        if (control != true) return
        view.evaluateJavascript(ScreenPageScripts.focus(), null)
        view.requestFocus()
    }

    fun evaluate(script: String, onResult: (String?) -> Unit) {
        webView?.evaluateJavascript(script) { result -> onResult(result) }
    }
}

private class ScreenPageBridge(private val onEvent: (ScreenPageEvent) -> Unit) {
    private val main = Handler(Looper.getMainLooper())

    @JavascriptInterface
    fun postMessage(json: String?) {
        val event = ScreenPageEvents.parse(json) ?: return
        main.post { onEvent(event) }
    }

    companion object {
        const val NAME = "personaScreenAndroid"
    }
}

@SuppressLint("SetJavaScriptEnabled", "JavascriptInterface")
@Composable
private fun HubRemoteScreenWebView(
    allowedHubUrl: String,
    bootstrap: WebViewBootstrapHandoff,
    viewOnly: Boolean,
    phaseTakesKeys: Boolean,
    hubFingerprint: String?,
    routeEpoch: Long,
    reloadNonce: Int,
    page: ScreenPageHandle,
    onPhase: (ScreenPhase) -> Unit,
    modifier: Modifier = Modifier,
) {
    val loadKey = "${bootstrap.bootstrapUrl}::${bootstrap.targetUrl}::$routeEpoch::$reloadNonce::$allowedHubUrl::${hubFingerprint.orEmpty()}"
    val currentOnPhase by rememberUpdatedState(onPhase)
    val currentViewOnly by rememberUpdatedState(viewOnly)
    val currentPhaseTakesKeys by rememberUpdatedState(phaseTakesKeys)
    LaunchedEffect(loadKey) { currentOnPhase(ScreenPhase.Unknown) }
    Box(modifier = modifier.clip(RoundedCornerShape(SpatialTokens.CardRadius))) {
        AndroidView(
            modifier = Modifier.fillMaxSize(),
            factory = { context ->
                val cornerRadiusPx = SpatialTokens.CardRadius.value * context.resources.displayMetrics.density
                SpatialVisibleWebView(context).apply {
                    setBackgroundColor(AndroidColor.parseColor("#090D16"))
                    applyRoundedOutline(cornerRadiusPx)
                    isFocusable = true
                    isFocusableInTouchMode = true
                    settings.javaScriptEnabled = true
                    settings.domStorageEnabled = true
                    settings.mediaPlaybackRequiresUserGesture = false
                    settings.setSupportZoom(false)
                    val view = this
                    addJavascriptInterface(
                        ScreenPageBridge { event ->
                            when (event) {
                                is ScreenPageEvent.Phase -> {
                                    if (page.webView === view) {
                                        val interactive = !currentViewOnly && event.kind.takesKeys
                                        view.evaluateJavascript(ScreenPageScripts.setControl(interactive), null)
                                        if (interactive) view.evaluateJavascript(ScreenPageScripts.focus(), null)
                                        currentOnPhase(event.kind)
                                    }
                                }
                                ScreenPageEvent.CredentialsWanted -> if (page.webView === view) {
                                    view.evaluateJavascript(ScreenPageScripts.signInWithForm(), null)
                                }
                                ScreenPageEvent.Unlock, ScreenPageEvent.Forget, is ScreenPageEvent.CredentialsWorked -> Unit
                            }
                        },
                        ScreenPageBridge.NAME,
                    )
                    webViewClient = createPinnedHubWebViewClient(
                        allowedHubUrl = allowedHubUrl,
                        hubFingerprint = hubFingerprint,
                        bootstrap = bootstrap,
                        onPageFinishedCallback = { v, _ ->
                            val interactive = !currentViewOnly && currentPhaseTakesKeys
                            v.evaluateJavascript(ScreenPageScripts.setControl(interactive), null)
                            if (interactive) v.evaluateJavascript(ScreenPageScripts.focus(), null)
                        },
                    )
                    page.attach(this)
                    tag = loadKey
                    loadUrl(bootstrap.bootstrapUrl)
                    onResume()
                    resumeTimers()
                }
            },
            update = { webView ->
                val reloading = webView.tag != loadKey
                if (reloading) {
                    webView.webViewClient = createPinnedHubWebViewClient(
                        allowedHubUrl = allowedHubUrl,
                        hubFingerprint = hubFingerprint,
                        bootstrap = bootstrap,
                        onPageFinishedCallback = { v, _ ->
                            val interactive = !currentViewOnly && currentPhaseTakesKeys
                            v.evaluateJavascript(ScreenPageScripts.setControl(interactive), null)
                            if (interactive) v.evaluateJavascript(ScreenPageScripts.focus(), null)
                        },
                    )
                    webView.tag = loadKey
                    page.reloaded()
                    webView.loadUrl(bootstrap.bootstrapUrl)
                }
                page.applyControl(webView, on = !viewOnly && phaseTakesKeys, sendJs = !reloading)
            },
            onRelease = { webView ->
                page.detach(webView)
                webView.onPause()
                webView.removeJavascriptInterface(ScreenPageBridge.NAME)
                webView.stopLoading()
                webView.loadUrl("about:blank")
                webView.destroy()
            },
        )
    }
}

@Composable
private fun DemoRemoteScreenCanvas(
    target: RemoteScreenTarget,
    modifier: Modifier = Modifier,
) {
    val palette = LocalSpatialPalette.current
    Column(
        modifier = modifier
            .fillMaxSize()
            .readingSurface(fill = palette.terminalSurface, radius = SpatialTokens.WindowRadius)
            .padding(SpatialTokens.CardInset),
        verticalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin),
    ) {
        Column(
            modifier = Modifier
                .weight(1f)
                .fillMaxWidth()
                .readingSurface(fill = palette.canvasSurface)
                .padding(20.dp),
            verticalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin),
        ) {
            Text(
                text = target.machineName,
                style = spatialSubtitleStyle(),
                color = palette.terminalPrompt,
            )
            Text(
                text = stringResource(R.string.spacepro_remote_screen_demo_note),
                style = spatialBodyStyle(),
                color = palette.terminalText,
            )
            Text(
                text = stringResource(
                    if (target.viewOnly) R.string.spacepro_remote_screen_view_only
                    else R.string.spacepro_remote_screen_control,
                ),
                style = spatialMetaStyle(),
                color = palette.needsYouText,
            )
        }
    }
}
