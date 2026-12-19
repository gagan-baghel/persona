package persona.spacepro.ui

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import com.pico.spatial.ui.design.Button
import com.pico.spatial.ui.design.ButtonDefaults
import com.pico.spatial.ui.design.Icon
import com.pico.spatial.ui.design.PicoTheme
import com.pico.spatial.ui.design.Text
import com.pico.spatial.ui.foundation.hover.spatialHoverEffect
import persona.core.contracts.Session
import persona.core.contracts.api.StarredSnapshot
import persona.spacepro.R
import persona.spacepro.state.SpatialStarredMessagesState
import persona.spacepro.state.TranscriptRow

/** Action callbacks for Wave 13 Native Starred Messages across Assistant and Agent transcripts. */
class StarredMessageActions(
    val onToggleStar: (session: Session, row: TranscriptRow.MessageRow, speakerFallback: String) -> Unit,
    val onUnstarSnapshot: (StarredSnapshot) -> Unit,
    val onRefreshList: (clearMutationError: Boolean) -> Unit,
    val onRetryError: () -> Unit = { onRefreshList(true) },
    val onOpenSnapshot: (StarredSnapshot) -> Unit,
)

/**
 * Compact, single-layer Cloud Crystal Star/Unstar chip rendered in the footer of eligible chat message cards.
 * Uses `spatialCompactHitTarget()` (>= 56 dp): centered circular star button when unstarred, and a calm
 * amber-tinted capsule pill with label when starred.
 */
@Composable
internal fun SpatialMessageStarChip(
    starred: Boolean,
    pending: Boolean,
    canWrite: Boolean,
    onToggle: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = LocalSpatialPalette.current
    val confirmHaptic = rememberSpatialConfirmHaptic()
    val playSound = rememberSpatialAudioFeedback()
    val starColor = if (starred) palette.cautionText else PicoTheme.colorScheme.labelTertiary
    val containerColor = if (starred) palette.cautionContainer else Color.Transparent
    val borderColor = if (starred) palette.cautionText.copy(alpha = 0.28f) else palette.subtleBorder
    val chipShape = if (starred) RoundedCornerShape(SpatialTokens.PillRadius) else CircleShape
    val desc = stringResource(if (starred) R.string.spacepro_starred_unstar_desc else R.string.spacepro_starred_star_desc)
    val stateDesc = stringResource(if (starred) R.string.spacepro_starred_badge else R.string.spacepro_starred_not_saved)
    val toggleExpanded: () -> Unit = {
        confirmHaptic()
        playSound(if (starred) SpatialSoundCue.Off else SpatialSoundCue.On)
        onToggle()
    }
    Row(
        modifier = modifier
            .spatialCompactHitTarget()
            .clip(chipShape)
            .background(containerColor)
            .border(1.dp, borderColor, chipShape)
            .spatialControlFocus(SpatialTokens.PillRadius)
            .then(if (palette.isDark) Modifier else Modifier.spatialHoverEffect())
            .clickable(enabled = canWrite && !pending, role = Role.Button, onClick = toggleExpanded)
            .semantics {
                contentDescription = desc
                stateDescription = stateDesc
            }
            .padding(horizontal = if (starred) 14.dp else 0.dp, vertical = 6.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(6.dp, Alignment.CenterHorizontally),
    ) {
        Icon(
            painter = painterResource(if (starred) R.drawable.ic_lucide_star_filled else R.drawable.ic_lucide_star),
            contentDescription = null,
            tint = starColor,
            modifier = Modifier.size(18.dp),
        )
        if (starred) {
            Text(
                text = stringResource(R.string.spacepro_starred_badge),
                style = spatialMetaStyle().copy(fontWeight = FontWeight.Medium),
                color = palette.cautionText,
                maxLines = 1,
            )
        }
    }
}

/**
 * Calm collapsible Starred Messages recall bar mounted at the top of Assistant and Agent conversations
 * when the paired Persona server supports starred messages and at least one message is starred (or an
 * error is present). Drawer height adapts to [maxDrawerHeight] so transcript and composer stay usable
 * even at the 560 dp minimum detached window height with pending approvals.
 */
@Composable
internal fun SpatialStarredRecallStrip(
    starredState: SpatialStarredMessagesState,
    actions: StarredMessageActions,
    maxDrawerHeight: Dp = 220.dp,
    modifier: Modifier = Modifier,
) {
    val palette = LocalSpatialPalette.current
    val reduceMotion = LocalSpatialReduceMotion.current
    val confirmHaptic = rememberSpatialConfirmHaptic()
    val playSound = rememberSpatialAudioFeedback()
    val visibleCount = maxOf(starredState.count, starredState.snapshots.size)
    val activeError = starredState.displayError
    val showStrip = starredState.supported && (visibleCount > 0 || starredState.loadingList || !activeError.isNullOrBlank())
    if (!showStrip) return

    var drawerOpen by remember { mutableStateOf(false) }
    var expandedSnapshotKey by remember { mutableStateOf<String?>(null) }
    val expandedLabel = stringResource(R.string.spacepro_state_expanded)
    val collapsedLabel = stringResource(R.string.spacepro_state_collapsed)

    LaunchedEffect(drawerOpen) {
        if (drawerOpen) {
            actions.onRefreshList(false)
        }
    }

    Column(
        modifier = modifier.fillMaxWidth(),
        verticalArrangement = Arrangement.spacedBy(SpatialTokens.GapCozy),
    ) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.SpaceBetween,
        ) {
            val toggleExpanded: () -> Unit = {
                confirmHaptic()
                drawerOpen = !drawerOpen
            }
            Button(
                onClick = toggleExpanded,
                size = ButtonDefaults.Regular,
                modifier = Modifier
                    .spatialCompactHitTarget()
                    .semantics { stateDescription = if (drawerOpen) expandedLabel else collapsedLabel },
                colors = ButtonDefaults.buttonColors(
                    containerColor = if (drawerOpen) palette.accent else palette.controlFill,
                    contentColor = if (drawerOpen) Color.White else palette.primaryInk,
                ),
            ) {
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Icon(
                        painter = painterResource(R.drawable.ic_lucide_star_filled),
                        contentDescription = null,
                        tint = if (drawerOpen) Color.White else palette.cautionText,
                        modifier = Modifier.size(16.dp),
                    )
                    Text(
                        text = stringResource(R.string.spacepro_starred_pill_count, visibleCount),
                        style = spatialMetaStyle(),
                        maxLines = 1,
                    )
                }
            }
        }

        AnimatedVisibility(
            visible = drawerOpen,
            enter = SpatialMotion.revealEnter(reduceMotion),
            exit = SpatialMotion.revealExit(reduceMotion),
        ) {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .heightIn(max = maxDrawerHeight)
                    .clip(RoundedCornerShape(SpatialTokens.CardRadius))
                    .background(palette.readingInset)
                    .border(1.dp, palette.subtleBorder, RoundedCornerShape(SpatialTokens.CardRadius))
                    .padding(horizontal = 16.dp, vertical = 12.dp),
                verticalArrangement = Arrangement.spacedBy(SpatialTokens.GapCozy),
            ) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin),
                ) {
                    Text(
                        text = stringResource(R.string.spacepro_starred_title),
                        style = spatialMetaStyle().copy(fontWeight = FontWeight.SemiBold),
                        color = PicoTheme.colorScheme.labelPrimary,
                        modifier = Modifier.weight(1f),
                        maxLines = 1,
                    )
                    val close: () -> Unit = { drawerOpen = false }
                    Button(
                        onClick = close,
                        size = ButtonDefaults.Regular,
                        modifier = Modifier.spatialCompactHitTarget(),
                        colors = ButtonDefaults.buttonColors(
                            containerColor = palette.controlFill,
                            contentColor = palette.primaryInk,
                        ),
                    ) {
                        Text(stringResource(R.string.spacepro_close), style = spatialMetaStyle(), maxLines = 1)
                    }
                }

                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .weight(1f, fill = false)
                        .verticalScroll(rememberScrollState()),
                    verticalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin),
                ) {
                    if (!activeError.isNullOrBlank()) {
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin),
                        ) {
                            Text(
                                text = localizedNotice(activeError),
                                style = spatialMetaStyle(),
                                color = palette.dangerAccent,
                                modifier = Modifier.weight(1f),
                            )
                            val retry: () -> Unit = {
                                if (!starredState.mutationError.isNullOrBlank()) {
                                    actions.onRetryError()
                                } else {
                                    actions.onRefreshList(true)
                                }
                            }
                            Button(
                                onClick = retry,
                                size = ButtonDefaults.Regular,
                                modifier = Modifier.spatialCompactHitTarget(),
                                colors = ButtonDefaults.buttonColors(
                                    containerColor = palette.controlFill,
                                    contentColor = palette.primaryInk,
                                ),
                            ) {
                                Text(stringResource(R.string.spacepro_retry), style = spatialMetaStyle(), maxLines = 1)
                            }
                        }
                    }

                    if (starredState.loadingList && starredState.snapshots.isEmpty()) {
                        Text(
                            text = stringResource(R.string.spacepro_starred_loading),
                            style = spatialMetaStyle(),
                            color = PicoTheme.colorScheme.labelSecondary,
                        )
                    } else if (starredState.snapshots.isEmpty()) {
                        Text(
                            text = stringResource(R.string.spacepro_starred_empty),
                            style = spatialMetaStyle(),
                            color = PicoTheme.colorScheme.labelSecondary,
                        )
                    } else {
                        starredState.snapshots.forEach { snapshot ->
                            val snapKey = snapshot.id ?: "${snapshot.machineId}:${snapshot.sessionId}:${snapshot.itemId}"
                            val isExpanded = expandedSnapshotKey == snapKey
                            val expandable = snapshot.text.length > 110 || '\n' in snapshot.text
                            val pending = starredState.isPending(snapshot.source)
                            val confirm: () -> Unit = {
                                confirmHaptic()
                                playSound(SpatialSoundCue.On)
                                drawerOpen = false
                                actions.onOpenSnapshot(snapshot)
                            }
                            Row(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .clip(RoundedCornerShape(SpatialTokens.ControlRadius))
                                    .background(palette.canvasSurface)
                                    .border(1.dp, palette.subtleBorder, RoundedCornerShape(SpatialTokens.ControlRadius))
                                    .padding(horizontal = 12.dp, vertical = 8.dp),
                                verticalAlignment = Alignment.CenterVertically,
                            ) {
                                Column(
                                    modifier = Modifier
                                        .weight(1f)
                                        .spatialCompactHitTarget()
                                        .clip(RoundedCornerShape(SpatialTokens.ControlRadius))
                                        .spatialControlFocus(SpatialTokens.ControlRadius)
                                        .then(if (palette.isDark) Modifier else Modifier.spatialHoverEffect())
                                        .clickable(role = Role.Button, onClick = confirm)
                                        .padding(horizontal = 8.dp, vertical = 6.dp),
                                    verticalArrangement = Arrangement.spacedBy(4.dp),
                                ) {
                                    val header = listOfNotNull(
                                        snapshot.title.takeIf(String::isNotBlank),
                                        snapshot.speaker.takeIf(String::isNotBlank),
                                    ).joinToString(" · ")
                                    if (header.isNotEmpty()) {
                                        Text(
                                            text = header,
                                            style = spatialMetaStyle().copy(fontWeight = FontWeight.SemiBold),
                                            color = PicoTheme.colorScheme.labelPrimary,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis,
                                        )
                                    }
                                    Text(
                                        text = snapshot.text,
                                        style = spatialMetaStyle(),
                                        color = PicoTheme.colorScheme.labelSecondary,
                                        maxLines = if (isExpanded) Int.MAX_VALUE else 2,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                }
                                if (expandable) {
                                    Spacer(Modifier.width(SpatialTokens.GapMin))
                                    val expand: () -> Unit = {
                                        expandedSnapshotKey = if (isExpanded) null else snapKey
                                    }
                                    Button(
                                        onClick = expand,
                                        size = ButtonDefaults.Regular,
                                        modifier = Modifier.spatialCompactHitTarget(),
                                        colors = ButtonDefaults.buttonColors(
                                            containerColor = palette.controlFill,
                                            contentColor = palette.primaryInk,
                                        ),
                                    ) {
                                        Text(
                                            text = stringResource(if (isExpanded) R.string.spacepro_collapse else R.string.spacepro_expand),
                                            style = spatialMetaStyle(),
                                            maxLines = 1,
                                        )
                                    }
                                }
                                if (starredState.canWrite && !snapshot.id.isNullOrBlank()) {
                                    // True unclickable 24 dp dead-zone separating Jump/Expand from Unstar for gaze-and-pinch safety.
                                    Spacer(Modifier.width(SpatialTokens.DestructiveGap))
                                    val dismiss: () -> Unit = {
                                        confirmHaptic()
                                        playSound(SpatialSoundCue.Off)
                                        actions.onUnstarSnapshot(snapshot)
                                    }
                                    Button(
                                        onClick = dismiss,
                                        enabled = !pending,
                                        size = ButtonDefaults.Regular,
                                        modifier = Modifier.spatialCompactHitTarget(),
                                        colors = ButtonDefaults.buttonColors(
                                            containerColor = palette.controlFill,
                                            contentColor = palette.primaryInk,
                                        ),
                                    ) {
                                        Text(
                                            text = stringResource(R.string.spacepro_starred_remove),
                                            style = spatialMetaStyle(),
                                            maxLines = 1,
                                        )
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}
