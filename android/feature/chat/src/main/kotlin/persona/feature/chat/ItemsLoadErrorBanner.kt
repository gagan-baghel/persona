package persona.feature.chat

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import persona.core.contracts.api.ChatSnapshot
import persona.core.contracts.api.ItemsErrorKind
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JIcon
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons

/** True when the pinned `/items` error banner should be shown at the top of the viewport (empty or unanchored). */
internal fun ChatSnapshot.showsItemsErrorBanner(): Boolean =
    pageError != null && (items.isEmpty() || !anchored)

/**
 * Lightweight pinned notice shown at the top of the chat viewport when `GET /items` times out or fails while
 * history is empty or unanchored (#22336). Never hidden behind `assistant_feed` cards.
 */
@Composable
internal fun ItemsLoadErrorBanner(
    kind: ItemsErrorKind?,
    autoRetryPending: Boolean,
    retrying: Boolean,
    onRetry: () -> Unit,
    modifier: Modifier = Modifier,
    unavailableMessage: String? = null,
) {
    val palette = PersonaTheme.palette
    val headline = when (kind) {
        ItemsErrorKind.Timeout -> stringResource(R.string.chat_items_error_timeout)
        ItemsErrorKind.Unavailable -> unavailableMessage?.takeIf(String::isNotBlank)
            ?: stringResource(R.string.chat_items_error_unavailable)
        ItemsErrorKind.Failed, null -> stringResource(R.string.chat_items_error_failed)
    }
    val shape = RoundedCornerShape(Tokens.Radius.card)
    Row(
        modifier = modifier
            .fillMaxWidth()
            .clip(shape)
            .background(palette.surface)
            .border(Tokens.Size.hairline, palette.line, shape)
            .padding(horizontal = Tokens.Space.m, vertical = Tokens.Space.s)
            .testTag("chat.items-error-banner"),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        JIcon(
            icon = PersonaIcons.errorFilled,
            contentDescription = null,
            size = Tokens.Size.markS,
            tint = palette.cautionText,
        )
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
            Text(headline, style = PersonaTheme.type.callout, color = palette.ink)
            if (autoRetryPending && !retrying) {
                Text(
                    text = stringResource(R.string.chat_items_error_retrying_auto),
                    style = PersonaTheme.type.caption,
                    color = palette.ink2,
                    modifier = Modifier.testTag("chat.items-error-auto-retry"),
                )
            }
        }
        JButton(
            text = stringResource(R.string.chat_items_error_retry),
            onClick = onRetry,
            modifier = Modifier.testTag("chat.items-error-retry"),
            kind = JButtonKind.Secondary,
            size = JButtonSize.Small,
            enabled = !retrying,
            loading = retrying,
        )
    }
}
