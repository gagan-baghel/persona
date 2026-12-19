package persona.core.designsystem

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.background
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxScope
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.Stable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.unit.Dp

/**
 * Windowed UI drawn inside the current window instead of a platform window: [JDialog], [JSheet] (and [JActionSheet]),
 * [JFullScreen] and [JDatePickerDialog]. A surface that has no activity token cannot open a platform `Dialog`: the
 * Digital Assistant overlay runs in a `VoiceInteractionSession` window, where `Dialog.show` throws
 * `BadTokenException` and the session closes (a card's confirmation or choice did that). Such a surface provides
 * [LocalInWindowLayers] and draws [InWindowLayerHost] above its content; everywhere else it is null and those
 * components open platform windows as before.
 */
@Stable
class InWindowLayers {
    internal val layers = mutableStateListOf<InWindowLayer>()

    /** Whether a layer is open (a dialog or sheet is showing). */
    val open: Boolean get() = layers.isNotEmpty()
}

internal class InWindowLayer(content: @Composable () -> Unit) {
    var content by mutableStateOf(content)
}

val LocalInWindowLayers = staticCompositionLocalOf<InWindowLayers?> { null }

/** Draws the open layers of [layers] above what precedes it in a full-window Box, the last opened on top. */
@Composable
fun InWindowLayerHost(layers: InWindowLayers) {
    layers.layers.forEach { layer -> key(layer) { layer.content() } }
}

/**
 * Shows [content] as a layer of the nearest [InWindowLayers] for as long as the caller stays in the composition, and
 * says whether it did: false where there is none (the caller opens its platform window).
 */
@Composable
internal fun inWindowLayer(content: @Composable () -> Unit): Boolean {
    val host = LocalInWindowLayers.current ?: return false
    val layer = remember(host) { InWindowLayer(content) }
    SideEffect { layer.content = content }
    DisposableEffect(host, layer) {
        host.layers += layer
        onDispose { host.layers -= layer }
    }
    return true
}

/**
 * A layer's scrim over the whole window: a tap on it or system back is [onScrimTap] (dismiss, or ask about it), as the
 * platform Dialog and ModalBottomSheet do; the [content] on top keeps its own taps. [maxHeight] is the window's height,
 * for content that must fit it.
 */
@Composable
internal fun InWindowScrim(
    onScrimTap: () -> Unit,
    alignment: Alignment,
    tag: String,
    content: @Composable BoxScope.(maxHeight: Dp) -> Unit,
) {
    val palette = PersonaTheme.palette
    InWindowBack(onScrimTap)
    BoxWithConstraints(
        Modifier
            .fillMaxSize()
            .background(palette.scrim)
            .pointerInput(onScrimTap) { detectTapGestures { onScrimTap() } }
            .testTag(tag),
        contentAlignment = alignment,
    ) {
        val height = maxHeight
        Box { content(height) }
    }
}

/**
 * Keeps taps on a layer's surface from reaching the scrim under it (which would dismiss the layer), without making the
 * surface itself a button for accessibility.
 */
internal fun Modifier.layerSurface(): Modifier = this.pointerInput(Unit) { detectTapGestures { } }

/**
 * System back closes the topmost open layer, not the surface under it: without this the back press reaches the window's
 * own handler (the assistant overlay ends its session and loses the unsent draft). A later layer registers later and so
 * takes back first.
 */
@Composable
internal fun InWindowBack(onBack: () -> Unit) {
    BackHandler(onBack = onBack)
}
