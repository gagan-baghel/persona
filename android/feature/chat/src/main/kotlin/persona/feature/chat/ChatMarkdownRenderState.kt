package persona.feature.chat

import androidx.compose.runtime.Composable
import androidx.compose.runtime.compositionLocalOf
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.snapshotFlow
import androidx.compose.runtime.withFrameNanos
import kotlinx.coroutines.flow.conflate

/** Immutable inputs for the visible Markdown blocks. The settled prefix keeps its block instances on each append. */
internal class ChatMarkdownRenderState(
    val blocks: List<ChatMarkdownBlock>,
    val settledCount: Int = 0,
    val whole: Boolean = true,
    val failed: Boolean = false,
)

private data class MarkdownInput(val source: String, val streaming: Boolean?)
private data class RenderedMarkdown(val input: MarkdownInput, val state: ChatMarkdownRenderState)
internal val LocalHoldWholeReply = compositionLocalOf { false }

/**
 * Retain the last rendered blocks while compiling a delta. Conflate updates while a parse runs and sample the newest
 * source on the next frame before the next streaming parse. Settlement and ordinary edits need no frame delay.
 */
@Composable
internal fun rememberChatMarkdownRenderState(
    cache: ChatMarkdownCache,
    id: String,
    source: String,
    streaming: Boolean?,
    requireCurrentMode: Boolean = false,
): ChatMarkdownRenderState? {
    val input = MarkdownInput(source, streaming)
    val latest = rememberUpdatedState(input)
    val held = rememberUpdatedState(LocalHoldWholeReply.current)
    val render = remember(cache, id) {
        val cached = cache.cachedRenderState(id, source, streaming.takeIf { requireCurrentMode })
        val first = cached ?: cache.firstRenderStateNow(id, source, streaming)
        mutableStateOf(first?.let { RenderedMarkdown(input, it) })
    }
    LaunchedEffect(cache, id) {
        var parsed: MarkdownInput? = null
        snapshotFlow { latest.value to held.value }.conflate().collect { (emitted, holding) ->
            if (holding || emitted == parsed) return@collect
            if (emitted.streaming == true) withFrameNanos { }
            val next = latest.value
            if (held.value || next == parsed) return@collect
            val result = cache.parseRenderState(id, next.source, next.streaming)
            if (held.value) return@collect
            if (latest.value.streaming == next.streaming) render.value = RenderedMarkdown(next, result)
            parsed = next
        }
    }
    return render.value?.takeIf { !requireCurrentMode || it.input.streaming == streaming }?.state
}
