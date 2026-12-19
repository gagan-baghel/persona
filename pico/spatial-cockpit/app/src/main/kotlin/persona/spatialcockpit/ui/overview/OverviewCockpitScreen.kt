package persona.spatialcockpit.ui.overview

import android.os.Bundle
import android.util.Log
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.annotation.StringRes
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import persona.spatialcockpit.R
import persona.spatialcockpit.app.BUNDLE_KEY_AGENT_ID
import persona.spatialcockpit.app.CONTAINER_AGENT_WINDOW_ID
import persona.spatialcockpit.app.CONTAINER_ORB_VOLUME_ID
import persona.spatialcockpit.app.STAGE_MR_COMMAND_ID
import persona.spatialcockpit.app.TAG_ORB_VOLUME_MAIN
import persona.spatialcockpit.domain.model.AgentProjectGroup
import persona.spatialcockpit.domain.model.AgentSession
import persona.spatialcockpit.domain.model.AgentStatus
import persona.spatialcockpit.domain.model.CockpitMetrics
import persona.spatialcockpit.domain.model.ConfirmationDecision
import persona.spatialcockpit.domain.model.PendingConfirmation
import persona.spatialcockpit.ui.components.ConfirmationActionCard
import persona.spatialcockpit.ui.components.SpatialPalette
import persona.spatialcockpit.ui.components.StatusOrbDot
import persona.spatialcockpit.ui.components.StatusPillBadge
import persona.spatialcockpit.ui.components.resolve
import persona.spatialcockpit.ui.components.tonalButtonColors
import persona.spatialcockpit.ui.components.toolbarButtonColors
import persona.spatialcockpit.ui.viewmodel.CockpitCoordinator
import com.pico.spatial.ui.design.Button
import com.pico.spatial.ui.design.ButtonDefaults
import com.pico.spatial.ui.design.Icon
import com.pico.spatial.ui.design.IconButton
import com.pico.spatial.ui.design.LinearProgressIndicator
import com.pico.spatial.ui.design.Slider
import com.pico.spatial.ui.design.Switch
import com.pico.spatial.ui.design.Text
import com.pico.spatial.ui.design.windows.Subwindow
import com.pico.spatial.ui.design.windows.TabBar
import com.pico.spatial.ui.design.windows.Toolbar
import com.pico.spatial.ui.foundation.hover.spatialHoverEffect
import com.pico.spatial.ui.foundation.material.backgroundMaterial
import com.pico.spatial.ui.platform.Material
import com.pico.spatial.ui.platform.ViewPoint
import com.pico.spatial.ui.platform.containers.LocalSpatialNavigator
import com.pico.spatial.ui.platform.containers.OpenStageResult
import com.pico.spatial.ui.platform.containers.StageStyle
import kotlinx.coroutines.launch

private enum class CockpitTab(@StringRes val titleRes: Int, val iconRes: Int) {
    OVERVIEW(R.string.ui_tab_overview, R.drawable.ic_cockpit),
    APPROVALS(R.string.ui_tab_approvals, R.drawable.ic_alert),
    ARCHITECTURE(R.string.ui_tab_architecture, R.drawable.ic_settings)
}

/** Label sizes for a headset at about 1.75 m: body text, secondary text, button labels. */
private val BodySize = 17.sp
private val CaptionSize = 14.sp
private val ButtonLabelSize = 16.sp

@Composable
fun OverviewCockpitScreen(
    modifier: Modifier = Modifier,
    coordinator: CockpitCoordinator = CockpitCoordinator.instance
) {
    LaunchedEffect(Unit) {
        coordinator.ensureStarted()
    }

    val context = LocalContext.current
    val coroutineScope = rememberCoroutineScope()
    val spatialNavigator = LocalSpatialNavigator.current

    val projects by coordinator.projectsFlow.collectAsState()
    val pendingConfirmations by coordinator.pendingConfirmationsFlow.collectAsState()
    val metrics by coordinator.metricsFlow.collectAsState()
    val gazeMatch by coordinator.gazeMatch.collectAsState()
    val simulatedYaw by coordinator.simulatedYawDeg.collectAsState()
    val banner by coordinator.lastActionBanner.collectAsState()
    val tracking by coordinator.trackingSnapshot.collectAsState()
    val voiceState by coordinator.voiceState.collectAsState()
    val openAgentWindows by coordinator.openAgentWindowIds.collectAsState()
    val isOrbVolumeOpen by coordinator.isOrbVolumeOpen.collectAsState()
    val isSpatialAudioOn by coordinator.isSpatialAudioEnabled.collectAsState()
    val usingHttp by coordinator.usingHttpAdapter.collectAsState()
    val simSpeed by coordinator.simulationSpeedFlow.collectAsState()

    // Voice capture started from this window must not keep the microphone open after the window goes away.
    DisposableEffect(coordinator) {
        onDispose { coordinator.stopVoice() }
    }

    var selectedTabIndex by remember { mutableIntStateOf(0) }
    var showQuickSubwindow by remember { mutableStateOf(false) }

    val selectedTab = CockpitTab.entries.getOrElse(selectedTabIndex) { CockpitTab.OVERVIEW }

    // Resolved here because the click handlers below are not composable.
    val approveVoicePreset = stringResource(R.string.ui_voice_preset_approve_backup)
    val gazedName = gazeMatch?.let {
        stringResource(R.string.ui_gaze_target, it.agentName, it.angularOffsetDeg.toInt())
    } ?: stringResource(R.string.ui_gaze_none)

    val openAgentWindow: (AgentSession) -> Unit = { agent ->
        coordinator.markAgentWindowOpened(agent.id)
        spatialNavigator.openWindowContainer(
            CONTAINER_AGENT_WINDOW_ID,
            agent.id,
            Bundle().apply { putString(BUNDLE_KEY_AGENT_ID, agent.id) }
        )
    }

    Box(
        modifier = modifier
            .fillMaxSize()
            .clip(RoundedCornerShape(24.dp))
            .backgroundMaterial(true, Material.Regular)
            .background(SpatialPalette.DeepSpaceBg)
    ) {
        if (!isOrbVolumeOpen) TabBar(followViewpoints = setOf(ViewPoint.Front, ViewPoint.Left)) {
            CockpitTab.entries.forEachIndexed { idx, tab ->
                item(
                    selected = selectedTabIndex == idx,
                    onClick = { selectedTabIndex = idx },
                    mainContent = {
                        Icon(
                            painter = painterResource(tab.iconRes),
                            contentDescription = stringResource(tab.titleRes)
                        )
                    },
                    supportContent = {
                        val title = if (tab == CockpitTab.APPROVALS && pendingConfirmations.isNotEmpty()) {
                            stringResource(R.string.ui_tab_approvals_count, pendingConfirmations.size)
                        } else {
                            stringResource(tab.titleRes)
                        }
                        Text(text = title)
                    }
                )
            }
        }

        Column(
            modifier = Modifier
                .fillMaxSize()
                .padding(horizontal = 28.dp, vertical = 20.dp)
        ) {
            CockpitHeaderBar(
                metrics = metrics,
                banner = banner.resolve(),
                openWindowCount = openAgentWindows.size,
                onOpenAllBlockedWindows = {
                    projects.flatMap { it.agents }
                        .filter { it.status == AgentStatus.WAITING_CONFIRMATION }
                        .forEach { openAgentWindow(it) }
                },
                onOpenQuickSubwindow = { showQuickSubwindow = true }
            )

            Spacer(Modifier.height(12.dp))

            // The system lays the new volume over this same rectangle. Keep the
            // header and the way back, but no duplicate actions or text behind the orbs.
            if (isOrbVolumeOpen) {
                Spacer(Modifier.weight(1f))
            } else {
                GazeAndGestureSimulatorStrip(
                    trackingModeLabel = tracking.statusText.resolve(),
                    gazedName = gazedName,
                    canDecide = gazeMatch?.isWaitingConfirmation == true,
                    simulatedYaw = simulatedYaw,
                    onYawChanged = { coordinator.updateSimulatedHeadYaw(it) },
                    onRightPinchApprove = { coordinator.decideForGaze(gazeMatch, approve = true) },
                    onLeftPinchReject = { coordinator.decideForGaze(gazeMatch, approve = false) }
                )

                Spacer(Modifier.height(12.dp))

                Box(modifier = Modifier.weight(1f).fillMaxWidth()) {
                    when (selectedTab) {
                        CockpitTab.OVERVIEW -> if (projects.isEmpty()) {
                            NotConnectedEmptyState(onBackToDemo = { coordinator.setGatewayMode(false) })
                        } else ProjectGroupedOverviewList(
                            projects = projects,
                            gazedAgentId = gazeMatch?.agentId,
                            openWindowIds = openAgentWindows,
                            onOpenAgentWindow = openAgentWindow,
                            onFocusAgent = { coordinator.focusGazeOnAgent(it) },
                            onDecision = { agentId, cfmId, dec ->
                                coordinator.resolveFromPanel(agentId, cfmId, dec)
                            }
                        )

                        CockpitTab.APPROVALS -> PendingApprovalsList(
                            confirmations = pendingConfirmations,
                            gazedAgentId = gazeMatch?.agentId,
                            onDecision = { agentId, cfmId, dec ->
                                coordinator.resolveFromPanel(agentId, cfmId, dec)
                            },
                            onFocusAgentId = { id ->
                                projects.flatMap { it.agents }.find { it.id == id }
                                    ?.let { coordinator.focusGazeOnAgent(it) }
                            }
                        )

                        CockpitTab.ARCHITECTURE -> GatewayAndDemoSettingsPanel(
                            usingHttpAdapter = usingHttp,
                            isSpatialAudioEnabled = isSpatialAudioOn,
                            simulationSpeed = simSpeed,
                            voiceHint = voiceState.statusHint.resolve(),
                            onSwitchGateway = { coordinator.setGatewayMode(it) },
                            onToggleAudio = { coordinator.toggleSpatialAudio(it) },
                            onChangeSpeed = { coordinator.setSimulationSpeed(it) },
                            onResetDemo = { coordinator.resetScenario() }
                        )
                    }
                }
            }

            // Room for the floating toolbar below the content.
            Spacer(Modifier.height(84.dp))
        }

        if (showQuickSubwindow) {
            QuickTriageSubwindow(
                confirmations = pendingConfirmations,
                gazedAgentId = gazeMatch?.agentId,
                onDecision = { agentId, cfmId, dec ->
                    coordinator.resolveFromPanel(agentId, cfmId, dec)
                },
                onFocusAgentId = { id ->
                    projects.flatMap { it.agents }.find { it.id == id }
                        ?.let { coordinator.focusGazeOnAgent(it) }
                },
                onClose = { showQuickSubwindow = false }
            )
        }

        Toolbar(cornerSize = 32.dp) {
            Row(
                modifier = Modifier.padding(horizontal = 12.dp, vertical = 6.dp),
                horizontalArrangement = Arrangement.spacedBy(16.dp),
                verticalAlignment = Alignment.CenterVertically
            ) {
                val orbAccent = if (isOrbVolumeOpen) SpatialPalette.EmeraldCompleted else SpatialPalette.AccentInk
                Button(
                    modifier = Modifier
                        .heightIn(min = SpatialPalette.HitMin)
                        .spatialHoverEffect()
                        .testTag("btn_open_3d_orb_volume"),
                    colors = toolbarButtonColors(orbAccent),
                    onClick = {
                        if (isOrbVolumeOpen) {
                            coordinator.closeOrbVolume {
                                spatialNavigator.closeWindowContainer(CONTAINER_ORB_VOLUME_ID, TAG_ORB_VOLUME_MAIN)
                            }
                        } else {
                            spatialNavigator.openWindowContainer(
                                CONTAINER_ORB_VOLUME_ID,
                                TAG_ORB_VOLUME_MAIN,
                                Bundle()
                            )
                            coordinator.markOrbVolumeOpen(true)
                        }
                    }
                ) {
                    Icon(
                        painter = painterResource(R.drawable.ic_orb_3d),
                        contentDescription = null,
                        tint = orbAccent,
                        modifier = Modifier.size(20.dp)
                    )
                    Spacer(Modifier.width(8.dp))
                    Text(
                        text = stringResource(
                            if (isOrbVolumeOpen) R.string.ui_close_orb_volume else R.string.ui_open_orb_volume
                        ),
                        fontSize = ButtonLabelSize, maxLines = 1, softWrap = false,
                        fontWeight = FontWeight.Bold
                    )
                }

                // The one filled call to action of the toolbar.
                Button(
                    modifier = Modifier
                        .heightIn(min = SpatialPalette.HitMin)
                        .spatialHoverEffect()
                        .testTag("btn_enter_mr_stage"),
                    colors = ButtonDefaults.buttonColors(
                        containerColor = SpatialPalette.PrimaryFill,
                        contentColor = Color.White
                    ),
                    onClick = {
                        coroutineScope.launch {
                            val result = spatialNavigator.openStage(
                                id = STAGE_MR_COMMAND_ID,
                                style = StageStyle.Mixed
                            )
                            // A refused stage (another app holds the space, or the system says no) must not look like a dead button.
                            if (result !is OpenStageResult.Allowed) {
                                Log.w("SpatialCockpit", "openStage($STAGE_MR_COMMAND_ID) -> $result")
                                coordinator.reportStageUnavailable()
                            }
                        }
                    }
                ) {
                    Icon(
                        painter = painterResource(R.drawable.ic_mr_stage),
                        contentDescription = null,
                        tint = Color.White,
                        modifier = Modifier.size(20.dp)
                    )
                    Spacer(Modifier.width(8.dp))
                    Text(stringResource(R.string.ui_enter_mr_stage), fontSize = ButtonLabelSize, maxLines = 1, softWrap = false, fontWeight = FontWeight.Bold)
                }

                Button(
                    modifier = Modifier
                        .heightIn(min = SpatialPalette.HitMin)
                        .spatialHoverEffect()
                        .testTag("btn_voice_command"),
                    colors = toolbarButtonColors(SpatialPalette.AccentInk),
                    onClick = {
                        // A second tap ends listening instead of starting another recognizer.
                        if (voiceState.isListening) coordinator.stopVoice()
                        else coordinator.startVoiceForTarget(context, null)
                    }
                ) {
                    Icon(
                        painter = painterResource(R.drawable.ic_mic),
                        contentDescription = null,
                        tint = SpatialPalette.AccentInk,
                        modifier = Modifier.size(20.dp)
                    )
                    Spacer(Modifier.width(8.dp))
                    Text(
                        text = stringResource(
                            if (voiceState.isListening) R.string.ui_voice_listening else R.string.ui_voice_command
                        ),
                        fontSize = ButtonLabelSize, maxLines = 1, softWrap = false
                    )
                }

                Button(
                    modifier = Modifier
                        .heightIn(min = SpatialPalette.HitMin)
                        .spatialHoverEffect()
                        .testTag("btn_sim_voice_approve"),
                    colors = toolbarButtonColors(SpatialPalette.EmeraldCompleted),
                    onClick = {
                        coordinator.sendSimulatedVoicePreset(
                            targetAgentId = null,
                            transcript = approveVoicePreset
                        )
                    }
                ) {
                    Text(stringResource(R.string.ui_sim_voice_approve), fontSize = ButtonLabelSize, maxLines = 1, softWrap = false, fontWeight = FontWeight.SemiBold)
                }

                Button(
                    modifier = Modifier
                        .heightIn(min = SpatialPalette.HitMin)
                        .spatialHoverEffect()
                        .testTag("btn_trigger_blocker_demo"),
                    colors = toolbarButtonColors(SpatialPalette.NeedsYou),
                    onClick = { coordinator.triggerNewConfirmationNow() }
                ) {
                    Icon(
                        painter = painterResource(R.drawable.ic_bolt),
                        contentDescription = null,
                        tint = SpatialPalette.NeedsYou,
                        modifier = Modifier.size(20.dp)
                    )
                    Spacer(Modifier.width(8.dp))
                    Text(stringResource(R.string.ui_trigger_blocker), fontSize = ButtonLabelSize, maxLines = 1, softWrap = false, fontWeight = FontWeight.Bold)
                }
            }
        }
    }
}

@Composable
private fun CockpitHeaderBar(
    metrics: CockpitMetrics,
    banner: String,
    openWindowCount: Int,
    onOpenAllBlockedWindows: () -> Unit,
    onOpenQuickSubwindow: () -> Unit
) {
    Column(modifier = Modifier.fillMaxWidth()) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.SpaceBetween,
            verticalAlignment = Alignment.CenterVertically
        ) {
            // Takes the remaining width so a long banner wraps instead of pushing the metrics off the window.
            Column(modifier = Modifier.weight(1f)) {
                Text(
                    text = stringResource(R.string.app_name),
                    fontSize = 26.sp,
                    fontWeight = FontWeight.ExtraBold,
                    color = SpatialPalette.TextPrimary,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis
                )
                Text(
                    text = banner,
                    fontSize = CaptionSize,
                    color = SpatialPalette.NeedsYou,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis
                )
            }

            Spacer(Modifier.width(16.dp))

            Row(
                horizontalArrangement = Arrangement.spacedBy(16.dp),
                verticalAlignment = Alignment.CenterVertically
            ) {
                MetricChip(stringResource(R.string.ui_metric_running), "${metrics.runningCount}", SpatialPalette.Working)
                MetricChip(stringResource(R.string.ui_metric_waiting), "${metrics.waitingCount}", SpatialPalette.NeedsYou)
                MetricChip(stringResource(R.string.ui_metric_completed), "${metrics.completedCount}", SpatialPalette.EmeraldCompleted)
                MetricChip(
                    stringResource(R.string.ui_metric_saved_wait),
                    stringResource(R.string.ui_minutes_short, metrics.savedWaitMinutesEstimate),
                    SpatialPalette.TextSecondary
                )

                Button(
                    modifier = Modifier.heightIn(min = SpatialPalette.HitMin).spatialHoverEffect(),
                    colors = tonalButtonColors(SpatialPalette.NeedsYou),
                    onClick = onOpenQuickSubwindow
                ) {
                    Text(
                        stringResource(R.string.ui_quick_review, metrics.waitingCount),
                        fontSize = ButtonLabelSize,
                        fontWeight = FontWeight.Bold
                    )
                }

                Button(
                    modifier = Modifier.heightIn(min = SpatialPalette.HitMin).spatialHoverEffect(),
                    colors = tonalButtonColors(SpatialPalette.AccentInk),
                    onClick = onOpenAllBlockedWindows
                ) {
                    Text(
                        stringResource(R.string.ui_open_waiting_windows, openWindowCount),
                        fontSize = ButtonLabelSize,
                        fontWeight = FontWeight.Bold
                    )
                }
            }
        }
    }
}

@Composable
private fun MetricChip(label: String, value: String, accent: Color) {
    Column(
        horizontalAlignment = Alignment.CenterHorizontally,
        modifier = Modifier
            .clip(RoundedCornerShape(12.dp))
            .background(SpatialPalette.GlassCardBg)
            .border(1.dp, SpatialPalette.GlassBorder, RoundedCornerShape(12.dp))
            .padding(horizontal = 14.dp, vertical = 6.dp)
    ) {
        Text(text = value, fontSize = 20.sp, fontWeight = FontWeight.ExtraBold, color = accent)
        Text(text = label, fontSize = CaptionSize, color = SpatialPalette.TextSecondary)
    }
}

@Composable
private fun GazeAndGestureSimulatorStrip(
    trackingModeLabel: String,
    gazedName: String,
    canDecide: Boolean,
    simulatedYaw: Float,
    onYawChanged: (Float) -> Unit,
    onRightPinchApprove: () -> Unit,
    onLeftPinchReject: () -> Unit
) {
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(14.dp))
            .background(SpatialPalette.GlassCardBg)
            .border(1.dp, SpatialPalette.GlassBorder, RoundedCornerShape(14.dp))
            .padding(horizontal = 16.dp, vertical = 8.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(16.dp)
    ) {
        Column(modifier = Modifier.width(320.dp)) {
            Text(
                text = stringResource(R.string.ui_gaze_lock_status, gazedName),
                fontSize = BodySize,
                fontWeight = FontWeight.Bold,
                color = SpatialPalette.AccentInk
            )
            Text(
                text = trackingModeLabel,
                fontSize = CaptionSize,
                color = SpatialPalette.TextMuted,
                maxLines = 2,
                overflow = TextOverflow.Ellipsis
            )
        }

        Column(modifier = Modifier.weight(1f)) {
            Text(
                text = stringResource(R.string.ui_sim_yaw_range, simulatedYaw.toInt()),
                fontSize = CaptionSize,
                color = SpatialPalette.TextSecondary
            )
            Slider(
                value = ((simulatedYaw + 60f) / 120f).coerceIn(0f, 1f),
                onValueChange = { norm -> onYawChanged(norm * 120f - 60f) },
                modifier = Modifier.fillMaxWidth()
            )
        }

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
                enabled = canDecide,
                onClick = onRightPinchApprove
            ) {
                Text(stringResource(R.string.ui_pinch_approve), fontSize = ButtonLabelSize, fontWeight = FontWeight.Bold)
            }

            Button(
                modifier = Modifier.heightIn(min = SpatialPalette.HitMin).spatialHoverEffect(),
                colors = tonalButtonColors(SpatialPalette.CoralFailed),
                enabled = canDecide,
                onClick = onLeftPinchReject
            ) {
                Text(stringResource(R.string.ui_pinch_reject), fontSize = ButtonLabelSize, fontWeight = FontWeight.Bold)
            }
        }
    }
}

/** The overview with no Agents: only the server connection without a configured server gets here. */
@Composable
private fun NotConnectedEmptyState(onBackToDemo: () -> Unit) {
    Column(
        modifier = Modifier
            .fillMaxSize()
            .clip(RoundedCornerShape(18.dp))
            .background(SpatialPalette.GlassCardBg)
            .border(1.dp, SpatialPalette.GlassBorder, RoundedCornerShape(18.dp))
            .padding(32.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.Center
    ) {
        Icon(
            painter = painterResource(R.drawable.ic_cockpit),
            contentDescription = null,
            tint = SpatialPalette.TextMuted,
            modifier = Modifier.size(48.dp)
        )
        Spacer(Modifier.height(16.dp))
        Text(
            text = stringResource(R.string.ui_overview_empty_title),
            fontSize = 22.sp,
            fontWeight = FontWeight.Bold,
            color = SpatialPalette.TextPrimary
        )
        Spacer(Modifier.height(8.dp))
        Text(
            text = stringResource(R.string.ui_overview_empty_body),
            fontSize = BodySize,
            color = SpatialPalette.TextSecondary,
            textAlign = TextAlign.Center,
            modifier = Modifier.width(560.dp)
        )
        Spacer(Modifier.height(20.dp))
        Button(
            modifier = Modifier.heightIn(min = SpatialPalette.HitMin).spatialHoverEffect(),
            colors = ButtonDefaults.buttonColors(
                containerColor = SpatialPalette.PrimaryFill,
                contentColor = Color.White
            ),
            onClick = onBackToDemo
        ) {
            Text(stringResource(R.string.ui_back_to_demo), fontSize = ButtonLabelSize, fontWeight = FontWeight.Bold)
        }
    }
}

@Composable
private fun ProjectGroupedOverviewList(
    projects: List<AgentProjectGroup>,
    gazedAgentId: String?,
    openWindowIds: Set<String>,
    onOpenAgentWindow: (AgentSession) -> Unit,
    onFocusAgent: (AgentSession) -> Unit,
    onDecision: (String, String, ConfirmationDecision) -> Unit
) {
    LazyColumn(
        verticalArrangement = Arrangement.spacedBy(16.dp),
        contentPadding = PaddingValues(bottom = 16.dp)
    ) {
        items(projects, key = { it.id }) { project ->
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .clip(RoundedCornerShape(18.dp))
                    .background(SpatialPalette.GlassCardBg)
                    .border(1.dp, SpatialPalette.GlassBorder, RoundedCornerShape(18.dp))
                    .padding(16.dp)
            ) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    Row(
                        modifier = Modifier.weight(1f),
                        verticalAlignment = Alignment.CenterVertically
                    ) {
                        Text(
                            text = project.name.resolve(),
                            fontSize = 20.sp,
                            fontWeight = FontWeight.Bold,
                            color = SpatialPalette.TextPrimary
                        )
                        Spacer(Modifier.width(12.dp))
                        Text(
                            text = project.subtitle.resolve(),
                            fontSize = CaptionSize,
                            color = SpatialPalette.TextMuted,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis
                        )
                    }
                    Spacer(Modifier.width(12.dp))
                    Text(
                        text = stringResource(R.string.ui_project_counts, project.runningCount, project.waitingCount),
                        fontSize = CaptionSize,
                        color = if (project.waitingCount > 0) SpatialPalette.NeedsYou else SpatialPalette.TextSecondary
                    )
                }

                Spacer(Modifier.height(12.dp))

                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(16.dp)
                ) {
                    project.agents.forEach { agent ->
                        AgentSummaryCard(
                            agent = agent,
                            isGazed = gazedAgentId == agent.id,
                            isWindowOpen = agent.id in openWindowIds,
                            onOpenWindow = { onOpenAgentWindow(agent) },
                            onFocusGaze = { onFocusAgent(agent) },
                            onDecision = { dec ->
                                agent.pendingConfirmation?.let { cfm ->
                                    onDecision(agent.id, cfm.id, dec)
                                }
                            },
                            modifier = Modifier.weight(1f)
                        )
                    }
                }
            }
        }
    }
}

@Composable
private fun AgentSummaryCard(
    agent: AgentSession,
    isGazed: Boolean,
    isWindowOpen: Boolean,
    onOpenWindow: () -> Unit,
    onFocusGaze: () -> Unit,
    onDecision: (ConfirmationDecision) -> Unit,
    modifier: Modifier = Modifier
) {
    val accent = SpatialPalette.statusColor(agent.status)
    val borderColor = when {
        isGazed -> SpatialPalette.GazeHighlight
        agent.status == AgentStatus.WAITING_CONFIRMATION -> SpatialPalette.NeedsYou.copy(alpha = 0.45f)
        else -> SpatialPalette.GlassBorder
    }

    Column(
        modifier = modifier
            .clip(RoundedCornerShape(14.dp))
            .background(SpatialPalette.GlassCardElevated)
            .border(if (isGazed || agent.status == AgentStatus.WAITING_CONFIRMATION) 2.dp else 1.dp, borderColor, RoundedCornerShape(14.dp))
            .spatialHoverEffect()
            .clickable { onFocusGaze() }
            .padding(16.dp)
    ) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.SpaceBetween,
            verticalAlignment = Alignment.CenterVertically
        ) {
            Row(
                modifier = Modifier.weight(1f),
                verticalAlignment = Alignment.CenterVertically
            ) {
                StatusOrbDot(agent.status)
                Spacer(Modifier.width(10.dp))
                Column {
                    Text(
                        text = agent.name,
                        fontSize = 18.sp,
                        fontWeight = FontWeight.Bold,
                        color = SpatialPalette.TextPrimary
                    )
                    Text(
                        text = stringResource(
                            R.string.ui_joined_pair,
                            agent.roleTag.resolve(),
                            agent.spatialSlot.direction.resolve()
                        ),
                        fontSize = CaptionSize,
                        color = SpatialPalette.TextMuted
                    )
                }
            }
            StatusPillBadge(agent.status)
        }

        Spacer(Modifier.height(10.dp))
        Text(
            text = stringResource(R.string.ui_current_step, agent.currentStepTitle.resolve()),
            fontSize = BodySize,
            color = SpatialPalette.TextSecondary,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis
        )
        Spacer(Modifier.height(8.dp))
        LinearProgressIndicator(
            progress = { agent.progress.coerceIn(0f, 1f) },
            modifier = Modifier.fillMaxWidth().height(6.dp)
        )

        agent.pendingConfirmation?.let { pending ->
            Spacer(Modifier.height(12.dp))
            ConfirmationActionCard(
                confirmation = pending,
                isGazed = isGazed,
                onDecision = onDecision,
                onFocusGaze = onFocusGaze
            )
        }

        Spacer(Modifier.height(12.dp))
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.SpaceBetween,
            verticalAlignment = Alignment.CenterVertically
        ) {
            Text(
                text = agent.messages.lastOrNull()?.content?.resolve().orEmpty(),
                fontSize = CaptionSize,
                color = SpatialPalette.TextMuted,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f)
            )
            Spacer(Modifier.width(12.dp))
            Button(
                modifier = Modifier
                    .heightIn(min = SpatialPalette.HitMin)
                    .spatialHoverEffect()
                    .testTag("open_agent_window_${agent.id}"),
                colors = tonalButtonColors(SpatialPalette.statusColor(agent.status), accent),
                onClick = onOpenWindow
            ) {
                Icon(
                    painter = painterResource(R.drawable.ic_window_pop),
                    contentDescription = null,
                    tint = accent,
                    modifier = Modifier.size(18.dp)
                )
                Spacer(Modifier.width(6.dp))
                Text(
                    text = stringResource(if (isWindowOpen) R.string.ui_focus_window else R.string.ui_open_window),
                    fontSize = ButtonLabelSize,
                    fontWeight = FontWeight.SemiBold
                )
            }
        }
    }
}

@Composable
private fun PendingApprovalsList(
    confirmations: List<PendingConfirmation>,
    gazedAgentId: String?,
    onDecision: (String, String, ConfirmationDecision) -> Unit,
    onFocusAgentId: (String) -> Unit,
    compact: Boolean = false
) {
    if (confirmations.isEmpty()) {
        Box(
            modifier = Modifier
                .fillMaxSize()
                .clip(RoundedCornerShape(18.dp))
                .background(SpatialPalette.GlassCardBg)
                .padding(24.dp),
            contentAlignment = Alignment.Center
        ) {
            Text(
                text = stringResource(R.string.ui_no_pending, stringResource(R.string.ui_trigger_blocker)),
                fontSize = BodySize,
                color = SpatialPalette.EmeraldCompleted
            )
        }
        return
    }

    LazyColumn(verticalArrangement = Arrangement.spacedBy(16.dp)) {
        items(confirmations, key = { it.id }) { cfm ->
            ConfirmationActionCard(
                confirmation = cfm,
                isGazed = gazedAgentId == cfm.agentId,
                onDecision = { dec -> onDecision(cfm.agentId, cfm.id, dec) },
                onFocusGaze = { onFocusAgentId(cfm.agentId) },
                compact = compact
            )
        }
    }
}

@Composable
private fun GatewayAndDemoSettingsPanel(
    usingHttpAdapter: Boolean,
    isSpatialAudioEnabled: Boolean,
    simulationSpeed: Float,
    voiceHint: String,
    onSwitchGateway: (Boolean) -> Unit,
    onToggleAudio: (Boolean) -> Unit,
    onChangeSpeed: (Float) -> Unit,
    onResetDemo: () -> Unit
) {
    Column(
        modifier = Modifier
            .fillMaxSize()
            .clip(RoundedCornerShape(18.dp))
            .background(SpatialPalette.GlassCardBg)
            .border(1.dp, SpatialPalette.GlassBorder, RoundedCornerShape(18.dp))
            .padding(20.dp),
        verticalArrangement = Arrangement.spacedBy(16.dp)
    ) {
        Text(
            text = stringResource(R.string.ui_settings_title),
            fontSize = 20.sp,
            fontWeight = FontWeight.Bold,
            color = SpatialPalette.TextPrimary
        )

        Row(
            modifier = Modifier.fillMaxWidth().heightIn(min = SpatialPalette.HitMin),
            horizontalArrangement = Arrangement.SpaceBetween,
            verticalAlignment = Alignment.CenterVertically
        ) {
            Column(modifier = Modifier.weight(1f)) {
                Text(stringResource(R.string.ui_gateway_switch), fontSize = BodySize, color = SpatialPalette.TextPrimary)
                Text(
                    text = stringResource(
                        if (usingHttpAdapter) R.string.ui_gateway_current_http else R.string.ui_gateway_current_mock
                    ),
                    fontSize = CaptionSize,
                    color = SpatialPalette.AccentInk
                )
            }
            Spacer(Modifier.width(16.dp))
            Switch(checked = usingHttpAdapter, onCheckedChange = onSwitchGateway)
        }

        Row(
            modifier = Modifier.fillMaxWidth().heightIn(min = SpatialPalette.HitMin),
            horizontalArrangement = Arrangement.SpaceBetween,
            verticalAlignment = Alignment.CenterVertically
        ) {
            Column(modifier = Modifier.weight(1f)) {
                Text(stringResource(R.string.ui_spatial_audio_title), fontSize = BodySize, color = SpatialPalette.TextPrimary)
                Text(stringResource(R.string.ui_spatial_audio_detail), fontSize = CaptionSize, color = SpatialPalette.TextMuted)
            }
            Spacer(Modifier.width(16.dp))
            Switch(checked = isSpatialAudioEnabled, onCheckedChange = onToggleAudio)
        }

        Row(
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(16.dp)
        ) {
            Text(
                stringResource(R.string.ui_sim_speed, simulationSpeed),
                fontSize = BodySize,
                color = SpatialPalette.TextPrimary
            )
            listOf(
                0f to R.string.ui_speed_paused,
                1f to R.string.ui_speed_normal,
                2f to R.string.ui_speed_fast
            ).forEach { (spd, labelRes) ->
                val selected = simulationSpeed == spd
                Button(
                    modifier = Modifier.heightIn(min = SpatialPalette.HitMin).spatialHoverEffect(),
                    colors = ButtonDefaults.buttonColors(
                        containerColor = if (selected) SpatialPalette.AccentInk else SpatialPalette.NeutralFill,
                        contentColor = if (selected) SpatialPalette.InkOnBright else Color.White
                    ),
                    onClick = { onChangeSpeed(spd) }
                ) {
                    Text(stringResource(labelRes), fontSize = ButtonLabelSize)
                }
            }
            Button(
                modifier = Modifier.heightIn(min = SpatialPalette.HitMin).spatialHoverEffect(),
                colors = ButtonDefaults.buttonColors(
                    containerColor = SpatialPalette.NeutralStrongFill,
                    contentColor = Color.White
                ),
                onClick = onResetDemo
            ) {
                Text(stringResource(R.string.ui_reset_demo), fontSize = ButtonLabelSize)
            }
        }

        Text(
            text = stringResource(R.string.ui_voice_status, voiceHint),
            fontSize = CaptionSize,
            color = SpatialPalette.TextSecondary
        )
    }
}

@Composable
private fun QuickTriageSubwindow(
    confirmations: List<PendingConfirmation>,
    gazedAgentId: String?,
    onDecision: (String, String, ConfirmationDecision) -> Unit,
    onFocusAgentId: (String) -> Unit,
    onClose: () -> Unit
) {
    Subwindow {
        // Subwindows are a fixed 360 dp wide (SubwindowDefaults.FixWidth): the cards inside use their compact layout.
        Column(
            modifier = Modifier
                .fillMaxSize()
                .clip(RoundedCornerShape(20.dp))
                .background(SpatialPalette.DeepSpaceBg)
                .padding(14.dp)
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.SpaceBetween,
                verticalAlignment = Alignment.CenterVertically
            ) {
                Text(
                    text = stringResource(R.string.ui_quick_review_title),
                    fontSize = 20.sp,
                    fontWeight = FontWeight.Bold,
                    color = SpatialPalette.NeedsYou,
                    modifier = Modifier.weight(1f)
                )
                IconButton(
                    onClick = onClose,
                    modifier = Modifier.size(SpatialPalette.HitMin)
                ) {
                    Icon(
                        painter = painterResource(R.drawable.ic_close),
                        contentDescription = stringResource(R.string.ui_close_subwindow),
                        tint = Color.White
                    )
                }
            }
            Spacer(Modifier.height(12.dp))
            PendingApprovalsList(
                confirmations = confirmations,
                gazedAgentId = gazedAgentId,
                onDecision = onDecision,
                onFocusAgentId = onFocusAgentId,
                compact = true
            )
        }
    }
}
