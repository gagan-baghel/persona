package persona.feature.chat

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.defaultMinSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import kotlinx.coroutines.delay
import persona.core.contracts.Hello
import persona.core.contracts.Item
import persona.core.contracts.LiveEvent
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.SessionLive
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.HubConnection
import persona.core.designsystem.JIcon
import persona.core.designsystem.JSheet
import persona.core.designsystem.LocalAppStyleStore
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.resolve
import persona.core.domain.SessionTokenRateCache
import persona.core.domain.TokenRate
import persona.core.domain.sort.isForegroundWorking
import persona.core.domain.workTime

/**
 * Live and latest-turn token generation speed (`tok/s`) pill above the chat composer and its tap-to-open detail sheet
 * (#26174), aligned with Web's `RunningStatusBar` + `RunningSpeedCard`:
 * - Agent sessions show it by default whenever a valid speed measurement exists.
 * - Assistant chats keep a minimal default and show it only when the user enables `assistantTokenSpeed` in Appearance.
 * - When no valid speed measurement exists (or the hub is offline), nothing renders (zero height, zero flicker).
 */
@Composable
internal fun ChatRunningSpeedRow(
    key: SessionKey,
    session: Session?,
    renderStyle: ChatRenderStyle,
    historyOnly: Boolean,
    readOnly: Boolean,
    agentChat: Boolean,
    machineOnline: Boolean?,
    streaming: Boolean,
    connectionState: ConnectionState?,
    hubConnection: HubConnection?,
    lastUserId: String?,
    items: List<Item>,
    recordedTurnDurations: Map<String, Long>,
    turnDurationSeconds: Long?,
    withdrawnTail: Boolean = false,
) {
    val isAssistant = renderStyle == ChatRenderStyle.Assistant
    val assistantTpsEnabled = LocalAppStyleStore.current?.assistantTokenSpeed?.collectAsState()?.value == true
    if (historyOnly || readOnly || (isAssistant && !assistantTpsEnabled)) return

    val machineOffline = agentChat && machineOnline == false
    val working = !withdrawnTail && (session?.isForegroundWorking == true || streaming) && !machineOffline
    val offline = (connectionState != null && connectionState != ConnectionState.Online) || machineOffline
    val turnKey = session?.stateSince ?: lastUserId

    val breakdown = rememberSessionSpeedBreakdown(
        key = key,
        connection = hubConnection,
        turnKey = turnKey,
        working = working,
        offline = offline,
        items = items,
        recordedTurnDurations = recordedTurnDurations,
        turnDurationSeconds = turnDurationSeconds,
    ) ?: return

    ChatRunningSpeedBar(breakdown = breakdown)
}

@Composable
internal fun rememberSessionSpeedBreakdown(
    key: SessionKey,
    connection: HubConnection?,
    turnKey: String?,
    working: Boolean,
    offline: Boolean,
    items: List<Item>,
    recordedTurnDurations: Map<String, Long> = emptyMap(),
    turnDurationSeconds: Long? = null,
    clockMillis: () -> Long = System::currentTimeMillis,
): TokenRate.SpeedBreakdown? {
    var live by remember(key) { mutableStateOf<SessionLive?>(null) }
    var liveReceivedAtMs by remember(key) { mutableLongStateOf(0L) }
    var history by remember(key) { mutableStateOf(SessionTokenRateCache.load(key) ?: TokenRate.RateHistory()) }
    var nowMs by remember(key) { mutableLongStateOf(clockMillis()) }
    val currentTurnKey by rememberUpdatedState(turnKey)
    val currentWorking by rememberUpdatedState(working)
    val currentOffline by rememberUpdatedState(offline)
    val currentClockMillis by rememberUpdatedState(clockMillis)

    LaunchedEffect(key, working, offline, turnKey) {
        if (!working || offline || turnKey == null) return@LaunchedEffect
        val currentNow = currentClockMillis()
        nowMs = currentNow
        if (history.turn != null && history.turn != turnKey) {
            live = null
            liveReceivedAtMs = 0L
        }
        val updated = TokenRate.recordTokens(
            history = history,
            turn = turnKey,
            tokens = null,
            atMs = currentNow,
            nowMs = currentNow,
        )
        if (updated != history) {
            history = updated
            SessionTokenRateCache.save(key, updated)
        }
    }

    LaunchedEffect(key, connection) {
        if (connection == null) return@LaunchedEffect
        connection.events.collect { event ->
            when (event) {
                is Hello -> if (event.resumed != true) {
                    live = null
                    liveReceivedAtMs = 0L
                }
                is LiveEvent -> if (event.sessionKey == key) {
                    val currentNow = currentClockMillis()
                    nowMs = currentNow
                    val incoming = event.live
                    if (incoming == null) {
                        live = null
                        liveReceivedAtMs = 0L
                    } else if (currentWorking && !currentOffline) {
                        live = incoming
                        liveReceivedAtMs = currentNow
                        val readingAt = TokenRate.parseLiveReadingAtMs(incoming.at, currentNow)
                        val updated = TokenRate.recordTokens(
                            history = history,
                            turn = currentTurnKey,
                            tokens = incoming.tokensDown,
                            atMs = readingAt,
                            nowMs = currentNow,
                            paused = incoming.paused,
                        )
                        if (updated != history) {
                            history = updated
                            SessionTokenRateCache.save(key, updated)
                        }
                    }
                }
                else -> Unit
            }
        }
    }

    LaunchedEffect(key, working, offline, liveReceivedAtMs) {
        if (!working || offline) {
            nowMs = currentClockMillis()
            return@LaunchedEffect
        }
        while (true) {
            delay(1_000L)
            val tick = currentClockMillis()
            nowMs = tick
            if (live != null && liveReceivedAtMs > 0L && tick - liveReceivedAtMs >= TokenRate.LIVE_STALE_MS) {
                live = null
            }
        }
    }

    val activeLive = live?.takeIf { liveReceivedAtMs <= 0L || nowMs - liveReceivedAtMs < TokenRate.LIVE_STALE_MS }
    return remember(history, activeLive, working, offline, nowMs, items, recordedTurnDurations, turnDurationSeconds) {
        TokenRate.resolveSpeedBreakdown(
            history = history,
            live = activeLive,
            working = working,
            paused = activeLive?.paused == true,
            offline = offline,
            nowMs = nowMs,
            elapsedSeconds = activeLive?.elapsedSeconds?.toLong() ?: turnDurationSeconds,
            items = items,
            recordedTurnDurationsSeconds = recordedTurnDurations,
        )
    }
}

@Composable
internal fun ChatRunningSpeedBar(
    breakdown: TokenRate.SpeedBreakdown,
    modifier: Modifier = Modifier,
) {
    var sheetOpen by rememberSaveable { mutableStateOf(false) }
    val palette = PersonaTheme.palette
    val resources = LocalResources.current
    val rateFormatted = remember(breakdown.rate) { TokenRate.formatTokenRate(breakdown.rate) }
    if (rateFormatted.isEmpty()) return

    val durationText = remember(breakdown.live, breakdown.elapsedSeconds, resources) {
        val elapsed = breakdown.elapsedSeconds
        if (breakdown.live && elapsed != null && elapsed > 0L) {
            workTime(elapsed).resolve(resources)
        } else {
            null
        }
    }
    val pillLabel = if (durationText != null) {
        stringResource(R.string.chat_running_speed_pill_timed, durationText, rateFormatted)
    } else {
        stringResource(R.string.chat_running_speed_rate, rateFormatted)
    }
    val a11yDescription = stringResource(R.string.chat_running_speed_pill_a11y, rateFormatted)
    val tabularStyle = PersonaTheme.type.micro.copy(fontFeatureSettings = "tnum")
    val pillShape = RoundedCornerShape(PersonaTheme.shapes.chip)

    Row(
        modifier = modifier
            .fillMaxWidth()
            .padding(horizontal = Tokens.Space.m, vertical = Tokens.Space.xxs),
        horizontalArrangement = Arrangement.End,
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Row(
            modifier = Modifier
                .defaultMinSize(minHeight = Tokens.Size.wellXS)
                .clip(pillShape)
                .background(palette.surfaceOpaque)
                .border(Tokens.Size.hairline, palette.line, pillShape)
                .clickable(role = Role.Button) { sheetOpen = true }
                .semantics { contentDescription = a11yDescription }
                .padding(horizontal = Tokens.Space.sm, vertical = Tokens.Space.xs)
                .testTag("chat-running-speed-pill"),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            JIcon(
                icon = PersonaIcons.diagnostics,
                contentDescription = null,
                size = Tokens.Size.markXS,
                tint = if (breakdown.live) palette.accent else palette.ink3,
                decorative = true,
            )
            Text(
                text = pillLabel,
                style = tabularStyle,
                color = if (breakdown.live) palette.ink else palette.ink2,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
        }
    }

    if (sheetOpen) {
        ChatRunningSpeedSheet(
            breakdown = breakdown,
            onDismiss = { sheetOpen = false },
        )
    }
}

@Composable
internal fun ChatRunningSpeedSheet(
    breakdown: TokenRate.SpeedBreakdown,
    onDismiss: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val resources = LocalResources.current
    val unavailable = stringResource(R.string.chat_running_speed_unavailable)
    val rateFormatted = TokenRate.formatTokenRate(breakdown.rate).ifEmpty { unavailable }
    val avgFormatted = breakdown.average?.let {
        stringResource(R.string.chat_running_speed_rate, TokenRate.formatTokenRate(it))
    } ?: unavailable
    val peakFormatted = breakdown.peak?.let {
        stringResource(R.string.chat_running_speed_rate, TokenRate.formatTokenRate(it))
    } ?: unavailable
    val outputFormatted = if (breakdown.outputTokens > 0) {
        stringResource(R.string.chat_running_speed_tokens, TokenRate.formatCompactTokenCount(breakdown.outputTokens))
    } else {
        unavailable
    }
    val durationFormatted = breakdown.elapsedSeconds?.takeIf { it > 0L }?.let {
        workTime(it).resolve(resources)
    } ?: unavailable

    JSheet(
        onDismiss = onDismiss,
        modifier = Modifier.testTag("chat-running-speed-sheet"),
        title = stringResource(R.string.chat_running_speed_sheet_title),
        scrollable = true,
    ) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.SpaceBetween,
        ) {
            Column(modifier = Modifier.weight(1f)) {
                Text(
                    text = stringResource(
                        if (breakdown.live) R.string.chat_running_speed_latest else R.string.chat_running_speed_latest_turn,
                    ),
                    style = PersonaTheme.type.caption,
                    color = palette.ink2,
                )
                Spacer(Modifier.height(Tokens.Space.xxs))
                Row(
                    verticalAlignment = Alignment.Bottom,
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                ) {
                    Text(
                        text = rateFormatted,
                        style = PersonaTheme.type.number.copy(fontFeatureSettings = "tnum"),
                        color = palette.ink,
                        modifier = Modifier.testTag("chat-running-speed-latest"),
                    )
                    Text(
                        text = stringResource(R.string.chat_running_speed_unit),
                        style = PersonaTheme.type.caption,
                        color = palette.ink2,
                        modifier = Modifier.padding(bottom = Tokens.Space.xs),
                    )
                }
            }
            Spacer(Modifier.width(Tokens.Space.m))
            RunningSpeedSparkline(samples = breakdown.samples)
        }

        Spacer(Modifier.height(Tokens.Space.l))

        val cardShape = RoundedCornerShape(PersonaTheme.shapes.card)
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .clip(cardShape)
                .background(palette.sunken)
                .border(Tokens.Size.hairline, palette.line, cardShape)
                .padding(Tokens.Space.m),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.m),
            ) {
                SpeedMetricCell(
                    label = stringResource(R.string.chat_running_speed_average),
                    value = avgFormatted,
                    tag = "chat-running-speed-average",
                    modifier = Modifier.weight(1f),
                )
                SpeedMetricCell(
                    label = stringResource(R.string.chat_running_speed_output),
                    value = outputFormatted,
                    tag = "chat-running-speed-output",
                    modifier = Modifier.weight(1f),
                )
            }
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.m),
            ) {
                SpeedMetricCell(
                    label = stringResource(R.string.chat_running_speed_peak),
                    value = peakFormatted,
                    tag = "chat-running-speed-peak",
                    modifier = Modifier.weight(1f),
                )
                SpeedMetricCell(
                    label = stringResource(R.string.chat_running_speed_duration),
                    value = durationFormatted,
                    tag = "chat-running-speed-duration",
                    modifier = Modifier.weight(1f),
                )
            }
        }

        if (breakdown.recentTurns.size >= 2) {
            Spacer(Modifier.height(Tokens.Space.l))
            RunningSpeedRecentTurns(turns = breakdown.recentTurns)
        }
    }
}

@Composable
private fun SpeedMetricCell(
    label: String,
    value: String,
    tag: String,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    Column(modifier = modifier, verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
        Text(
            text = label,
            style = PersonaTheme.type.caption,
            color = palette.ink3,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
        Text(
            text = value,
            style = PersonaTheme.type.bodyStrong.copy(fontFeatureSettings = "tnum"),
            color = palette.ink,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
            modifier = Modifier.testTag(tag),
        )
    }
}

@Composable
private fun RunningSpeedSparkline(
    samples: List<TokenRate.RateSample>,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    val chartDescription = stringResource(R.string.chat_running_speed_chart_a11y)
    val lineColor = palette.accent
    val fillColor = palette.accent.copy(alpha = 0.14f)
    val baselineColor = palette.line

    Canvas(
        modifier = modifier
            .width(Tokens.Size.box120)
            .height(Tokens.Size.slimBar)
            .semantics { contentDescription = chartDescription }
            .testTag("chat-running-speed-sparkline"),
    ) {
        val padX = Tokens.Space.xs.toPx()
        val padY = Tokens.Space.xs.toPx()
        val bottomY = (size.height - padY).coerceAtLeast(padY)
        val rightX = (size.width - padX).coerceAtLeast(padX)
        val plotW = (rightX - padX).coerceAtLeast(1f)
        val plotH = (bottomY - padY).coerceAtLeast(1f)
        val strokePx = Tokens.Size.lineMedium.toPx()

        drawLine(
            color = baselineColor,
            start = Offset(padX, bottomY),
            end = Offset(rightX, bottomY),
            strokeWidth = Tokens.Size.line.toPx(),
        )

        if (samples.isEmpty()) return@Canvas
        val firstDuration = samples.first().durationMs
        val span = (samples.last().durationMs - firstDuration).coerceAtLeast(0L)
        val ceiling = samples.maxOf { it.rate }.coerceAtLeast(1.0)
        val points = samples.map { s ->
            val x = if (span > 0L) {
                padX + ((s.durationMs - firstDuration).toFloat() / span.toFloat()) * plotW
            } else {
                rightX
            }
            val y = bottomY - ((s.rate / ceiling).toFloat().coerceIn(0f, 1f) * plotH)
            Offset(x, y)
        }

        if (points.size > 1) {
            val linePath = Path().apply {
                moveTo(points.first().x, points.first().y)
                for (i in 1 until points.size) {
                    lineTo(points[i].x, points[i].y)
                }
            }
            val areaPath = Path().apply {
                addPath(linePath)
                lineTo(points.last().x, bottomY)
                lineTo(points.first().x, bottomY)
                close()
            }
            drawPath(path = areaPath, color = fillColor)
            drawPath(
                path = linePath,
                color = lineColor,
                style = Stroke(width = strokePx, cap = StrokeCap.Round, join = StrokeJoin.Round),
            )
        }

        drawCircle(
            color = lineColor,
            radius = Tokens.Size.bar.toPx(),
            center = points.last(),
        )
    }
}

@Composable
private fun RunningSpeedRecentTurns(turns: List<TokenRate.TurnSpeedPoint>) {
    val palette = PersonaTheme.palette
    val resources = LocalResources.current
    val tabularBody = PersonaTheme.type.micro.copy(fontFeatureSettings = "tnum")

    Column(
        modifier = Modifier
            .fillMaxWidth()
            .testTag("chat-running-speed-recent-turns"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        Text(
            text = stringResource(R.string.chat_running_speed_recent_turns),
            style = PersonaTheme.type.caption,
            color = palette.ink3,
        )
        val cardShape = RoundedCornerShape(PersonaTheme.shapes.card)
        Box(
            modifier = Modifier
                .fillMaxWidth()
                .clip(cardShape)
                .background(palette.sunken)
                .border(Tokens.Size.hairline, palette.line, cardShape)
                .padding(horizontal = Tokens.Space.m, vertical = Tokens.Space.s),
        ) {
            Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                turns.forEach { turn ->
                    val secs = (turn.durationMs / 1_000L).coerceAtLeast(1L)
                    val meta = stringResource(
                        R.string.chat_running_speed_turn_meta,
                        TokenRate.formatCompactTokenCount(turn.outputTokens),
                        workTime(secs).resolve(resources),
                    )
                    val rate = stringResource(
                        R.string.chat_running_speed_rate,
                        TokenRate.formatTokenRate(turn.rate),
                    )
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.SpaceBetween,
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Text(
                            text = stringResource(R.string.chat_running_speed_turn_label, turn.turnNumber),
                            style = PersonaTheme.type.caption,
                            color = palette.ink2,
                        )
                        Row(
                            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Text(text = meta, style = tabularBody, color = palette.ink3)
                            Text(text = rate, style = tabularBody, color = palette.ink)
                        }
                    }
                }
            }
        }
    }
}
