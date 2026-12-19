package persona.module.voice

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import kotlinx.coroutines.delay
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JIcon
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons

/** After this delay, the dialing subtitle reassures the user that opening the conversation is still running. */
internal const val VOICE_DIALING_SLOW_MS = 8_000L

/**
 * Inline "Calling…" bar shown directly above the new-chat composer while a call's conversation is opening
 * (docs/assistant/voice.md §6.14, aligned with web `VoiceDialing.tsx`).
 */
@Composable
internal fun VoiceDialingBar(
    dialing: VoiceDialingState,
    onCancel: () -> Unit,
    modifier: Modifier = Modifier,
    nowMs: () -> Long = System::currentTimeMillis,
) {
    val palette = PersonaTheme.palette
    var slow by remember(dialing.id, dialing.sinceMs) {
        mutableStateOf(nowMs() - dialing.sinceMs >= VOICE_DIALING_SLOW_MS)
    }
    LaunchedEffect(dialing.id, dialing.sinceMs) {
        val left = VOICE_DIALING_SLOW_MS - (nowMs() - dialing.sinceMs)
        if (left <= 0L) {
            slow = true
        } else {
            delay(left)
            slow = true
        }
    }
    val shape = PersonaTheme.shapes.cardShape
    Row(
        modifier = modifier
            .fillMaxWidth()
            .testTag("voice-dialing-bar")
            .clip(shape)
            .background(palette.surfaceOpaque)
            .border(Tokens.Size.line, palette.line, shape)
            .padding(Tokens.Space.sm),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        Box(
            modifier = Modifier
                .size(Tokens.Size.slimBar)
                .clip(CircleShape)
                .background(palette.working.tint),
            contentAlignment = Alignment.Center,
        ) {
            JIcon(
                icon = PersonaIcons.voiceChannel,
                contentDescription = null,
                size = Tokens.Size.iconXS,
                tint = palette.working.dot,
            )
        }
        Column(
            modifier = Modifier
                .weight(1f)
                .testTag("voice-dialing-status")
                .semantics(mergeDescendants = true) { liveRegion = LiveRegionMode.Polite },
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
        ) {
            Text(
                text = stringResource(R.string.voice_dialing_title),
                style = PersonaTheme.type.headline,
                color = palette.ink,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
            Text(
                text = stringResource(if (slow) R.string.voice_dialing_slow else R.string.voice_dialing_opening),
                style = PersonaTheme.type.caption,
                color = palette.ink2,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
        }
        JButton(
            text = stringResource(R.string.voice_dialing_cancel),
            onClick = onCancel,
            modifier = Modifier.testTag("voice-dialing-cancel"),
            kind = JButtonKind.Destructive,
            size = JButtonSize.Small,
            icon = PersonaIcons.voiceEnd,
        )
    }
}
