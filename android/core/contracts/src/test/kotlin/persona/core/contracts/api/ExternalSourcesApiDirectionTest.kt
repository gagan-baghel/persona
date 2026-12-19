package persona.core.contracts.api

import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.JsonCodec

class ExternalSourcesApiDirectionTest {
    private open class MinimalApi : ExternalSourcesApi {
        override suspend fun listBindings(
            targetKind: String?,
            targetId: String?,
            provider: String?,
            externalRef: ExternalRef?,
        ) = emptyList<ExternalBinding>()

        override suspend fun saveBinding(input: ExternalBindingInput, id: String?) =
            throw UnsupportedOperationException()

        override suspend fun deleteBinding(id: String) = Unit
        override suspend fun lookupBindings(externalRef: ExternalRef) = ExternalBindingLookup()
        override suspend fun bindingSummary(
            provider: String?,
            channel: String?,
            range: ExternalSummaryRange,
            window: ExternalSummaryWindow?,
        ) = ExternalBindingSummary()

        override suspend fun readPolicy(externalRef: ExternalRef) = ExternalScopedPolicy(externalRef)
        override suspend fun readPoliciesBatch(externalRefs: List<ExternalRef>) = ExternalPolicyBatchReadResponse()
        override suspend fun savePolicy(externalRef: ExternalRef, policy: ExternalPolicy) =
            ExternalScopedPolicy(externalRef, policy)

        override suspend fun effectivePolicy(externalRef: ExternalRef, bindingId: String?) =
            ExternalEffectivePolicy(externalRef)

        override suspend fun directions() = emptyList<ExternalDirectionInfo>()
    }

    @Test fun defaultDirectionMethodsThrowUnsupportedForExistingFakes() = runBlocking {
        val api: ExternalSourcesApi = MinimalApi()
        assertTrue(runCatching { api.readDirectionDetail("d-1") }.exceptionOrNull() is UnsupportedOperationException)
        assertTrue(runCatching { api.renameDirection("d-1", "New") }.exceptionOrNull() is UnsupportedOperationException)
        assertTrue(runCatching { api.updateDirectionNotes("d-1", "Notes", null) }.exceptionOrNull() is UnsupportedOperationException)
        assertTrue(runCatching { api.fileSessionToDirection("m-1", "s-1", "d-1") }.exceptionOrNull() is UnsupportedOperationException)
    }

    @Test fun managerScopedWrapperForwardsAllDirectionMethodsWithRequestManager() = runBlocking {
        val seenManagers = mutableListOf<String?>()
        val recording = object : MinimalApi() {
            override suspend fun readDirectionDetail(id: String, before: String?, limit: Int?): DirectionDetailRead {
                seenManagers.add(currentCoroutineContext()[RequestManager]?.id)
                return DirectionDetailRead(id = id, name = "Launch")
            }

            override suspend fun renameDirection(id: String, name: String): String {
                seenManagers.add(currentCoroutineContext()[RequestManager]?.id)
                return name
            }

            override suspend fun updateDirectionNotes(id: String, notes: String, notesAt: String?): DirectionNotesResult {
                seenManagers.add(currentCoroutineContext()[RequestManager]?.id)
                return DirectionNotesResult(notes = notes, notesAt = notesAt)
            }

            override suspend fun fileSessionToDirection(
                machineId: String,
                sessionId: String,
                direction: String?,
            ): DirectionFilingResult {
                seenManagers.add(currentCoroutineContext()[RequestManager]?.id)
                return DirectionFilingResult(direction = direction, previous = null, changed = true)
            }
        }

        val scoped = recording.forManager("m-work")
        assertEquals("Launch", scoped.readDirectionDetail("d-1", before = "t-0", limit = 20).name)
        assertEquals("Renamed", scoped.renameDirection("d-1", "Renamed"))
        assertEquals("Body", scoped.updateDirectionNotes("d-1", "Body", "2026-12-10T00:00:00Z").notes)
        assertTrue(scoped.fileSessionToDirection("mac-1", "s-1", "d-2").changed)
        assertEquals(listOf("m-work", "m-work", "m-work", "m-work"), seenManagers)
    }

    @Test fun decodesDirectionDetailReadAndErrorPredicates() {
        val raw = """
            {
              "id": "dir-1",
              "name": "Roadmap",
              "notes": "Keep releases small.",
              "notes_at": "2026-12-10T08:00:00.123Z",
              "sessions": [
                {"machine_id": "mac-1", "session_id": "s-1", "title": "Build", "source": "owner", "at": "2026-12-10T07:00:00Z", "state": "working"}
              ],
              "ended_tasks": [
                {"id": "t-done", "title": "Ship v1", "state": "done", "done_at": "2026-12-09T12:00:00Z"},
                {"id": "t-cancel", "title": "Drop legacy", "state": "cancelled", "cancelled_at": "2026-12-08T12:00:00Z"}
              ],
              "more": true,
              "sessions_unavailable": false
            }
        """.trimIndent()
        val detail = JsonCodec.decodeFromString<DirectionDetailRead>(raw)
        assertEquals("dir-1", detail.id)
        assertEquals("Roadmap", detail.name)
        assertEquals("Keep releases small.", detail.notes)
        assertEquals("2026-12-10T08:00:00.123Z", detail.notesAt)
        assertFalse(detail.isEnded)
        assertEquals(1, detail.sessions.size)
        assertEquals("mac-1/s-1", detail.sessions[0].key)
        assertEquals(2, detail.endedTasks.size)
        assertFalse(detail.endedTasks[0].isCancelled)
        assertTrue(detail.endedTasks[1].isCancelled)
        assertTrue(detail.more)

        val filing = JsonCodec.decodeFromString<DirectionFilingResult>("""{"direction":null,"previous":"dir-1","changed":true}""")
        assertNull(filing.direction)
        assertEquals("dir-1", filing.previous)
        assertTrue(filing.changed)

        val coded404NotFound = object : Exception("missing"), HubCodedFailure {
            override val status = 404
            override val code = "not_found"
        }
        val coded404Direction = object : Exception("gone"), HubCodedFailure {
            override val status = 404
            override val code = "direction_not_found"
        }
        val coded403 = object : Exception("forbidden"), HubCodedFailure {
            override val status = 403
            override val code = "full_access_required"
        }
        assertTrue(isDirectionSessionsUnsupported(UnsupportedOperationException("old")))
        assertTrue(isDirectionSessionsUnsupported(coded404NotFound))
        assertFalse(isDirectionSessionsUnsupported(coded404Direction))
        assertTrue(isDirectionNotFound(coded404Direction))
        assertFalse(isDirectionNotFound(coded404NotFound))
        assertTrue(isDirectionWriteForbidden(coded403))
    }
}
