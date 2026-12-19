package persona.core.data

import kotlinx.coroutines.flow.collect
import kotlinx.coroutines.launch
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Test
import persona.core.contracts.*
import persona.core.contracts.api.*

class SocketSnapshotRecoveryTest {
    @Test fun oversizedChatSnapshotCatchesUpFromTheHeldItemInPages() = runTest {
        val key = SessionKey("m", "s")
        val rows = (1..5).map { Item("i$it", it, role = "assistant", kind = "text", text = "$it") }
        val cursors = mutableListOf<Int>()
        var end = 1
        val transport = FakeChatTransport().apply {
            fetch = { query ->
                val after = query.afterSeq
                if (after == null) ItemsResponse(rows.take(1), history = "h", toSeq = 1)
                else {
                    cursors += after
                    val next = minOf(after + 2, end)
                    ItemsResponse(rows.filter { it.seq in after + 1..next }, history = "h",
                        fromSeq = after, toSeq = next, moreAfter = next < end)
                }
            }
        }
        val connection = FakeConnection()
        val repo = HubChatRepository(transport, connection, FakeItemsCache(CachedChat()), FakeSessions(), backgroundScope,
            continuityFactory = { chat, _ -> KotlinContinuityAdapter(chat) })
        var snapshot = ChatSnapshot()
        backgroundScope.launch { repo.observe(key).collect { snapshot = it } }
        runCurrent()
        assertEquals(listOf("i1"), snapshot.items.map { it.id })
        cursors.clear()
        end = 5
        connection.events.emit(ErrorEvent("m", "s", code = "ws_items_page_required"))
        runCurrent()
        assertEquals(listOf(1, 3), cursors)
        assertEquals(rows.map { it.id }, snapshot.items.map { it.id })
        assertEquals(ConnectionState.Online, connection.state.value)
    }
}
