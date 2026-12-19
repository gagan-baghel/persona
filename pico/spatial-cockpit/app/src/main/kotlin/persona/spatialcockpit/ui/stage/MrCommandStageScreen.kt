package persona.spatialcockpit.ui.stage

import android.util.Log
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.runtime.withFrameNanos
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import persona.spatialcockpit.R
import persona.spatialcockpit.spatial.ecs.AgentOrbConstellationView
import persona.spatialcockpit.ui.components.SpatialPalette
import persona.spatialcockpit.ui.components.resolve
import persona.spatialcockpit.ui.components.tonalButtonColors
import persona.spatialcockpit.ui.viewmodel.CockpitCoordinator
import com.pico.spatial.ui.design.Button
import com.pico.spatial.ui.design.ButtonDefaults
import com.pico.spatial.ui.design.Slider
import com.pico.spatial.ui.design.Text
import com.pico.spatial.ui.foundation.hover.spatialHoverEffect
import com.pico.spatial.ui.platform.containers.closeStage
import com.pico.spatial.ui.platform.containers.minimizeWindowContainer
import com.pico.spatial.ui.platform.containers.restoreWindowContainer
import persona.spatialcockpit.app.MAIN_WINDOW_ID
import kotlinx.coroutines.launch

@Composable
fun MrCommandStageScreen(
    coordinator: CockpitCoordinator = CockpitCoordinator.instance
) {
    val context = LocalContext.current
    val coroutineScope = rememberCoroutineScope()
    val banner by coordinator.lastActionBanner.collectAsState()
    val gazeMatch by coordinator.gazeMatch.collectAsState()
    val simulatedYaw by coordinator.simulatedYawDeg.collectAsState()
    val pending by coordinator.pendingConfirmationsFlow.collectAsState()
    val voiceState by coordinator.voiceState.collectAsState()

    LaunchedEffect(Unit) {
        coordinator.ensureStarted()
        // Allowed means the request was accepted. PICO rejects minimize until the stage actually exists.
        if (!coordinator.overviewMinimizedForStage) {
            coordinator.overviewMinimizedForStage = context.minimizeWindowContainer(MAIN_WINDOW_ID)
        }
    }

    // Leaving the stage must not leave the microphone listening.
    DisposableEffect(coordinator) {
        coordinator.stageActive = true
        onDispose {
            coordinator.stageActive = false
            coordinator.stopVoice()
        }
    }

    // The stage minimized the overview; the system restores a window only while a stage is still open.
    fun restoreOverview() {
        if (!coordinator.overviewMinimizedForStage) return
        coordinator.overviewMinimizedForStage = false
        if (!context.restoreWindowContainer(MAIN_WINDOW_ID)) Log.w("SpatialCockpit", "could not restore the overview")
    }

    // Name plates and this panel are attachment windows of the stage: they leave the scene before the stage closes,
    // or the stage activity finishes with them still attached (WindowLeaked).
    var closing by remember { mutableStateOf(false) }

    AgentOrbConstellationView(
        isFullStage = true,
        focusedId = gazeMatch?.agentId,
        onOrbTap = coordinator::onSpatialOrbTapped,
        coordinator = coordinator,
        modifier = Modifier.fillMaxSize(),
        showAttachments = !closing,
        stagePanel = {
            Column(
                horizontalAlignment = Alignment.CenterHorizontally,
                modifier = Modifier
                    .width(960.dp)
                    .clip(RoundedCornerShape(20.dp))
                    .background(SpatialPalette.DeepSpaceBg)
                    .border(1.dp, SpatialPalette.GlassBorder, RoundedCornerShape(20.dp))
                    .padding(20.dp)
            ) {
                Text(
                    text = stringResource(R.string.ui_stage_title, pending.size),
                    fontSize = 20.sp,
                    fontWeight = FontWeight.ExtraBold,
                    color = SpatialPalette.TextPrimary
                )
                Spacer(Modifier.height(6.dp))
                Text(
                    text = gazeMatch?.let {
                        stringResource(if (it.isWaitingConfirmation) R.string.ui_stage_gaze_locked else R.string.ui_volume_gaze, it.agentName)
                    }
                        ?: banner.resolve(),
                    fontSize = 17.sp,
                    color = SpatialPalette.NeedsYou
                )

                Spacer(Modifier.height(12.dp))
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(12.dp)
                ) {
                    Text(
                        text = stringResource(R.string.ui_sim_yaw_short, simulatedYaw.toInt()),
                        fontSize = 15.sp,
                        color = SpatialPalette.TextSecondary
                    )
                    Slider(
                        value = ((simulatedYaw + 60f) / 120f).coerceIn(0f, 1f),
                        onValueChange = { norm -> coordinator.updateSimulatedHeadYaw(norm * 120f - 60f) },
                        modifier = Modifier.weight(1f)
                    )
                }

                Spacer(Modifier.height(12.dp))
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(16.dp)
                ) {
                    // One filled action (approve); reject is tinted and kept DestructiveGap away.
                    Row(
                        horizontalArrangement = Arrangement.spacedBy(SpatialPalette.DestructiveGap),
                        verticalAlignment = Alignment.CenterVertically
                    ) {
                        Button(
                            modifier = Modifier.heightIn(min = SpatialPalette.HitMin).spatialHoverEffect(),
                            colors = ButtonDefaults.buttonColors(
                                containerColor = SpatialPalette.EmeraldCompleted,
                                contentColor = SpatialPalette.InkOnBright
                            ),
                            enabled = gazeMatch?.isWaitingConfirmation == true,
                            onClick = { coordinator.decideForGaze(gazeMatch, approve = true) }
                        ) {
                            Text(stringResource(R.string.ui_right_pinch_approve), fontSize = 16.sp, fontWeight = FontWeight.Bold)
                        }

                        Button(
                            modifier = Modifier.heightIn(min = SpatialPalette.HitMin).spatialHoverEffect(),
                            colors = tonalButtonColors(SpatialPalette.CoralFailed),
                            enabled = gazeMatch?.isWaitingConfirmation == true,
                            onClick = { coordinator.decideForGaze(gazeMatch, approve = false) }
                        ) {
                            Text(stringResource(R.string.ui_left_pinch_reject), fontSize = 16.sp, fontWeight = FontWeight.Bold)
                        }
                    }

                    Button(
                        modifier = Modifier.heightIn(min = SpatialPalette.HitMin).spatialHoverEffect(),
                        colors = tonalButtonColors(SpatialPalette.AccentInk),
                        onClick = {
                            if (voiceState.isListening) coordinator.stopVoice()
                            else coordinator.startVoiceForTarget(context, null)
                        }
                    ) {
                        Text(
                            stringResource(if (voiceState.isListening) R.string.ui_voice_listening else R.string.ui_voice_command),
                            fontSize = 16.sp
                        )
                    }

                    Button(
                        modifier = Modifier.heightIn(min = SpatialPalette.HitMin).spatialHoverEffect(),
                        colors = ButtonDefaults.buttonColors(
                            containerColor = SpatialPalette.NeutralStrongFill,
                            contentColor = Color.White
                        ),
                        onClick = {
                            closing = true
                            coroutineScope.launch {
                                // Two frames: one to drop the attachments, one for the system to detach them.
                                withFrameNanos { }
                                withFrameNanos { }
                                restoreOverview()
                                closeStage()
                            }
                        }
                    ) {
                        Text(stringResource(R.string.ui_back_to_windows), fontSize = 16.sp)
                    }
                }
            }
        }
    )
}
