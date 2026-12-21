package persona.feature.chat

import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import kotlinx.coroutines.flow.distinctUntilChanged
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ChatActions
import persona.core.domain.lines.ChatLine
import persona.core.domain.lines.ChatTurn

/**
 * Owns one [QuestionReadsSynchronizer] per [ChatActions] binding (hub scope) above `ChatPage`'s session key,
 * so switching conversations isolates books cleanly while reopening a conversation retains unsent marks for retry.
 */
@Composable
internal fun rememberChatQuestionReads(actions: ChatActions?): QuestionReadsSynchronizer? {
    val scope = rememberCoroutineScope()
    return remember(actions, scope) {
        actions?.let { QuestionReadsSynchronizer(scope, it.asQuestionReadsTransport()) }
    }
}

/**
 * Observes already laid-out `LazyListState.layoutInfo.visibleItemsInfo` and jump-to-answer callbacks for one
 * conversation opening, reporting completed answers that meet the 50% visibility rule while foreground/active.
 * Returns a callback to invoke whenever explicit navigation jumps to a row key.
 */
@Composable
internal fun rememberChatQuestionReadsEffect(
    key: SessionKey,
    synchronizer: QuestionReadsSynchronizer?,
    turns: List<ChatTurn>,
    lines: List<ChatLine>,
    liveTurnId: String?,
    live: Boolean,
    streamingItemIds: Set<String>,
    liveAnswerId: String?,
    canonicalItemIds: Map<String, String>,
    list: LazyListState,
    virtualReplies: VirtualChatReplies,
    conversationActive: Boolean,
    canObserveLayout: Boolean,
): (String) -> Unit {
    val index = remember(turns, lines, liveTurnId, live, streamingItemIds, liveAnswerId, canonicalItemIds) {
        questionReadTargets(
            turns = turns,
            lines = lines,
            liveTurnId = liveTurnId,
            live = live,
            streamingItemIds = streamingItemIds,
            liveAnswerId = liveAnswerId,
            canonicalItemIds = canonicalItemIds,
        )
    }
    val currentIndex by rememberUpdatedState(index)
    val currentActive by rememberUpdatedState(conversationActive)
    var token by remember(synchronizer, key) { mutableStateOf<QuestionReadsSynchronizer.ConversationToken?>(null) }

    DisposableEffect(synchronizer, key) {
        if (synchronizer == null) return@DisposableEffect onDispose { }
        val opened = synchronizer.open(key, currentActive)
        token = opened
        onDispose {
            token = null
            synchronizer.close(opened)
        }
    }

    LaunchedEffect(synchronizer, token, conversationActive) {
        val currentToken = token ?: return@LaunchedEffect
        synchronizer?.setActive(currentToken, conversationActive)
    }

    LaunchedEffect(synchronizer, token, list, virtualReplies, canObserveLayout) {
        val sync = synchronizer ?: return@LaunchedEffect
        val currentToken = token ?: return@LaunchedEffect
        if (!canObserveLayout) return@LaunchedEffect
        snapshotFlow {
            val layout = list.layoutInfo
            val paddedStart = layout.viewportStartOffset + layout.beforeContentPadding
            val paddedEnd = layout.viewportEndOffset - layout.afterContentPadding
            val viewportStart = if (paddedEnd > paddedStart) paddedStart else layout.viewportStartOffset
            val viewportEnd = if (paddedEnd > paddedStart) paddedEnd else layout.viewportEndOffset
            val spans = layout.visibleItemsInfo.map { item ->
                VisibleItemSpan(key = item.key, offset = item.offset, size = item.size)
            }
            QuestionReadVisibility.visibleTargets(
                visibleItems = spans,
                viewportStart = viewportStart,
                viewportEnd = viewportEnd,
                targetsByLineKey = currentIndex.answerTargetsByLineKey,
                isActive = true,
                expectedTileCount = virtualReplies::tileCount,
            )
        }.distinctUntilChanged().collect { visible ->
            if (visible.isNotEmpty()) {
                sync.markRead(currentToken, visible)
            }
        }
    }

    return remember(synchronizer, key) {
        { rowId: String ->
            val sync = synchronizer
            val currentToken = token
            if (sync != null && currentToken != null && currentActive) {
                val target = currentIndex.jumpTargetsByLineKey[rowId]
                if (target != null) {
                    sync.markRead(currentToken, listOf(target))
                }
            }
        }
    }
}
