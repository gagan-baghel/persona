package persona.feature.chat

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import persona.core.designsystem.JTextButton
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.core.domain.lines.ChatLine
import persona.core.domain.lines.EmptyResponseGuards

internal const val EMPTY_RESPONSE_ROW_TAG = "empty-response-row"

private val viewFeedbackRe = Regex("""<persona-view-errors\b[^>]*>[\s\S]*?</persona-view-errors>\s*""")

internal fun cleanRetryText(raw: String?): String {
    val text = raw.orEmpty()
    return (if (text.contains("<persona-view-errors")) viewFeedbackRe.replace(text, "") else text).trim()
}

/**
 * Whether [EmptyResponseRow] may offer Retry for a settled unanswered turn (web `emptyAction`, #14014 / #17298 / #17708):
 * suppressed while read-only, unable to send, working/sending, waiting on the user, in unknown runtime state, compacting,
 * streaming, stopped, or ended/replaced.
 */
internal fun canRetryEmptyResponse(
    readOnly: Boolean,
    canSend: Boolean,
    pending: Boolean,
    guards: EmptyResponseGuards,
    stoppedAgent: Boolean,
    ended: Boolean,
    replaced: Boolean,
): Boolean = !readOnly && canSend && !pending && !guards.suppressesLatest && !stoppedAgent && !ended && !replaced

/**
 * Only the trailing [ChatLine.EmptyResponse] may offer Retry (matching web `ChatView.tsx` `line.id === lastLine?.id`):
 * historical empty turns never expose Retry so users cannot resend an old prompt out of order.
 */
internal fun emptyRetryLine(lines: List<ChatLine>, canRetry: Boolean): String? =
    if (!canRetry) null else (lines.lastOrNull() as? ChatLine.EmptyResponse)?.id

/**
 * Fallback row rendered when a user turn settled with no assistant reply text (web `EmptyResponse.tsx`, #14014).
 * Reuses the chat page's existing send/retry callback via [LocalChatRowActions] and recovers truncated user messages
 * through [ChatRowActions.fullText].
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun EmptyResponseRow(line: ChatLine.EmptyResponse) {
    val actions = LocalChatRowActions.current
    val onRetryEmpty = actions?.takeIf { it.emptyRetryLineId == line.id }?.onRetryEmpty
    val scope = rememberCoroutineScope()
    var busy by remember(line.id) { mutableStateOf(false) }
    var failed by remember(line.id) { mutableStateOf(false) }

    FlowRow(
        modifier = Modifier
            .fillMaxWidth()
            .padding(vertical = Tokens.Space.xs)
            .testTag(EMPTY_RESPONSE_ROW_TAG),
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
        itemVerticalAlignment = Alignment.CenterVertically,
    ) {
        Text(
            text = stringResource(
                if (failed) R.string.chat_empty_response_recover_failed else R.string.chat_empty_response_no_response,
            ),
            style = PersonaTheme.type.callout,
            color = PersonaTheme.palette.ink2,
            modifier = Modifier.semantics { liveRegion = LiveRegionMode.Polite },
        )
        if (onRetryEmpty != null) {
            JTextButton(
                text = stringResource(R.string.chat_empty_response_retry),
                onClick = {
                    if (busy) return@JTextButton
                    val item = line.user.item
                    if (item.fullSize == null) {
                        val payload = cleanRetryText(item.text)
                        if (payload.isEmpty()) {
                            failed = true
                        } else {
                            failed = false
                            onRetryEmpty(payload)
                        }
                    } else {
                        busy = true
                        failed = false
                        scope.launch {
                            try {
                                val whole = cleanRetryText(actions.fullText(item))
                                if (whole.isEmpty()) failed = true else onRetryEmpty(whole)
                            } catch (cancelled: CancellationException) {
                                throw cancelled
                            } catch (_: Exception) {
                                failed = true
                            } finally {
                                busy = false
                            }
                        }
                    }
                },
                icon = PersonaIcons.retry,
                enabled = !busy,
                loading = busy,
            )
        }
    }
}
