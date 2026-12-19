package persona.core.chatlist

import android.view.View.MeasureSpec
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.items
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w360dp-h640dp")
class ChatListFollowFrameTest {
    @get:Rule val rule = createComposeRule()

    @Test fun newestKeyWinsTheFirstMeasureThatSeesAnInsertedRow() {
        val history = List(20) { "message-$it" }
        var rows by mutableStateOf(history)
        val frames = mutableListOf<Frame>()
        lateinit var list: ChatListState
        rule.setContent {
            list = rememberChatListState()
            val current = rows
            ChatListEffects(list, current, ready = true, onFreeze = {}, onFollow = {}, loadOlder = {})
            ChatList(list, Modifier.width(360.dp).height(480.dp)) {
                items(current, key = { it }) { Box(Modifier.fillMaxWidth().height(56.dp)) }
            }
            val host = LocalView.current
            SideEffect(current) {
                if (current == history) return@SideEffect
                // Android may measure the committed rows before the effect coroutine is dispatched.
                // Measure here so the first placement is observable even when Robolectric drains both in one tick.
                host.forceLayout()
                host.measure(
                    MeasureSpec.makeMeasureSpec(host.width, MeasureSpec.EXACTLY),
                    MeasureSpec.makeMeasureSpec(host.height, MeasureSpec.EXACTLY),
                )
                host.layout(host.left, host.top, host.right, host.bottom)
                frames += Frame.from(list)
            }
        }
        rule.runOnIdle {
            assertTrue(list.restored && list.followsEnd)
            assertEquals(Frame(history.size, history.first(), 0, 0), Frame.from(list))
            rows = listOf("working") + history
        }
        rule.waitForIdle()
        rule.runOnIdle { rows = listOf("complete") + history }
        rule.waitForIdle()
        rule.runOnIdle {
            assertTrue(list.followsEnd)
            assertEquals(
                listOf(Frame(history.size + 1, "working", 0, 0), Frame(history.size + 1, "complete", 0, 0)),
                frames,
            )
        }
    }

    private data class Frame(val count: Int, val key: Any?, val index: Int, val offset: Int) {
        companion object {
            fun from(state: ChatListState): Frame {
                val list = state.list
                val index = list.firstVisibleItemIndex
                val layout = list.layoutInfo
                return Frame(layout.totalItemsCount, layout.visibleItemsInfo.firstOrNull { it.index == index }?.key,
                    index, list.firstVisibleItemScrollOffset)
            }
        }
    }
}
