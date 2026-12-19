package persona.core.data

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.test.runTest
import kotlinx.coroutines.withContext
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.JsonCodec
import persona.core.contracts.Machine
import persona.core.contracts.Session
import persona.core.contracts.SessionCapabilities
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ChatTransport
import persona.core.contracts.api.HubManager
import persona.core.contracts.api.ManagerRoster
import persona.core.contracts.api.RequestManager
import persona.core.contracts.api.SessionListExpired
import persona.core.contracts.api.SessionListFilter
import persona.core.contracts.api.SessionListPage
import java.io.IOException

class RealCollabCandidatesTest {
    private val laptop = Machine("a", name = "Laptop", online = true)
    private val desktop = Machine("b", name = "Desktop", online = true)
    private val chat = Session("a", "chat", title = "Review notes")
    private val first = Session("a", "shared", title = "Review plan")
    private val second = Session("b", "shared", title = "Review changes")

    private fun picker(
        transport: ChatTransport,
        chats: List<Session> = emptyList(),
        machines: List<Machine> = listOf(laptop, desktop),
        scoped: Boolean = true,
        roster: ManagerRoster? = null,
        current: () -> Boolean = { true },
    ) = RealCollabCandidates(
        managerId = "selected",
        transport = transport,
        conversations = {
            assertEquals("selected", currentCoroutineContext()[RequestManager]?.id)
            chats
        },
        machines = { machines },
        features = { if (scoped) setOf("sessions_manager") else emptySet() },
        roster = { roster },
        isCurrent = current,
    )

    private fun pages(
        read: suspend (SessionListFilter, String?) -> SessionListPage,
    ) = object : ChatTransport by FakeChatTransport() {
        override suspend fun sessionPage(filter: SessionListFilter, cursor: String?, since: String?): SessionListPage {
            assertNull(since)
            assertEquals("selected", currentCoroutineContext()[RequestManager]?.id)
            return read(filter, cursor)
        }

        override suspend fun sessions(): List<Session> = error("Unexpected legacy read")
    }

    @Test fun independentSearchKeepsTheManagerAndBothMachinesAcrossPages() = runTest {
        val cursors = mutableListOf<String?>()
        val hub = pages { filter, cursor ->
            assertEquals(SessionListFilter(query = "Review", roots = false), filter)
            cursors += cursor
            when (cursor) {
                null -> SessionListPage(listOf(chat, first), hasMore = true, nextCursor = "next")
                "next" -> SessionListPage(listOf(first, second, second.copy(sessionId = "excluded", manager = "other")))
                else -> error("Unexpected cursor")
            }
        }
        val result = withContext(RequestManager("other")) {
            picker(hub, chats = listOf(chat, chat, chat.copy(sessionId = "extra", title = "Other"))).list(" Review ")
        }
        assertEquals(listOf(null, "next"), cursors)
        assertEquals(listOf(chat.key, first.key, second.key), result.map { it.key })
        assertEquals(listOf(true, false, false), result.map { it.persona })
        assertEquals(listOf("Laptop", "Laptop", "Desktop"), result.map { it.machineName })
        assertTrue(result.all { it.available })
    }

    @Test fun computerNameSearchAlsoFindsRowsWhoseTitleDoesNotMatch() = runTest {
        val hub = pages { filter, _ ->
            assertEquals("", filter.query)
            SessionListPage(listOf(first, second))
        }
        assertEquals(listOf(second.key), picker(hub, chats = listOf(chat)).list("DESK").map { it.key })
    }

    @Test fun longQueriesRespectTheHubLimitWithoutSplittingUnicodeCharacters() = runTest {
        val prefix = "𐐀".repeat(256)
        val row = first.copy(title = prefix + "x")
        val queries = mutableListOf<String>()
        val hub = pages { filter, _ ->
            queries += filter.query
            SessionListPage(listOf(row, second))
        }
        val source = picker(hub)
        assertEquals(listOf(first.key), source.list(prefix).map { it.key })
        assertEquals(listOf(first.key), source.list(row.title).map { it.key })
        assertEquals(listOf(prefix, ""), queries)
    }

    @Test fun equalTitlesOnEquallyNamedComputersHaveDistinctLocalLabels() = runTest {
        val hub = pages { _, _ -> SessionListPage(listOf(first, second.copy(title = first.title), first.copy(sessionId = "unique"))) }
        val rows = picker(hub, machines = listOf(laptop, desktop.copy(name = laptop.name))).list("")
        assertEquals(3, rows.map { it.machineName }.distinct().size)
        assertTrue(rows.all { it.title == first.title })
    }

    @Test fun identicalShortAddressesStayDistinctWhenPageOrderChanges() = runTest {
        val left = first.copy(machineId = "studio-east-01-main", sessionId = "session-log-review")
        val right = left.copy(machineId = "studio-east-02-main")
        val other = left.copy(sessionId = "session-api-review")
        val machines = listOf(laptop.copy(id = left.machineId), laptop.copy(id = right.machineId))
        val sessions = listOf(left, right, other)
        suspend fun labels(input: List<Session>) =
            picker(pages { _, _ -> SessionListPage(input) }, machines = machines).list("")
                .associate { it.key to it.machineName }

        val names = labels(sessions)
        assertEquals(sessions.map { it.key }, names.keys.toList())
        assertEquals(3, names.values.distinct().size)
        assertEquals(names, labels(sessions.reversed()))
    }

    @Test fun ambiguousPersonaIdsCannotSilentlyTargetTheWrongMachine() = runTest {
        val duplicate = chat.copy(machineId = "b")
        val hub = pages { _, _ -> SessionListPage(sessions = listOf(chat, duplicate, first, second)) }
        val result = picker(hub, chats = listOf(chat, duplicate)).list("")
        assertEquals(listOf(first.key, second.key), result.map { it.key })
    }

    @Test fun legacySearchRequiresPositiveOwnershipWithoutAServerFilter() = runTest {
        val hub = FakeChatTransport().apply {
            listFetch = {
                assertEquals("", currentCoroutineContext()[RequestManager]?.id)
                listOf(first, second, second.copy(sessionId = "explicit", manager = "selected"),
                    first.copy(sessionId = "foreign", manager = "other"), first.copy(sessionId = "unrelated", title = "Design"))
            }
        }
        val multi = ManagerRoster(listOf(HubManager("other"), HubManager("selected")), defaultId = "other")
        val devices = listOf(laptop.copy(manager = "selected"), desktop)
        val result = picker(hub, machines = devices, scoped = false, roster = multi).list("review")
        assertEquals(listOf(first.key, SessionKey("b", "explicit")), result.map { it.key })
        val unknown = picker(hub, scoped = false).list("review")
        assertEquals(listOf(SessionKey("b", "explicit")), unknown.map { it.key })
        val single = ManagerRoster(listOf(HubManager("selected")), defaultId = "selected")
        assertEquals(3, picker(hub, scoped = false, roster = single).list("review").size)
    }

    @Test fun concealedOrMismatchedSessionsCannotReappearAsCodingAgents() = runTest {
        val hidden = chat.copy(archived = true)
        val hub = pages { _, _ -> SessionListPage(listOf(
            chat, second.copy(manager = "selected"), first.copy(assistant = true), first.copy(guest = true),
            first.copy(hiddenByDirectory = true), first.copy(isSubagent = true), first.copy(deleted = true),
            first.copy(status = "blocked", askingParentSessionId = "parent"),
            first.copy(space = "private"), first.copy(machineId = "a~g12345678"), first.copy(sessionId = ""),
        )) }
        val result = picker(hub, chats = listOf(hidden, chat.copy(manager = "other")),
            machines = listOf(laptop, desktop.copy(manager = "other"))).list("")
        assertTrue(result.isEmpty())
    }

    @Test fun releasedPersonaProcessesMayResumeButReadOnlySideChatsAreNotTargets() = runTest {
        val released = chat.copy(assistant = true, status = "offline")
        val aside = chat.copy(assistant = true, sessionId = "side", origin = "aside")
        val hub = pages { _, _ -> SessionListPage(sessions = listOf(released, aside)) }
        val result = picker(hub, chats = listOf(released, aside)).list("")
        assertEquals(released.key, result.single().key)
        assertTrue(result.single().available)
        val offline = picker(hub, chats = listOf(released), machines = listOf(laptop.copy(online = false)))
        assertTrue(offline.list("").none { it.available })
    }

    @Test fun switchedPersonaUsesTheActiveComputerWithoutChangingIdentityOrOwner() = runTest {
        val moved = JsonCodec.decodeFromString<Session>(
            """{"machine_id":"a","session_id":"chat","title":"Notes","assistant":true,"execution_machine_id":"b"}""",
        )
        val hub = pages { _, _ -> SessionListPage(listOf(moved)) }
        suspend fun find(a: Machine, b: Machine) = picker(hub, listOf(moved), listOf(a, b)).list("")
        val result = find(laptop.copy(online = false), desktop).single()
        assertEquals(chat.key, result.key)
        assertTrue(result.persona && result.available)
        assertEquals("Desktop", result.machineName)
        assertTrue(find(laptop, desktop.copy(online = false)).none { it.available })
        assertTrue(find(laptop, desktop.copy(manager = "other")).isEmpty())
        assertTrue(find(laptop.copy(manager = "other"), desktop).isEmpty())
        assertTrue(find(laptop, desktop.copy(trust = "pending")).isEmpty())
        assertTrue(picker(hub, listOf(moved.copy(executionMachineId = "b~g12345678"))).list("").isEmpty())
    }

    @Test fun offlineAndReadOnlySeatsAreVisibleButUnavailable() = runTest {
        val rows = listOf(second, first.copy(sessionId = "starting", starting = true),
            first.copy(sessionId = "stopped", status = "offline"), first.copy(sessionId = "restricted", sourceKind = "runtime"),
            first.copy(sessionId = "read-only", capabilities = SessionCapabilities(read = true)),
            first.copy(machineId = "absent"))
        val hub = pages { _, _ -> SessionListPage(rows) }
        val result = picker(hub, machines = listOf(laptop, desktop.copy(online = false))).list("")
        assertEquals(rows.map { it.key }, result.map { it.key })
        assertTrue(result.none { it.available })
    }

    @Test fun expiryDiscardsTheFirstSnapshotAndRestartsOnlyOnce() = runTest {
        var calls = 0
        val hub = pages { _, cursor ->
            calls++
            when {
                cursor == null -> SessionListPage(listOf(if (calls == 1) first else second), hasMore = true, nextCursor = "page")
                calls == 2 -> throw SessionListExpired()
                else -> SessionListPage()
            }
        }
        assertEquals(listOf(second.key), picker(hub).list("").map { it.key })
        assertEquals(4, calls)

        var attempts = 0
        val expiring = pages { _, cursor ->
            attempts++
            if (cursor == null) SessionListPage(hasMore = true, nextCursor = "page") else throw SessionListExpired()
        }
        assertTrue(runCatching { picker(expiring).list("") }.exceptionOrNull() is SessionListExpired)
        assertEquals(4, attempts)
    }

    @Test fun invalidCursorsAndNetworkErrorsDoNotReturnPartialResults() = runTest {
        for (cursor in listOf(null, "", "cycle")) {
            var count = 0
            val hub = pages { _, _ ->
                check(++count <= 2)
                SessionListPage(listOf(first), hasMore = true, nextCursor = cursor)
            }
            assertTrue(runCatching { picker(hub).list("") }.exceptionOrNull() is IllegalArgumentException)
        }
        val broken = pages { _, cursor ->
            if (cursor == null) SessionListPage(listOf(first), hasMore = true, nextCursor = "page") else throw IOException()
        }
        assertTrue(runCatching { picker(broken).list("") }.exceptionOrNull() is IOException)
    }

    @Test fun switchingPairingOrManagerWhileReadingRetiresTheResult() = runTest {
        var active = true
        val hub = pages { _, cursor ->
            assertNull(cursor)
            active = false
            SessionListPage(listOf(first), hasMore = true, nextCursor = "ignored")
        }
        val failure = runCatching { picker(hub, current = { active }).list("") }.exceptionOrNull()
        assertTrue(failure is CancellationException)
    }
}
