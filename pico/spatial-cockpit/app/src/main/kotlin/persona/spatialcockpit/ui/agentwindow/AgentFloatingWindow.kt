package persona.spatialcockpit.ui.agentwindow

import androidx.compose.foundation.background
import androidx.compose.foundation.border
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
import androidx.compose.ui.text.style.TextAlign
import com.pico.spatial.ui.design.TextFieldDefaults
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import persona.spatialcockpit.R
import persona.spatialcockpit.app.BUNDLE_KEY_AGENT_ID
import persona.spatialcockpit.domain.model.AgentStep
import persona.spatialcockpit.domain.model.ChatMessage
import persona.spatialcockpit.domain.model.CommandInputMode
import persona.spatialcockpit.domain.model.MessageSender
import persona.spatialcockpit.domain.model.StepState
import persona.spatialcockpit.ui.components.ConfirmationActionCard
import persona.spatialcockpit.ui.components.SpatialPalette
import persona.spatialcockpit.ui.components.StatusOrbDot
import persona.spatialcockpit.ui.components.StatusPillBadge
import persona.spatialcockpit.ui.components.resolve
import persona.spatialcockpit.ui.components.tonalButtonColors
import persona.spatialcockpit.ui.viewmodel.CockpitCoordinator
import com.pico.spatial.ui.design.Button
import com.pico.spatial.ui.design.ButtonDefaults
import com.pico.spatial.ui.design.Icon
import com.pico.spatial.ui.design.IconButton
import com.pico.spatial.ui.design.LinearProgressIndicator
import com.pico.spatial.ui.design.Text
import com.pico.spatial.ui.design.TextField
import com.pico.spatial.ui.foundation.hover.spatialHoverEffect
import com.pico.spatial.ui.foundation.material.backgroundMaterial
import com.pico.spatial.ui.platform.Material
import com.pico.spatial.ui.platform.containers.LocalSpatialNavigator
import com.pico.spatial.ui.platform.containers.WindowContainerScope

/** Used when a window is restored without its bundle: the Agent the demo opens on. */
private const val FALLBACK_AGENT_ID = "agent_cipher_db"

@Composable
fun WindowContainerScope.AgentFloatingWindow(
    modifier: Modifier = Modifier,
    coordinator: CockpitCoordinator = CockpitCoordinator.instance
) {
    val context = LocalContext.current
    val spatialNavigator = LocalSpatialNavigator.current
    val agentId = remember(bundle) {
        bundle?.getString(BUNDLE_KEY_AGENT_ID) ?: FALLBACK_AGENT_ID
    }

    LaunchedEffect(Unit) {
        // The system can restore this window on its own; the coordinator start is idempotent.
        coordinator.ensureStarted()
    }

    val agents by coordinator.agentsFlow.collectAsState()
    val gazeMatch by coordinator.gazeMatch.collectAsState()
    val voiceState by coordinator.voiceState.collectAsState()
    // Only this window's Agent: showing another one would send commands and decisions to the wrong Agent.
    val agent = agents.find { it.id == agentId }
    var inputText by remember(agentId) { mutableStateOf("") }

    // Resolved here because the click handlers below are not composable.
    val presets = listOf(
        stringResource(R.string.ui_preset_run_tests),
        stringResource(R.string.ui_preset_skip_delete),
        stringResource(R.string.ui_preset_report_blocker)
    )

    DisposableEffect(agentId) {
        coordinator.markAgentWindowOpened(agentId)
        onDispose {
            coordinator.markAgentWindowClosed(agentId)
            // Release the microphone if this window started listening for its Agent.
            val voice = coordinator.voiceState.value
            if (voice.isListening && voice.targetAgentId == agentId) coordinator.stopVoice()
        }
    }

    val closeWindow: () -> Unit = {
        coordinator.markAgentWindowClosed(agentId)
        spatialNavigator.closeWindowContainer()
    }

    if (agent == null) {
        AgentUnavailablePanel(modifier = modifier, onClose = closeWindow)
        return
    }

    val isGazed = gazeMatch?.agentId == agent.id
    val accent = SpatialPalette.statusColor(agent.status)
    val messageListState = rememberLazyListState()

    // Keep the newest message in view as the Agent and its tools report.
    LaunchedEffect(agent.messages.size) {
        if (agent.messages.isNotEmpty()) messageListState.animateScrollToItem(agent.messages.lastIndex)
    }

    Column(
        modifier = modifier
            .fillMaxSize()
            .clip(RoundedCornerShape(22.dp))
            .backgroundMaterial(true, Material.Regular)
            .background(SpatialPalette.DeepSpaceBg)
            .border(
                width = if (isGazed) 2.dp else 1.dp,
                color = if (isGazed) SpatialPalette.GazeHighlight else accent.copy(alpha = 0.6f),
                shape = RoundedCornerShape(22.dp)
            )
            .padding(18.dp)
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
                StatusOrbDot(status = agent.status, modifier = Modifier.size(16.dp))
                Spacer(Modifier.width(10.dp))
                Column {
                    Text(
                        text = stringResource(R.string.ui_joined_pair, agent.name, agent.projectName.resolve()),
                        fontSize = 20.sp,
                        fontWeight = FontWeight.ExtraBold,
                        color = SpatialPalette.TextPrimary
                    )
                    Text(
                        text = stringResource(
                            R.string.ui_role_and_direction,
                            agent.roleTag.resolve(),
                            agent.spatialSlot.direction.resolve()
                        ),
                        fontSize = 14.sp,
                        color = SpatialPalette.TextMuted
                    )
                }
            }

            Row(verticalAlignment = Alignment.CenterVertically) {
                StatusPillBadge(agent.status)
                Spacer(Modifier.width(8.dp))
                IconButton(
                    onClick = closeWindow,
                    modifier = Modifier.size(SpatialPalette.HitMin)
                ) {
                    Icon(
                        painter = painterResource(R.drawable.ic_close),
                        contentDescription = stringResource(R.string.ui_close_agent_window),
                        tint = Color.White
                    )
                }
            }
        }

        Spacer(Modifier.height(10.dp))
        LinearProgressIndicator(
            progress = { agent.progress.coerceIn(0f, 1f) },
            modifier = Modifier.fillMaxWidth().height(6.dp)
        )

        agent.pendingConfirmation?.let { pending ->
            Spacer(Modifier.height(12.dp))
            ConfirmationActionCard(
                confirmation = pending,
                isGazed = isGazed,
                onDecision = { dec ->
                    coordinator.resolveFromPanel(agent.id, pending.id, dec)
                },
                onFocusGaze = { coordinator.focusGazeOnAgent(agent) }
            )
        }

        Spacer(Modifier.height(12.dp))

        Column(
            modifier = Modifier
                .fillMaxWidth()
                .clip(RoundedCornerShape(12.dp))
                .background(SpatialPalette.GlassCardBg)
                .padding(12.dp),
            verticalArrangement = Arrangement.spacedBy(6.dp)
        ) {
            Text(
                text = stringResource(R.string.ui_steps_title),
                fontSize = 14.sp,
                fontWeight = FontWeight.Bold,
                color = SpatialPalette.TextMuted
            )
            agent.steps.forEach { step ->
                StepRowItem(step = step)
            }
        }

        Spacer(Modifier.height(12.dp))

        Text(
            text = stringResource(R.string.ui_conversation_title),
            fontSize = 14.sp,
            fontWeight = FontWeight.Bold,
            color = SpatialPalette.TextMuted
        )
        Spacer(Modifier.height(6.dp))
        LazyColumn(
            state = messageListState,
            modifier = Modifier
                .weight(1f)
                .fillMaxWidth()
                .clip(RoundedCornerShape(12.dp))
                .background(SpatialPalette.GlassCardBg)
                .padding(10.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp),
            contentPadding = PaddingValues(bottom = 8.dp)
        ) {
            items(agent.messages, key = { it.id }) { msg ->
                MessageBubbleRow(msg)
            }
        }

        Spacer(Modifier.height(12.dp))

        // Wrap each instruction within its own target, including in the narrow window.
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(16.dp)
        ) {
            presets.forEach { preset ->
                Button(
                    modifier = Modifier.weight(1f).heightIn(min = SpatialPalette.HitMin).spatialHoverEffect(),
                    colors = ButtonDefaults.buttonColors(
                        containerColor = SpatialPalette.NeutralFill,
                        contentColor = SpatialPalette.AccentInk
                    ),
                    onClick = {
                        coordinator.sendCommand(agent.id, preset, CommandInputMode.QUICK_PRESET)
                    }
                ) {
                    Text(preset, fontSize = 15.sp, textAlign = TextAlign.Center)
                }
            }
        }

        Spacer(Modifier.height(10.dp))

        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(16.dp)
        ) {
            Box(modifier = Modifier.weight(1f)) {
                TextField(
                    value = inputText,
                    onValueChange = { inputText = it },
                    placeholder = { Text(stringResource(R.string.ui_command_placeholder, agent.name)) },
                    colors = TextFieldDefaults.textFieldColors(
                        textColor = SpatialPalette.TextPrimary,
                        placeholderColor = SpatialPalette.TextSecondary,
                        backgroundColor = SpatialPalette.NeutralFill,
                        focusedColor = SpatialPalette.GazeHighlight
                    ),
                    singleLine = true,
                    modifier = Modifier.fillMaxWidth().heightIn(min = SpatialPalette.HitMin)
                )
            }
            val listeningHere = voiceState.isListening && voiceState.targetAgentId == agent.id
            Button(
                modifier = Modifier
                    .heightIn(min = SpatialPalette.HitMin)
                    .spatialHoverEffect(),
                colors = tonalButtonColors(SpatialPalette.AccentInk),
                onClick = {
                    // A second tap ends listening instead of starting another recognizer.
                    if (listeningHere) coordinator.stopVoice() else coordinator.startVoiceForTarget(context, agent.id)
                }
            ) {
                Icon(
                    painter = painterResource(R.drawable.ic_mic),
                    contentDescription = stringResource(
                        if (listeningHere) R.string.ui_voice_listening else R.string.ui_voice_input
                    ),
                    tint = SpatialPalette.AccentInk,
                    modifier = Modifier.size(22.dp)
                )
            }
            // The one filled call to action of the window.
            Button(
                modifier = Modifier.heightIn(min = SpatialPalette.HitMin).spatialHoverEffect(),
                colors = ButtonDefaults.buttonColors(
                    containerColor = SpatialPalette.AccentInk,
                    contentColor = SpatialPalette.InkOnBright
                ),
                onClick = {
                    if (inputText.isNotBlank()) {
                        coordinator.sendCommand(agent.id, inputText, CommandInputMode.TEXT)
                        inputText = ""
                    }
                }
            ) {
                Text(stringResource(R.string.ui_send), fontSize = 17.sp, fontWeight = FontWeight.Bold)
            }
        }
    }
}

@Composable
private fun AgentUnavailablePanel(modifier: Modifier, onClose: () -> Unit) {
    Column(
        modifier = modifier
            .fillMaxSize()
            .clip(RoundedCornerShape(22.dp))
            .backgroundMaterial(true, Material.Regular)
            .background(SpatialPalette.DeepSpaceBg)
            .padding(24.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.spacedBy(16.dp, Alignment.CenterVertically)
    ) {
        Text(
            text = stringResource(R.string.ui_agent_unavailable),
            fontSize = 17.sp,
            color = SpatialPalette.TextSecondary
        )
        Button(
            modifier = Modifier.heightIn(min = SpatialPalette.HitMin).spatialHoverEffect(),
            colors = ButtonDefaults.buttonColors(
                containerColor = SpatialPalette.NeutralStrongFill,
                contentColor = Color.White
            ),
            onClick = onClose
        ) {
            Text(stringResource(R.string.ui_close_agent_window), fontSize = 16.sp)
        }
    }
}

@Composable
private fun StepRowItem(step: AgentStep) {
    val dotColor = when (step.state) {
        StepState.COMPLETED -> SpatialPalette.EmeraldCompleted
        StepState.ACTIVE -> SpatialPalette.Working
        StepState.BLOCKED -> SpatialPalette.NeedsYou
        StepState.FAILED -> SpatialPalette.CoralFailed
        StepState.PENDING -> SpatialPalette.TextMuted
    }
    Row(verticalAlignment = Alignment.CenterVertically) {
        Box(
            modifier = Modifier
                .size(10.dp)
                .clip(CircleShape)
                .background(dotColor)
        )
        Spacer(Modifier.width(10.dp))
        Text(
            text = stringResource(R.string.ui_step_numbered, step.index + 1, step.title.resolve()),
            fontSize = 15.sp,
            fontWeight = if (step.state == StepState.ACTIVE || step.state == StepState.BLOCKED) {
                FontWeight.Bold
            } else {
                FontWeight.Normal
            },
            color = if (step.state == StepState.PENDING) SpatialPalette.TextMuted else SpatialPalette.TextPrimary
        )
    }
}

@Composable
private fun MessageBubbleRow(msg: ChatMessage) {
    val tagColor = when (msg.sender) {
        MessageSender.USER -> SpatialPalette.AccentInk
        MessageSender.AGENT -> SpatialPalette.EmeraldCompleted
        MessageSender.TOOL -> SpatialPalette.NeedsYou
        MessageSender.SYSTEM -> SpatialPalette.TextSecondary
    }
    val senderLabel = msg.sender.label.resolve()
    Column(
        modifier = Modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(10.dp))
            .background(SpatialPalette.GlassCardBg)
            .padding(horizontal = 12.dp, vertical = 8.dp)
    ) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.SpaceBetween
        ) {
            Text(
                text = if (msg.isVoiceOrigin) stringResource(R.string.ui_sender_by_voice, senderLabel) else senderLabel,
                fontSize = 14.sp,
                fontWeight = FontWeight.Bold,
                color = tagColor
            )
            Text(
                text = msg.timestampLabel,
                fontSize = 14.sp,
                color = SpatialPalette.TextMuted
            )
        }
        Spacer(Modifier.height(4.dp))
        Text(
            text = msg.content.resolve(),
            fontSize = 17.sp,
            color = SpatialPalette.TextPrimary
        )
    }
}
