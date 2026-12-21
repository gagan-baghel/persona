package persona.core.inbox

import kotlinx.coroutines.delay
import kotlinx.coroutines.test.runTest
import kotlinx.serialization.json.*
import org.junit.Assert.*
import org.junit.Test
import persona.core.contracts.*

class HandOffDirectoryTest {
    private val owner = "work"
    private val device = Machine("m", online = true, manager = owner)
    private val live = Session("m", "one", manager = owner, status = "idle")
    private fun json(raw: String) = Json.parseToJsonElement(raw).jsonObject
    private val offers = json("""{"handoff":{"more":13,"targets":[]}}""")
    private val key = SessionKey("m", "one")

    @Test fun exactOwnerAndDeviceReadPermissionAndTerminalState() {
        val rows = listOf(
            live.copy(sessionId = "resume", status = "interrupted", capabilities = SessionCapabilities(read = true, send = true, stopCause = "idle")),
            live.copy(sessionId = "stop", turnErrorKind = "stopped"),
            live.copy(sessionId = "old", readOnlyReason = "agent_stopped"),
            live.copy(sessionId = "filed", archived = true),
            live.copy(sessionId = "locked", capabilities = SessionCapabilities(read = true)),
            live.copy(sessionId = "hidden", capabilities = SessionCapabilities(read = false, send = true)),
            live.copy(sessionId = "other", manager = "other"), live.copy(machineId = "foreign"),
            live.copy(sessionId = "deleted", deleted = true), live.copy(sessionId = "sub", isSubagent = true),
            live.copy(sessionId = "internal", assistant = true), live.copy(sessionId = "offline", status = "offline"),
            JsonCodec.decodeFromString<Session>("""{"machine_id":"m","session_id":"user","manager":"work","capabilities":{"read":true,"send":true,"stop_cause":"user"}}"""),
        )
        val candidates = agentRows(offers, rows, listOf(device, device.copy(id = "foreign", manager = "other")),
            owner, "assistant", null, listOf("m/locked", "m/resume"))
        assertEquals(listOf("locked", "resume"), candidates.take(2).map { it.target.sessionId })
        assertEquals(mapOf("locked" to HandOffBlock.ReadOnly, "resume" to null, "filed" to HandOffBlock.Archived,
            "old" to HandOffBlock.Stopped, "stop" to HandOffBlock.Stopped, "user" to HandOffBlock.Stopped),
            candidates.associate { it.target.sessionId to it.blocked })
    }

    @Test fun readableArchiveOnlyRowsStayDisabledAndCannotDuplicateOrExpandLiveTargets() {
        val filed = live.copy(sessionId = "filed", archived = true)
        val archived = listOf(filed, filed, live.copy(archived = true), filed.copy(sessionId = "foreign", manager = "other"),
            filed.copy(sessionId = "private", capabilities = SessionCapabilities(read = false)),
            filed.copy(sessionId = "internal", assistant = true))
        val rows = agentRows(offers, listOf(live, live.copy(sessionId = "current")) + archived,
            listOf(device), owner, owner, null, listOf("m/filed"))
        assertEquals("filed", rows.first().target.sessionId)
        assertEquals(listOf("filed", "one"), rows.filter { it.blocked == HandOffBlock.Archived }.map { it.target.sessionId })
        assertEquals("current", rows.single { it.blocked == null }.target.sessionId)
    }

    @Test fun completeOffersGateLiveAgentsAndPreserveNamespace() {
        val exact = json("""{"handoff":{"more":0,"targets":[{"machine_id":"m","session_id":"one"}]}}""")
        val rows = agentRows(exact, listOf(live, live.copy(sessionId = "no"), live.copy(machineId = "n")),
            listOf(device, device.copy(id = "n")), owner, owner, "gabcdef01", emptyList())
        assertEquals("agent:m~gabcdef01/one", rows.single().target.stored)
    }

    @Test fun leaderThenPinnedThenRecentAndUnavailableWins() {
        val chats = (1..8).joinToString { """{"machine_id":"m","session_id":"$it","title":"Chat $it","active_at":"2026-12-0${it}T12:00:00Z"}""" }
        val page = json("""{"handoff":{"conversations":[$chats]},"handoff_unavailable":[{"machine_id":"m","session_id":"1","reason":"archived"}]}""")
        val rows = chatRows(page, owner, null, json("""{"leaders":["2"],"pinned_conversations":[
            {"conversation_id":"1","machine_id":"m"},{"conversation_id":"3"}]}"""))
        assertEquals(listOf("2","1","3","8","7","6","5","4"), rows.map { it.target.sessionId })
        assertEquals(HandOffBlock.Archived, rows[1].blocked)
    }

    @Test fun orthogonalSidebarUsesOnlyOrderedConversationPinsAndKeepsOverflow() {
        val chats = (1..9).joinToString { """{"machine_id":"m","session_id":"$it","active_at":"2026-12-0${it}T12:00:00Z"}""" }
        val page = json("""{"handoff":{"conversations":[$chats,{"machine_id":"other","session_id":"2"}]}}""")
        fun ranked(ids: List<Int>, mode: Boolean = true): List<HandOffRow> {
            val pins = ids.joinToString { """{"conversation_id":" $it ","machine_id":"m"}""" }
            val profile = json("""{"leaders":["9","4"],"conversation_pins_orthogonal":$mode,
                "pinned_conversations":[$pins,{"conversation_id":"2","machine_id":"other"},{"conversation_id":"missing"}]}""")
            return chatRows(page, owner, null, profile)
        }
        val order = listOf(2, 4, 1, 6, 5, 3)
        val rows = ranked(order)
        assertEquals(listOf("2","4","1","6","5"), rows.take(5).map { it.target.sessionId })
        assertEquals(listOf("3","9","8","7"), rows.drop(5).map { it.target.sessionId })
        assertTrue(rows.take(6).all { it.pinned && it.target.machineId == "m" })
        assertFalse(rows[6].pinned)
        assertEquals("3", ranked(order.reversed()).first().target.sessionId)
        assertEquals(listOf("9","4","2","1","6","5","3","8","7"), ranked(order, false).map { it.target.sessionId })
        val agents = agentRows(offers, listOf(live.copy(sessionId = "2"), live.copy(sessionId = "9")),
            listOf(device), owner, owner, null, listOf("m/9"))
        assertEquals("9", agents.single { it.pinned }.target.sessionId)
    }

    @Test fun optionalExplanationsAreNeverRequiredOrPromotedToOffers() {
        val allowed = """{"machine_id":"m","session_id":"resume"}"""
        val current = json("""{"handoff":{"conversations":[$allowed]}}""")
        assertNull(chatRows(current, owner, null).single().blocked)
        val extra = json("""{"handoff":{"conversations":[$allowed]},"handoff_unavailable":[
            {"machine_id":"m","session_id":"a","reason":"archived"},
            {"machine_id":"m","session_id":"b","reason":"read_only"},
            {"machine_id":"m","session_id":"c","reason":"stopped"},
            {"machine_id":"m","session_id":"d","reason":"future"},
            {"machine_id":"m","session_id":"e","manager":"other","reason":"archived"}]}""")
        val rows = chatRows(extra, owner, null)
        assertEquals(listOf("resume"), rows.filter { it.blocked == null }.map { it.target.sessionId })
        assertEquals(HandOffBlock.entries.toSet(), rows.mapNotNull { it.blocked }.toSet())
    }

    private val session = """{"machine_id":"m","session_id":"one"}"""
    private val other = """{"machine_id":"other","session_id":"one"}"""
    private fun receipt(state: String, extra: String = "") = json("""{"operation_id":"op","state":"$state"$extra}""")

    @Test fun queuedTargetIsOnlyAdmissionAndRecordingIsDelivered() = runTest {
        var reads = 0
        assertEquals(key, awaitHandOff("op", key, owner, submit = { receipt("queued", ""","target":$session""") }) {
            reads++
            if (reads == 1) receipt("running") else receipt("recording", ""","session":$session""")
        })
        assertEquals(2, reads)
    }

    @Test fun ambiguousReceiptsNeverCountAsDelivery() = runTest {
        for (response in listOf(
            receipt("queued", ""","target":$other"""), receipt("done", ""","target":$other,"session":$session"""),
            receipt("done", ""","manager":"other","session":$session"""),
            receipt("done", ""","session":{"machine_id":"m","session_id":"two"}"""),
            receipt("unknown", ""","session":$session"""), receipt("recording"), receipt("done", ""","session":$other"""),
            json("""{"operation_id":"other","state":"done","session":$session}"""),
        )) {
            val failure = runCatching { awaitHandOff("op", key, owner, submit = { response }) { error("unexpected read") } }.exceptionOrNull()
            assertTrue(failure is HandOffUnknown)
        }
    }

    @Test fun timeoutInsideTransportDoesNotCancelTheCallerOrRetryTheStart() = runTest {
        var posts = 0
        val failure = runCatching {
            awaitHandOff("op", null, owner, submit = {
                posts++
                kotlinx.coroutines.withTimeout(5L) { delay(20); receipt("done", ""","session":$session""") }
            }) { error("unexpected read") }
        }.exceptionOrNull()
        assertTrue(failure is HandOffUnknown)
        assertEquals(key, awaitHandOff("op", null, owner, submit = null) { receipt("recording", ""","session":$session""") })
        assertEquals(1, posts)
    }

    @Test fun timeoutReturnsUnknownAndOnlyPollsTheOriginalOperation() = runTest {
        var posts = 0
        val failure = runCatching {
            awaitHandOff("op", key, owner, timeout = 100, submit = { posts++; receipt("queued") }) { delay(200); receipt("running") }
        }.exceptionOrNull()
        assertTrue(failure is HandOffUnknown)
        assertEquals(key, awaitHandOff("op", key, owner, submit = null) { receipt("done", ""","session":$session""") })
        assertEquals(1, posts)
    }
}
