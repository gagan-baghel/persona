package persona.android.di

import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.GroupKeys
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ChatAction
import persona.core.contracts.api.ChatActionResult
import persona.core.contracts.api.ChatActions
import persona.core.contracts.api.QuestionReadsResult
import persona.core.contracts.api.QuestionReadsSnapshot
import persona.core.hub.HubError
import persona.core.hub.HubFailure

class QuestionReadsMultiHubRoutingTest {
    private class RecordingChatActions(
        private val snapshot: QuestionReadsSnapshot,
    ) : ChatActions {
        val getCalls = mutableListOf<SessionKey>()
        val postCalls = mutableListOf<Pair<SessionKey, List<String>>>()

        override suspend fun isMuted(session: Session) = false
        override suspend fun execute(session: Session, action: ChatAction) = ChatActionResult.Done
        override suspend fun verify(session: Session, action: ChatAction) = ChatActionResult.Done

        override suspend fun questionReads(session: SessionKey): QuestionReadsResult<QuestionReadsSnapshot> {
            getCalls += session
            return QuestionReadsResult.Ok(snapshot)
        }

        override suspend fun markQuestionsRead(session: SessionKey, ids: List<String>): QuestionReadsResult<Unit> {
            postCalls += session to ids
            return QuestionReadsResult.Ok(Unit)
        }
    }

    @Test fun chatActionsInGroupStripsSecondarySuffixAndPreservesPrimaryIds() = runBlocking {
        val primaryRaw = RecordingChatActions(QuestionReadsSnapshot("2026-11-01T09:00:00Z", listOf("p1")))
        val secondaryRaw = RecordingChatActions(QuestionReadsSnapshot("2026-11-02T09:00:00Z", listOf("s1")))
        val primaryNames = GroupNames(null)
        val secondaryNames = GroupNames("g9a8b7c6d")

        val primaryGrouped = primaryRaw.inGroup(primaryNames)
        val secondaryGrouped = secondaryRaw.inGroup(secondaryNames)

        val primaryKey = SessionKey("mac-primary", "main")
        val secondaryMergedKey = SessionKey(GroupKeys.machine("mac-work", "g9a8b7c6d"), "conv-42")

        assertEquals(
            QuestionReadsResult.Ok(QuestionReadsSnapshot("2026-11-01T09:00:00Z", listOf("p1"))),
            primaryGrouped.questionReads(primaryKey),
        )
        assertEquals(QuestionReadsResult.Ok(Unit), primaryGrouped.markQuestionsRead(primaryKey, listOf("u1")))
        assertEquals(listOf(SessionKey("mac-primary", "main")), primaryRaw.getCalls)
        assertEquals(listOf(SessionKey("mac-primary", "main") to listOf("u1")), primaryRaw.postCalls)

        assertEquals(
            QuestionReadsResult.Ok(QuestionReadsSnapshot("2026-11-02T09:00:00Z", listOf("s1"))),
            secondaryGrouped.questionReads(secondaryMergedKey),
        )
        assertEquals(
            QuestionReadsResult.Ok(Unit),
            secondaryGrouped.markQuestionsRead(secondaryMergedKey, listOf("u2", "u3")),
        )
        assertEquals(listOf(SessionKey("mac-work", "conv-42")), secondaryRaw.getCalls)
        assertEquals(listOf(SessionKey("mac-work", "conv-42") to listOf("u2", "u3")), secondaryRaw.postCalls)
    }

    @Test fun routedChatActionsIsolatesPrimaryAndSecondaryHubsWithoutCrossSending() = runBlocking {
        val primaryRaw = RecordingChatActions(QuestionReadsSnapshot("2026-11-01T00:00:00Z", listOf("p1")))
        val secondaryRaw = RecordingChatActions(QuestionReadsSnapshot("2026-11-02T00:00:00Z", listOf("s1")))
        val secondaryNs = "g1a2b3c4d"
        val primaryGrouped = primaryRaw.inGroup(GroupNames(null))
        val secondaryGrouped = secondaryRaw.inGroup(GroupNames(secondaryNs))

        val merged = routedChatActions(
            lookup = { machineId ->
                when (GroupKeys.namespaceOf(machineId)) {
                    null -> primaryGrouped
                    secondaryNs -> secondaryGrouped
                    else -> null
                }
            },
        )

        val secondarySession = SessionKey(GroupKeys.machine("mac-shared", secondaryNs), "main")
        val primarySession = SessionKey("mac-shared", "main")

        // Calls for secondary hub hit only secondary with stripped machineId.
        assertEquals(
            QuestionReadsResult.Ok(QuestionReadsSnapshot("2026-11-02T00:00:00Z", listOf("s1"))),
            merged.questionReads(secondarySession),
        )
        assertEquals(QuestionReadsResult.Ok(Unit), merged.markQuestionsRead(secondarySession, listOf("sec-q1")))
        assertTrue(primaryRaw.getCalls.isEmpty())
        assertTrue(primaryRaw.postCalls.isEmpty())
        assertEquals(listOf(SessionKey("mac-shared", "main")), secondaryRaw.getCalls)
        assertEquals(listOf(SessionKey("mac-shared", "main") to listOf("sec-q1")), secondaryRaw.postCalls)

        // Calls for primary hub hit only primary.
        assertEquals(
            QuestionReadsResult.Ok(QuestionReadsSnapshot("2026-11-01T00:00:00Z", listOf("p1"))),
            merged.questionReads(primarySession),
        )
        assertEquals(QuestionReadsResult.Ok(Unit), merged.markQuestionsRead(primarySession, listOf("pri-q1")))
        assertEquals(listOf(SessionKey("mac-shared", "main")), primaryRaw.getCalls)
        assertEquals(listOf(SessionKey("mac-shared", "main") to listOf("pri-q1")), primaryRaw.postCalls)
        assertEquals(1, secondaryRaw.getCalls.size)
        assertEquals(1, secondaryRaw.postCalls.size)

        // Unknown / closed group namespace fails as NoNetwork rather than falling back to primary hub.
        val unknownSession = SessionKey(GroupKeys.machine("mac-shared", "gdeadbeef"), "main")
        val error = runCatching { merged.questionReads(unknownSession) }.exceptionOrNull() as? HubFailure
        assertEquals(HubError.NoNetwork, error?.kind)
        assertEquals(1, primaryRaw.getCalls.size)
        assertEquals(1, secondaryRaw.getCalls.size)
    }
}
