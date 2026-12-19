package persona.android.di

import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AssistantConversations
import persona.core.contracts.api.AssistantSnapshot

class AssistantSidebarTotalGroupTranslationTest {
    private class FakeAssistantConversations(
        initial: AssistantSnapshot,
    ) : AssistantConversations {
        val state = MutableStateFlow(initial)
        override val assistant = state
        override val pinned = MutableStateFlow<Set<SessionKey>>(emptySet())
        override suspend fun refresh() = Unit
        override suspend fun startConversation() = error("unused")
        override suspend fun startConversation(launcher: String) = error("unused")
        override suspend fun mainConversationOf(manager: String) = error("unused")
        override suspend fun spaceConversations(space: String) = emptyList<Session>()
        override suspend fun startConversationIn(space: String) = error("unused")
    }

    @Test fun inGroupPreservesPositiveExplicitZeroAndNullSidebarTotalsWhileNamespacingMachines() = runBlocking {
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.Unconfined)
        try {
            val source = FakeAssistantConversations(
                AssistantSnapshot(
                    mainSession = SessionKey("mac-1", "main"),
                    conversations = listOf(Session(machineId = "mac-1", sessionId = "main", title = "Main", assistant = true)),
                    sidebarUnarchivedChatCount = 12,
                ),
            )
            val translated = source.inGroup(GroupNames("work-hub"), scope)
            val first = translated.assistant.first { it.sidebarUnarchivedChatCount == 12 }
            assertEquals("mac-1~work-hub", first.mainSession?.machineId)
            assertEquals(12, first.sidebarUnarchivedChatCount)

            source.state.value = source.state.value.copy(sidebarUnarchivedChatCount = 0)
            val zero = translated.assistant.first { it.sidebarUnarchivedChatCount == 0 }
            assertEquals(0, zero.sidebarUnarchivedChatCount)

            source.state.value = source.state.value.copy(sidebarUnarchivedChatCount = null)
            val missing = translated.assistant.first { it.sidebarUnarchivedChatCount == null }
            assertNull(missing.sidebarUnarchivedChatCount)
        } finally {
            scope.cancel()
        }
    }
}
