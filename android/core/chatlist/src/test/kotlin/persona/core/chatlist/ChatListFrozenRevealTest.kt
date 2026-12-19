package persona.core.chatlist

import androidx.compose.foundation.interaction.DragInteraction
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.items
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshots.Snapshot
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.performTouchInput
import androidx.compose.ui.test.swipeDown
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.launch
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w360dp-h640dp-xhdpi")
class ChatListFrozenRevealTest {
    @get:Rule val rule = createComposeRule()

    private data class Message(val id: String, val seq: Int, val incoming: Boolean = true)

    private fun settle() {
        Snapshot.sendApplyNotifications()
        rule.waitForIdle()
    }

    @Test fun reachingFrozenBoundaryWithWithheldMessagesRevealsAnchoredAndStepsThroughBeforeResumingFollow() {
        val window = ChatListWindow<Message>({ it.id }, compareBy { it.seq }, { it.incoming })
        var live by mutableStateOf((1..20).map { Message("m$it", it) })
        var version by mutableIntStateOf(0)
        var follows = 0
        var reveals = 0
        lateinit var state: ChatListState
        lateinit var scope: CoroutineScope

        rule.setContent {
            state = rememberChatListState()
            scope = rememberCoroutineScope()
            val _ = version
            val displayed = window.items(live)
            val rowIds = displayed.asReversed().map { it.id }
            ChatListEffects(
                state = state,
                rowIds = rowIds,
                ready = true,
                onFreeze = { window.freeze(live); version++ },
                onFollow = { follows++; window.follow(); version++ },
                hasWithheld = window.hasWithheld(live),
                onRevealWithheld = {
                    if (window.advance(live)) {
                        reveals++
                        version++
                    }
                },
                loadOlder = {},
            )
            ChatList(state, Modifier.width(360.dp).height(480.dp).testTag("list")) {
                items(rowIds, key = { it }) { id ->
                    Box(Modifier.fillMaxWidth().height(120.dp).testTag("row-$id"))
                }
            }
        }
        settle()
        assertTrue(state.followsEnd)

        // 1. Scroll up into history to freeze the window at m20.
        rule.onNodeWithTag("list").performTouchInput {
            swipeDown(startY = top + height * 0.2f, endY = bottom - height * 0.1f, durationMillis = 300)
        }
        settle()
        assertFalse(state.followsEnd)
        assertTrue(window.isFrozen)

        // 2. Two new messages arrive while frozen and are withheld.
        val m20 = live.last()
        val m21 = Message("m21", 21)
        val m22 = Message("m22", 22)
        rule.runOnIdle { live = live + listOf(m21, m22) }
        settle()
        assertTrue(window.hasWithheld(live))
        assertEquals(2, window.newMessageCount(live, below = newestVisible(state, live), lastRead = m20))

        // 3. Scroll down to the old frozen boundary (m20) and settle there.
        val interactions = state.list.interactionSource as MutableInteractionSource
        val followsBeforeReveal = follows
        rule.runOnIdle {
            scope.launch {
                state.list.scrollToItem(0, 0)
                val start = DragInteraction.Start()
                interactions.emit(start)
                interactions.emit(DragInteraction.Stop(start))
            }
        }
        settle()

        // Must stay frozen (no jump to bottom), reveal m21 & m22 below m20, and keep m20 anchored in place.
        assertFalse("must not resume followsEnd when revealing withheld messages", state.followsEnd)
        assertTrue("window stays frozen after reveal", window.isFrozen)
        assertFalse("revealed snapshot clears hasWithheld", window.hasWithheld(live))
        assertEquals("onFollow must not fire on boundary reveal", followsBeforeReveal, follows)
        assertEquals(1, reveals)
        assertEquals("m20 stays anchored at exact pixel offset 0", 0, visibleOffset(state, "m20"))
        assertEquals("m20 moved to index 2 with m21 and m22 below it", 2, state.list.firstVisibleItemIndex)
        assertEquals("badge still reports 2 unread below m20", 2, window.newMessageCount(live, below = newestVisible(state, live)))

        // 4. Scrolling down to m21 decrements the unread count from 2 -> 1 while staying frozen.
        rule.runOnIdle { scope.launch { state.list.scrollToItem(1, 0) } }
        settle()
        assertEquals("m21", newestVisible(state, live)?.id)
        assertEquals(1, window.newMessageCount(live, below = newestVisible(state, live)))
        assertFalse(state.followsEnd)

        // 5. While reading m21, a third message m23 arrives and stays withheld without jumping.
        val m23 = Message("m23", 23)
        rule.runOnIdle { live = live + m23 }
        settle()
        assertTrue(window.hasWithheld(live))
        assertEquals("m21 stays pinned while m23 is withheld", 0, visibleOffset(state, "m21"))
        assertEquals(2, window.newMessageCount(live, below = newestVisible(state, live)))

        // 6. Reaching m22 (new boundary) with m23 withheld reveals m23 anchored at m22 without jumping.
        rule.runOnIdle {
            scope.launch {
                state.list.scrollToItem(0, 0)
                val start = DragInteraction.Start()
                interactions.emit(start)
                interactions.emit(DragInteraction.Stop(start))
            }
        }
        settle()
        assertFalse(state.followsEnd)
        assertEquals(2, reveals)
        assertEquals("m22 stays anchored at pixel offset 0", 0, visibleOffset(state, "m22"))
        assertEquals(1, window.newMessageCount(live, below = newestVisible(state, live)))

        // 7. Finally scrolling to m23 (true bottom, hasWithheld == false) and settling resumes followsEnd.
        rule.runOnIdle {
            scope.launch {
                state.list.scrollToItem(0, 0)
                val start = DragInteraction.Start()
                interactions.emit(start)
                interactions.emit(DragInteraction.Stop(start))
            }
        }
        settle()
        assertTrue("settling at true bottom with no withheld items resumes followsEnd", state.followsEnd)
        assertFalse("window unfreezes on true bottom recovery", window.isFrozen)
        assertEquals(followsBeforeReveal + 1, follows)
        assertEquals("m23", state.list.layoutInfo.visibleItemsInfo.firstOrNull { it.index == 0 }?.key)
    }

    @Test fun explicitReturnToLatestStillJumpsStraightToBottomWhenWithheldExist() {
        val window = ChatListWindow<Message>({ it.id }, compareBy { it.seq }, { it.incoming })
        var live by mutableStateOf((1..20).map { Message("m$it", it) })
        var version by mutableIntStateOf(0)
        var reveals = 0
        lateinit var state: ChatListState

        rule.setContent {
            state = rememberChatListState()
            val _ = version
            val rowIds = window.items(live).asReversed().map { it.id }
            ChatListEffects(
                state = state,
                rowIds = rowIds,
                ready = true,
                onFreeze = { window.freeze(live); version++ },
                onFollow = { window.follow(); version++ },
                hasWithheld = window.hasWithheld(live),
                onRevealWithheld = { if (window.advance(live)) { reveals++; version++ } },
                loadOlder = {},
            )
            ChatList(state, Modifier.width(360.dp).height(480.dp).testTag("list")) {
                items(rowIds, key = { it }) { id ->
                    Box(Modifier.fillMaxWidth().height(120.dp))
                }
            }
        }
        settle()

        rule.onNodeWithTag("list").performTouchInput {
            swipeDown(startY = top + height * 0.2f, endY = bottom - height * 0.1f, durationMillis = 300)
        }
        settle()
        rule.runOnIdle { live = live + listOf(Message("m21", 21), Message("m22", 22)) }
        settle()
        assertTrue(window.hasWithheld(live))

        // Clicking JumpToLatest calls returnToLatest() and must jump straight to m22.
        rule.runOnIdle { state.returnToLatest() }
        settle()
        assertTrue(state.followsEnd)
        assertFalse(window.isFrozen)
        assertEquals(0, reveals)
        assertEquals(0, state.list.firstVisibleItemIndex)
        assertEquals("m22", state.list.layoutInfo.visibleItemsInfo.firstOrNull { it.index == 0 }?.key)
    }

    @Test fun revealPinsSurvivingTranscriptRowWhenTransientFooterAtIndexZeroDisappears() {
        var rowIds by mutableStateOf(listOf("status-footer") + (20 downTo 1).map { "m$it" })
        var withheld by mutableStateOf(true)
        lateinit var state: ChatListState
        lateinit var scope: CoroutineScope

        rule.setContent {
            state = rememberChatListState()
            scope = rememberCoroutineScope()
            val current = rowIds
            ChatListEffects(
                state = state,
                rowIds = current,
                ready = true,
                onFreeze = {},
                onFollow = {},
                hasWithheld = withheld,
                onRevealWithheld = {
                    withheld = false
                    // Footer disappears while two new messages arrive at the bottom.
                    rowIds = listOf("m22", "m21") + (20 downTo 1).map { "m$it" }
                },
                loadOlder = {},
            )
            ChatList(state, Modifier.width(360.dp).height(480.dp).testTag("list")) {
                items(current, key = { it }) { id ->
                    Box(Modifier.fillMaxWidth().height(if (id == "status-footer") 40.dp else 120.dp))
                }
            }
        }
        settle()

        // Freeze via scroll, then return to (0, 0) where status-footer is at index 0 and m20 sits above it.
        rule.onNodeWithTag("list").performTouchInput {
            swipeDown(startY = top + height * 0.2f, endY = bottom - height * 0.1f, durationMillis = 300)
        }
        settle()
        rule.runOnIdle { scope.launch { state.list.scrollToItem(0, 0) } }
        settle()
        val m20OffsetBefore = visibleOffset(state, "m20")
        assertNotNull("m20 must be visible above status-footer", m20OffsetBefore)
        assertTrue("m20 sits above status-footer", m20OffsetBefore!! > 0)

        val interactions = state.list.interactionSource as MutableInteractionSource
        rule.runOnIdle {
            scope.launch {
                val start = DragInteraction.Start()
                interactions.emit(start)
                interactions.emit(DragInteraction.Stop(start))
            }
        }
        settle()

        assertFalse(state.followsEnd)
        val m20OffsetAfter = visibleOffset(state, "m20")
        assertNotNull("m20 remains visible after status-footer disappears", m20OffsetAfter)
        assertTrue("m20 kept its pixel offset (before=$m20OffsetBefore, after=$m20OffsetAfter)",
            kotlin.math.abs(m20OffsetAfter!! - m20OffsetBefore) <= 1)
    }

    @Test fun revealWithInvisibleWithheldItemDoesNotStayStuckAndResumesFollowAfterCommitWindow() {
        val rows = (20 downTo 1).map { "m$it" }
        var withheld by mutableStateOf(true)
        var follows = 0
        lateinit var state: ChatListState
        lateinit var scope: CoroutineScope

        rule.setContent {
            state = rememberChatListState()
            scope = rememberCoroutineScope()
            ChatListEffects(
                state = state,
                rowIds = rows,
                ready = true,
                onFreeze = {},
                onFollow = { follows++ },
                hasWithheld = withheld,
                onRevealWithheld = {
                    // Simulates an invisible item (e.g. turn_duration): hasWithheld clears, rowIds stays unchanged.
                    withheld = false
                },
                loadOlder = {},
            )
            ChatList(state, Modifier.width(360.dp).height(480.dp).testTag("list")) {
                items(rows, key = { it }) {
                    Box(Modifier.fillMaxWidth().height(120.dp))
                }
            }
        }
        settle()

        rule.onNodeWithTag("list").performTouchInput {
            swipeDown(startY = top + height * 0.2f, endY = bottom - height * 0.1f, durationMillis = 300)
        }
        settle()
        val followsBefore = follows
        val interactions = state.list.interactionSource as MutableInteractionSource
        rule.runOnIdle {
            scope.launch {
                state.list.scrollToItem(0, 0)
                val start = DragInteraction.Start()
                interactions.emit(start)
                interactions.emit(DragInteraction.Stop(start))
            }
        }
        settle()
        // Advance past the 300ms reveal commit timeout so the empty reveal clears and reconciles at true bottom.
        rule.mainClock.advanceTimeBy(400)
        settle()

        assertTrue("empty reveal settles into followsEnd instead of staying stuck", state.followsEnd)
        assertEquals(followsBefore + 1, follows)
    }

    private fun visibleOffset(state: ChatListState, key: String): Int? =
        state.list.layoutInfo.visibleItemsInfo.firstOrNull { it.key == key }?.offset

    private fun newestVisible(state: ChatListState, live: List<Message>): Message? {
        val byId = live.associateBy { it.id }
        return state.list.layoutInfo.visibleItemsInfo
            .filter { it.offset + it.size > 0 }
            .mapNotNull { byId[it.key] }
            .maxByOrNull { it.seq }
    }
}
