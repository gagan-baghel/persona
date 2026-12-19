package persona.spatialcockpit.ui.components

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import persona.spatialcockpit.R
import persona.spatialcockpit.domain.model.AgentStatus
import persona.spatialcockpit.domain.model.ConfirmationDecision
import persona.spatialcockpit.domain.model.PendingConfirmation
import persona.spatialcockpit.domain.model.RiskLevel
import com.pico.spatial.core.math.Color4
import com.pico.spatial.ui.design.Badge
import com.pico.spatial.ui.design.BadgeDefaults
import com.pico.spatial.ui.design.Button
import com.pico.spatial.ui.design.ButtonDefaults
import com.pico.spatial.ui.design.Icon
import com.pico.spatial.ui.design.Text
import com.pico.spatial.ui.foundation.hover.spatialHoverEffect

/**
 * Colours and sizes for dark glass panels read at about 1.75 m in a headset.
 *
 * Every text colour here keeps a WCAG AA contrast of at least 4.5:1 on the glass backgrounds (including the blue
 * confirmation tint), and every filled button keeps 4.5:1 between its label and its fill.
 */
object SpatialPalette {
    // Web Overview dark tokens. The page stays translucent; inner surfaces bound passthrough contrast.
    val DeepSpaceBg = Color(0xF2111113)
    val GlassCardBg = Color(0xF5161618)
    val GlassCardElevated = Color(0xFF1E1E21)
    val GlassBorder = Color(0xFF353539)
    val Inset = Color(0xFF101012)

    val Working = Color(0xFFF0A66C)
    val NeedsYou = Color(0xFF63ADFF)
    val NeedsYouBg = Color(0x160A84FF)
    val EmeraldCompleted = Color(0xFF67D894)
    val CoralFailed = Color(0xFFFF929A)
    val AccentInk = Color(0xFF7EC0FF)
    val GazeHighlight = Color(0xFF3D9AFF)
    val Attention = Color(0xFFF2BB6B)
    val TextPrimary = Color(0xFFF5F5F7)
    val TextSecondary = Color(0xFFA3A3AB)
    val TextMuted = Color(0xFF92929B)
    val InkOnBright = Color(0xFF111113)
    val PrimaryFill = Color(0xFF0160C2)
    val NeutralFill = Color(0xFF252529)
    val NeutralStrongFill = Color(0xFF505059)
    const val TONAL_ALPHA = 0.10f

    /** Interaction sizes from the repository's PICO guidance (gaze + pinch at about 1.75 m). */
    val HitMin = 60.dp
    val DestructiveGap = 24.dp

    fun statusColor(status: AgentStatus): Color = when (status) {
        AgentStatus.RUNNING -> Working
        AgentStatus.WAITING_CONFIRMATION -> NeedsYou
        AgentStatus.COMPLETED -> EmeraldCompleted
        AgentStatus.FAILED -> CoralFailed
    }

    // PBR inputs are linear, while Compose and the Web palette use sRGB.
    fun statusColor4(status: AgentStatus): Color4 {
        val linear = statusColor(status).convert(androidx.compose.ui.graphics.colorspace.ColorSpaces.LinearSrgb)
        // A small neutral reflection keeps the shadow side legible against a dark room.
        fun satin(channel: Float) = 0.085f + 0.915f * channel
        return Color4(satin(linear.red), satin(linear.green), satin(linear.blue), 1f)
    }

    fun riskColor(risk: RiskLevel): Color = when (risk) {
        RiskLevel.LOW -> AccentInk
        RiskLevel.MEDIUM -> Attention
        RiskLevel.HIGH -> CoralFailed
    }
}

/** A tinted button: [accent] at [SpatialPalette.TONAL_ALPHA] behind a label in [content]. */
@Composable
fun tonalButtonColors(accent: Color, content: Color = accent) = ButtonDefaults.buttonColors(
    containerColor = accent.copy(alpha = SpatialPalette.TONAL_ALPHA),
    contentColor = content
)

/**
 * Buttons on the system Toolbar: its glass is light, so a translucent tonal fill leaves an accent label unreadable
 * (about 1.5:1 measured on the emulator). An opaque slate fill keeps every accent label above 4.5:1.
 */
@Composable
fun toolbarButtonColors(accent: Color) = ButtonDefaults.buttonColors(
    containerColor = SpatialPalette.NeutralFill,
    contentColor = accent
)

@Composable
fun StatusOrbDot(status: AgentStatus, modifier: Modifier = Modifier) {
    val color = SpatialPalette.statusColor(status)
    Box(
        modifier = modifier
            .size(14.dp)
            .clip(CircleShape)
            .background(color)
    )
}

@Composable
fun StatusPillBadge(status: AgentStatus) {
    val color = SpatialPalette.statusColor(status)
    Badge(
        badgeColor = BadgeDefaults.badgeColors(
            backgroundColor = SpatialPalette.statusColor(status).copy(alpha = SpatialPalette.TONAL_ALPHA),
            contentColor = color
        ),
        radius = 14.dp,
        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp)
    ) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            StatusOrbDot(status = status, modifier = Modifier.size(10.dp))
            Spacer(Modifier.width(6.dp))
            Text(
                text = status.label.resolve(),
                fontSize = 14.sp,
                fontWeight = FontWeight.SemiBold,
                color = color
            )
        }
    }
}

@Composable
fun ConfirmationActionCard(
    confirmation: PendingConfirmation,
    isGazed: Boolean,
    onDecision: (ConfirmationDecision) -> Unit,
    onFocusGaze: () -> Unit,
    modifier: Modifier = Modifier,
    /** For the 360 dp Needs You subwindow: no button icons and no pinch hint, so both labels fit on one line. */
    compact: Boolean = false
) {
    val borderCol = if (isGazed) SpatialPalette.GazeHighlight else SpatialPalette.GlassBorder
    Column(
        modifier = modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(14.dp))
            .background(SpatialPalette.NeedsYouBg)
            .border(if (isGazed) 2.dp else 1.dp, borderCol, RoundedCornerShape(14.dp))
            .padding(horizontal = 16.dp, vertical = 10.dp)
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
                Icon(
                    painter = painterResource(R.drawable.ic_alert),
                    contentDescription = null,
                    tint = SpatialPalette.NeedsYou,
                    modifier = Modifier.size(20.dp)
                )
                Spacer(Modifier.width(8.dp))
                Text(
                    text = stringResource(
                        R.string.ui_joined_pair,
                        confirmation.agentName,
                        confirmation.direction.resolve()
                    ),
                    fontSize = 17.sp,
                    fontWeight = FontWeight.Bold,
                    color = SpatialPalette.NeedsYou
                )
            }
            Spacer(Modifier.width(12.dp))
            Text(
                text = stringResource(
                    R.string.ui_waiting_seconds_risk,
                    confirmation.waitingSeconds,
                    confirmation.riskLevel.label.resolve()
                ),
                fontSize = 14.sp,
                fontWeight = FontWeight.Medium,
                color = SpatialPalette.riskColor(confirmation.riskLevel)
            )
        }

        Spacer(Modifier.height(8.dp))
        Text(
            text = confirmation.title.resolve(),
            fontSize = 17.sp,
            fontWeight = FontWeight.SemiBold,
            color = SpatialPalette.TextPrimary
        )
        Spacer(Modifier.height(6.dp))
        Box(
            modifier = Modifier
                .fillMaxWidth()
                .clip(RoundedCornerShape(10.dp))
                .background(SpatialPalette.Inset)
                .padding(horizontal = 12.dp, vertical = 8.dp)
        ) {
            // The exact command is shown verbatim, never translated.
            Text(
                text = confirmation.commandPreview,
                fontSize = 15.sp,
                color = SpatialPalette.AccentInk
            )
        }
        Spacer(Modifier.height(6.dp))
        Text(
            text = confirmation.impactSummary.resolve(),
            fontSize = 15.sp,
            color = SpatialPalette.TextSecondary
        )

        Spacer(Modifier.height(8.dp))
        // One filled call to action (approve); reject is tinted and kept DestructiveGap away from it.
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(SpatialPalette.DestructiveGap),
            verticalAlignment = Alignment.CenterVertically
        ) {
            Button(
                modifier = Modifier
                    .weight(1f)
                    .heightIn(min = SpatialPalette.HitMin)
                    .spatialHoverEffect()
                    .testTag("approve_${confirmation.agentId}"),
                colors = ButtonDefaults.buttonColors(
                    containerColor = SpatialPalette.EmeraldCompleted,
                    contentColor = SpatialPalette.InkOnBright
                ),
                onClick = { onDecision(ConfirmationDecision.APPROVE) }
            ) {
                if (!compact) {
                    Icon(
                        painter = painterResource(R.drawable.ic_check),
                        contentDescription = null,
                        tint = SpatialPalette.InkOnBright,
                        modifier = Modifier.size(20.dp)
                    )
                    Spacer(Modifier.width(8.dp))
                }
                Text(stringResource(R.string.ui_approve), fontSize = 17.sp, fontWeight = FontWeight.Bold)
            }

            Button(
                modifier = Modifier
                    .weight(1f)
                    .heightIn(min = SpatialPalette.HitMin)
                    .spatialHoverEffect()
                    .testTag("reject_${confirmation.agentId}"),
                colors = tonalButtonColors(SpatialPalette.CoralFailed),
                onClick = { onDecision(ConfirmationDecision.REJECT) }
            ) {
                if (!compact) {
                    Icon(
                        painter = painterResource(R.drawable.ic_close),
                        contentDescription = null,
                        tint = SpatialPalette.CoralFailed,
                        modifier = Modifier.size(20.dp)
                    )
                    Spacer(Modifier.width(8.dp))
                }
                Text(stringResource(R.string.ui_reject), fontSize = 17.sp, fontWeight = FontWeight.Bold)
            }
        }

        Spacer(Modifier.height(6.dp))
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(12.dp),
            verticalAlignment = Alignment.CenterVertically
        ) {
            if (compact) {
                Spacer(Modifier.weight(1f))
            } else {
                Text(
                    text = stringResource(R.string.ui_pinch_hint),
                    fontSize = 14.sp,
                    color = SpatialPalette.TextSecondary,
                    modifier = Modifier.weight(1f)
                )
            }
            Box(
                modifier = Modifier
                    .heightIn(min = SpatialPalette.HitMin)
                    .clip(RoundedCornerShape(12.dp))
                    .background(
                        if (isGazed) SpatialPalette.AccentInk.copy(alpha = 0.28f)
                        else SpatialPalette.NeutralStrongFill
                    )
                    .spatialHoverEffect()
                    .clickable(role = Role.Button) { onFocusGaze() }
                    .padding(horizontal = 16.dp),
                contentAlignment = Alignment.Center
            ) {
                Text(
                    text = stringResource(if (isGazed) R.string.ui_gaze_locked else R.string.ui_look_at_agent),
                    fontSize = 16.sp,
                    fontWeight = FontWeight.SemiBold,
                    // Primary text on both fills: blue on the blue tint drops to about 3:1.
                    color = SpatialPalette.TextPrimary
                )
            }
        }
    }
}
