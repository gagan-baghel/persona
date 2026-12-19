package persona.spatialcockpit.ui.volume

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import persona.spatialcockpit.domain.interaction.actionableId
import persona.spatialcockpit.domain.model.ConfirmationDecision
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import persona.spatialcockpit.R
import persona.spatialcockpit.spatial.ecs.AgentOrbConstellationView
import persona.spatialcockpit.ui.components.SpatialPalette
import persona.spatialcockpit.ui.components.toolbarButtonColors
import persona.spatialcockpit.ui.viewmodel.CockpitCoordinator
import com.pico.spatial.ui.design.Button
import com.pico.spatial.ui.design.ButtonDefaults
import com.pico.spatial.ui.design.Text
import com.pico.spatial.ui.design.windows.Toolbar
import com.pico.spatial.ui.foundation.hover.spatialHoverEffect
import com.pico.spatial.ui.platform.containers.LocalSpatialNavigator
import com.pico.spatial.ui.platform.containers.WindowContainerScope

@Composable
fun WindowContainerScope.OrbRadarVolumeScreen(
    modifier: Modifier = Modifier,
    coordinator: CockpitCoordinator = CockpitCoordinator.instance
) {
    val spatialNavigator = LocalSpatialNavigator.current
    val agents by coordinator.agentsFlow.collectAsState()
    var selection by remember { mutableStateOf<String?>(null) }
    val target = agents.find { it.id == selection }
    val request = target?.actionableId()
    LaunchedEffect(selection, target?.id) {
        if (target == null) selection = null
    }
    val isAmbientOn by coordinator.isAmbientAudioEnabled.collectAsState()
    val isSpatialAudioOn by coordinator.isSpatialAudioEnabled.collectAsState()
    val closing by coordinator.orbVolumeClosing.collectAsState()

    LaunchedEffect(Unit) {
        // The system can restore this volume on its own; the coordinator start is idempotent.
        coordinator.ensureStarted()
    }

    DisposableEffect(coordinator) {
        coordinator.markOrbVolumeOpen(true)
        onDispose {
            coordinator.markOrbVolumeOpen(false)
        }
    }

    Box(modifier = modifier.fillMaxSize()) {
        AgentOrbConstellationView(
            isFullStage = false,
            coordinator = coordinator,
            modifier = Modifier.fillMaxSize(),
            showAttachments = !closing,
            focusedId = target?.id,
            onOrbTap = { selection = it }
        )

        Toolbar(cornerSize = 28.dp) {
            Row(
                modifier = Modifier.padding(horizontal = 12.dp, vertical = 6.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(SpatialPalette.DestructiveGap)
            ) {
                Text(
                    text = target?.let { stringResource(R.string.ui_volume_gaze, it.name) }
                        ?: stringResource(R.string.ui_volume_hint),
                    fontSize = 16.sp,
                    fontWeight = FontWeight.SemiBold,
                    color = SpatialPalette.TextPrimary,
                    maxLines = 1,
                    // White on the toolbar's light glass is unreadable; the label gets the same slate as the buttons.
                    modifier = Modifier
                        .clip(RoundedCornerShape(SpatialPalette.HitMin / 2))
                        .background(SpatialPalette.NeutralFill)
                        .padding(horizontal = 18.dp, vertical = 12.dp)
                )
                // Ambient sound follows the spatial-audio master switch, so the toggle is off while that is off.
                Button(
                    modifier = Modifier.heightIn(min = SpatialPalette.HitMin).spatialHoverEffect(),
                    enabled = isSpatialAudioOn,
                    colors = toolbarButtonColors(if (isAmbientOn) SpatialPalette.AccentInk else SpatialPalette.TextSecondary),
                    onClick = { coordinator.toggleAmbientAudio(!isAmbientOn) }
                ) {
                    Text(
                        stringResource(if (isAmbientOn) R.string.ui_ambient_on else R.string.ui_ambient_off),
                        fontSize = 16.sp
                    )
                }
                Button(
                    modifier = Modifier.heightIn(min = SpatialPalette.HitMin).spatialHoverEffect(),
                    colors = ButtonDefaults.buttonColors(
                        containerColor = SpatialPalette.EmeraldCompleted,
                        contentColor = SpatialPalette.InkOnBright
                    ),
                    enabled = request != null,
                    onClick = {
                        if (target != null && request != null) {
                            coordinator.resolveFromPanel(target.id, request, ConfirmationDecision.APPROVE)
                        }
                    }
                ) {
                    Text(stringResource(R.string.ui_approve), fontSize = 16.sp, fontWeight = FontWeight.Bold)
                }
                Button(
                    modifier = Modifier.heightIn(min = SpatialPalette.HitMin).spatialHoverEffect(),
                    colors = toolbarButtonColors(SpatialPalette.CoralFailed),
                    enabled = request != null,
                    onClick = {
                        if (target != null && request != null) {
                            coordinator.resolveFromPanel(target.id, request, ConfirmationDecision.REJECT)
                        }
                    }
                ) {
                    Text(stringResource(R.string.ui_reject), fontSize = 16.sp, fontWeight = FontWeight.Bold)
                }
                Button(
                    modifier = Modifier.heightIn(min = SpatialPalette.HitMin).spatialHoverEffect(),
                    colors = ButtonDefaults.buttonColors(
                        containerColor = SpatialPalette.NeutralStrongFill,
                        contentColor = Color.White
                    ),
                    onClick = {
                        coordinator.closeOrbVolume { spatialNavigator.closeWindowContainer() }
                    }
                ) {
                    Text(stringResource(R.string.ui_close_orb_volume), fontSize = 16.sp)
                }
            }
        }
    }
}
