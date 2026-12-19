package persona.core.hub

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withContext
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import okhttp3.OkHttpClient
import okhttp3.mockwebserver.MockResponse
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.DirectionNotesConflictException
import persona.core.contracts.api.EXTERNAL_POLICY_BATCH_MAX
import persona.core.contracts.api.ExternalBindingInput
import persona.core.contracts.api.ExternalNode
import persona.core.contracts.api.ExternalPolicy
import persona.core.contracts.api.ExternalPreFilter
import persona.core.contracts.api.ExternalRef
import persona.core.contracts.api.ExternalSourcesErrorCodes
import persona.core.contracts.api.ExternalSummaryRange
import persona.core.contracts.api.ExternalSummaryWindow
import persona.core.contracts.api.RequestManager
import persona.core.contracts.api.isExternalSourcesUnsupported
import persona.core.hub.ProtocolCompatibilityMockServer as MockWebServer

class ExternalSourcesHttpTest {
    private fun bodyJson(request: okhttp3.mockwebserver.RecordedRequest) =
        JsonCodec.parseToJsonElement(request.body.readUtf8()).jsonObject

    @Test fun listsCreatesUpdatesDeletesAndLooksUpBindingsWithManagerScoping() = runBlocking {
        MockWebServer().use { server ->
            val ref = ExternalRef("lark", "2", ExternalNode("chat", "oc_1"), ExternalNode("thread", "t_9"))
            val repo = HttpExternalSourcesRepository(server.url("/").toString(), "tok-1", OkHttpClient())
            val scoped = repo.forManager("m-work")

            server.enqueue(MockResponse().setBody("""{"bindings":[{"id":"b-1","external_ref":{"provider":"lark","channel":"2"},"target_kind":"direction","target_id":"dir-1","policy":{"mode":"digest"}}]}"""))
            val listed = scoped.listBindings(targetKind = "direction", targetId = "dir-1", provider = "lark", externalRef = ref)
            val listReq = server.takeRequest()
            assertEquals("GET", listReq.method)
            assertEquals("/api/v1/assistant/external-source-bindings", listReq.requestUrl?.encodedPath)
            assertEquals("direction", listReq.requestUrl?.queryParameter("target_kind"))
            assertEquals("dir-1", listReq.requestUrl?.queryParameter("target_id"))
            assertEquals("lark", listReq.requestUrl?.queryParameter("provider"))
            assertEquals(ref.toWireJson().toString(), listReq.requestUrl?.queryParameter("external_ref"))
            assertEquals("m-work", listReq.getHeader(ManagerHeader))
            assertEquals("Bearer tok-1", listReq.getHeader("Authorization"))
            assertEquals(1, listed.size)
            assertEquals("b-1", listed[0].id)

            server.enqueue(MockResponse().setBody("""{"id":"b-2","external_ref":{"provider":"lark","channel":"2"},"target_kind":"todo","target_id":"t-1","policy":{"pre_filter":{}}}"""))
            val created = scoped.saveBinding(
                ExternalBindingInput(
                    externalRef = ExternalRef("lark", "2"),
                    targetKind = "todo",
                    targetId = "t-1",
                    policy = ExternalPolicy(preFilter = ExternalPreFilter()),
                ),
            )
            val createReq = server.takeRequest()
            assertEquals("POST", createReq.method)
            assertEquals("/api/v1/assistant/external-source-bindings", createReq.requestUrl?.encodedPath)
            assertEquals("{}", bodyJson(createReq)["policy"]?.jsonObject?.get("pre_filter").toString())
            assertEquals("b-2", created.id)

            server.enqueue(MockResponse().setBody("""{"id":"b/2","external_ref":{"provider":"lark","channel":"2"},"target_kind":"todo","target_id":"t-1","policy":{"mode":"realtime"}}"""))
            scoped.saveBinding(
                ExternalBindingInput(
                    externalRef = ExternalRef("lark", "2"),
                    targetKind = "todo",
                    targetId = "t-1",
                    policy = ExternalPolicy(mode = "realtime"),
                ),
                id = "b/2",
            )
            val updateReq = server.takeRequest()
            assertEquals("PUT", updateReq.method)
            assertEquals("/api/v1/assistant/external-source-bindings/b%2F2", updateReq.requestUrl?.encodedPath)

            server.enqueue(MockResponse().setResponseCode(204))
            scoped.deleteBinding("b/2")
            val deleteReq = server.takeRequest()
            assertEquals("DELETE", deleteReq.method)
            assertEquals("/api/v1/assistant/external-source-bindings/b%2F2", deleteReq.requestUrl?.encodedPath)

            server.enqueue(MockResponse().setBody("""{"path":[{"provider":"lark","channel":"2"}],"matches":[{"external_ref":{"provider":"lark","channel":"2"},"target_kind":"todo","target_id":"t-1","source":"explicit","binding_id":"b-1"}]}"""))
            val lookup = scoped.lookupBindings(ExternalRef("lark", "2"))
            val lookupReq = server.takeRequest()
            assertEquals("/api/v1/assistant/external-source-bindings/lookup", lookupReq.requestUrl?.encodedPath)
            assertEquals(1, lookup.matches.size)
        }
    }

    @Test fun omitsManagerHeaderForDefaultPinnedAndHonorsCoroutineRequestManager() = runBlocking {
        MockWebServer().use { server ->
            val repo = HttpExternalSourcesRepository(server.url("/").toString(), "tok-1", OkHttpClient())

            server.enqueue(MockResponse().setBody("""{"bindings":[]}"""))
            repo.forManager("").bindingSummary(provider = "github", range = ExternalSummaryRange.Active, window = ExternalSummaryWindow(5, 0))
            val defaultReq = server.takeRequest()
            assertNull(defaultReq.getHeader(ManagerHeader))
            assertEquals("github", defaultReq.requestUrl?.queryParameter("provider"))
            assertEquals("5", defaultReq.requestUrl?.queryParameter("limit"))
            assertEquals("0", defaultReq.requestUrl?.queryParameter("offset"))
            assertNull(defaultReq.requestUrl?.queryParameter("include_done"))
            assertNull(defaultReq.requestUrl?.queryParameter("done_only"))

            server.enqueue(MockResponse().setBody("""{"bindings":[],"done_only_supported":true}"""))
            withContext(RequestManager("m-ctx")) {
                repo.bindingSummary(range = ExternalSummaryRange.Finished, window = ExternalSummaryWindow(10, 5))
            }
            val finishedReq = server.takeRequest()
            assertEquals("m-ctx", finishedReq.getHeader(ManagerHeader))
            assertEquals("true", finishedReq.requestUrl?.queryParameter("done_only"))
            assertEquals("10", finishedReq.requestUrl?.queryParameter("limit"))
            assertEquals("5", finishedReq.requestUrl?.queryParameter("offset"))
        }
    }

    @Test fun batchPolicyReadsChunkDeduplicateAndFallbackOnOlderHub() = runBlocking {
        MockWebServer().use { server ->
            val repo = HttpExternalSourcesRepository(server.url("/").toString(), "tok-1", OkHttpClient())
            val manyRefs = (1..(EXTERNAL_POLICY_BATCH_MAX + 2)).map { ExternalRef("lark", "ch-$it") } + ExternalRef("lark", "ch-1")

            server.enqueue(MockResponse().setBody("""{"policies":[{"external_ref":{"provider":"lark","channel":"ch-1"},"policy":{"mode":"digest"}}]}"""))
            server.enqueue(MockResponse().setBody("""{"policies":[{"external_ref":{"provider":"lark","channel":"ch-101"},"policy":{"mode":"realtime"}}]}"""))
            val batch = repo.readPoliciesBatch(manyRefs)
            assertEquals(2, batch.policies.size)
            val firstReq = server.takeRequest()
            val secondReq = server.takeRequest()
            assertEquals("POST", firstReq.method)
            assertEquals("/api/v1/assistant/external-source-policies/batch", firstReq.requestUrl?.encodedPath)
            assertEquals(EXTERNAL_POLICY_BATCH_MAX, bodyJson(firstReq)["external_refs"]?.jsonArray?.size)
            assertEquals(2, bodyJson(secondReq)["external_refs"]?.jsonArray?.size)

            // Now simulate an older hub returning 405 on /batch and verify remembered GET fallback.
            val fallbackRepo = HttpExternalSourcesRepository(server.url("/").toString(), "tok-1", OkHttpClient())
            val refs = listOf(ExternalRef("github"), ExternalRef("lark"))
            server.enqueue(MockResponse().setResponseCode(405).setBody("""{"error":"method not allowed"}"""))
            server.enqueue(MockResponse().setBody("""{"external_ref":{"provider":"github"},"policy":{"mode":"realtime"}}"""))
            server.enqueue(MockResponse().setBody("""{"external_ref":{"provider":"lark"},"policy":{"mode":"off"}}"""))
            val firstFallback = fallbackRepo.readPoliciesBatch(refs)
            assertEquals(2, firstFallback.policies.size)
            assertEquals("POST", server.takeRequest().method)
            assertEquals("GET", server.takeRequest().method)
            assertEquals("GET", server.takeRequest().method)

            // Subsequent batch call skips POST /batch completely.
            server.enqueue(MockResponse().setBody("""{"external_ref":{"provider":"github"},"policy":{"mode":"digest"}}"""))
            val secondFallback = fallbackRepo.readPoliciesBatch(listOf(ExternalRef("github")))
            assertEquals("digest", secondFallback.policies.single().policy.mode)
            assertEquals("GET", server.takeRequest().method)
        }
    }

    @Test fun readsEffectivePoliciesDirectionsTodosAndEnforcesCheckScope() = runBlocking {
        MockWebServer().use { server ->
            var current = true
            val repo = HttpExternalSourcesRepository(server.url("/").toString(), "tok-1", OkHttpClient(), isCurrent = { current })

            server.enqueue(MockResponse().setBody("""{"external_ref":{"provider":"github"},"policy":{"mode":"digest","digest_interval_minutes":30},"provenance":{"mode":{"source":"channel"}}}"""))
            val eff = repo.effectivePolicy(ExternalRef("github"), bindingId = "b-9")
            val effReq = server.takeRequest()
            assertEquals("/api/v1/assistant/external-source-policies/effective", effReq.requestUrl?.encodedPath)
            assertEquals("b-9", effReq.requestUrl?.queryParameter("binding_id"))
            assertEquals(30, eff.policy.digestIntervalMinutes)

            server.enqueue(MockResponse().setBody("""{"external_ref":{"provider":"github"},"policy":{"mode":"realtime"}}"""))
            val saved = repo.savePolicy(ExternalRef("github"), ExternalPolicy(mode = "realtime"))
            val putReq = server.takeRequest()
            assertEquals("PUT", putReq.method)
            assertEquals("realtime", saved.policy.mode)

            server.enqueue(MockResponse().setBody("""{"leaders":[{"id":"dir-1","name":"Launch"},{"id":"dir-old","title":"Old","ended":true}]}"""))
            val dirs = repo.directions()
            assertEquals(listOf("dir-1", "dir-old"), dirs.map { it.id })
            assertEquals("Launch", dirs[0].displayTitle)

            server.enqueue(MockResponse().setBody("""{"todos":[{"id":"t-1","title":"Mine","manager":"m-work"},{"id":"t-2","title":"Other","manager":"assistant"}]}"""))
            val todos = repo.forManager("m-work").todos()
            assertEquals(listOf("t-1"), todos.map { it.id })

            // Domain error vs bare 404 unsupported
            server.enqueue(MockResponse().setResponseCode(409).setBody("""{"error":"duplicate","code":"${ExternalSourcesErrorCodes.BINDING_EXISTS}"}"""))
            val dupErr = runCatching {
                repo.saveBinding(ExternalBindingInput(ExternalRef("github"), "direction", "dir-1"))
            }.exceptionOrNull() as HubFailure
            assertEquals(ExternalSourcesErrorCodes.BINDING_EXISTS, dupErr.code)
            assertFalse(isExternalSourcesUnsupported(dupErr))

            server.enqueue(MockResponse().setResponseCode(404).setBody("404 page not found"))
            val missingErr = runCatching { repo.bindingSummary() }.exceptionOrNull()!!
            assertTrue(isExternalSourcesUnsupported(missingErr))

            // checkScope cancels immediately when pairing changes
            current = false
            val cancelled = runCatching { repo.directions() }.exceptionOrNull()
            assertTrue(cancelled is CancellationException)
        }
    }

    @Test fun readsDirectionDetailRenamesEditsNotesWithConflictAndFilesSessions() = runBlocking {
        MockWebServer().use { server ->
            val repo = HttpExternalSourcesRepository(server.url("/").toString(), "tok-1", OkHttpClient())
            val scoped = repo.forManager("m-work")

            // GET /api/v1/assistant/directions/{id}?before=...&limit=...
            server.enqueue(
                MockResponse().setBody(
                    """
                    {
                      "id": "dir-1",
                      "name": "Product launch",
                      "notes": "Ship small PRs.",
                      "notes_at": "2026-12-10T10:00:00.123Z",
                      "sessions": [
                        {"machine_id": "mac-1", "session_id": "s-1", "title": "Build", "source": "owner", "at": "2026-12-10T09:00:00Z", "state": "working"}
                      ],
                      "ended_tasks": [
                        {"id": "t-done", "title": "Draft spec", "state": "done", "done_at": "2026-12-09T12:00:00Z"}
                      ],
                      "more": true,
                      "sessions_unavailable": false
                    }
                    """.trimIndent(),
                ),
            )
            val detail = scoped.readDirectionDetail("dir-1", before = "t-prev", limit = 15)
            val detailReq = server.takeRequest()
            assertEquals("GET", detailReq.method)
            assertEquals("/api/v1/assistant/directions/dir-1", detailReq.requestUrl?.encodedPath)
            assertEquals("t-prev", detailReq.requestUrl?.queryParameter("before"))
            assertEquals("15", detailReq.requestUrl?.queryParameter("limit"))
            assertEquals("m-work", detailReq.getHeader(ManagerHeader))
            assertEquals("Product launch", detail.name)
            assertEquals("Ship small PRs.", detail.notes)
            assertEquals("2026-12-10T10:00:00.123Z", detail.notesAt)
            assertEquals(1, detail.sessions.size)
            assertEquals("s-1", detail.sessions[0].sessionId)
            assertEquals(1, detail.endedTasks.size)
            assertTrue(detail.more)

            // PUT /api/v1/assistant/directions/{id}/name
            server.enqueue(MockResponse().setBody("""{"name":"Launch Q1"}"""))
            val renamed = scoped.renameDirection("dir-1", "  Launch   Q1  ")
            val renameReq = server.takeRequest()
            assertEquals("PUT", renameReq.method)
            assertEquals("/api/v1/assistant/directions/dir-1/name", renameReq.requestUrl?.encodedPath)
            assertEquals("Launch Q1", bodyJson(renameReq)["name"]?.jsonPrimitive?.content)
            assertEquals("Launch Q1", renamed)

            // Blank name rejected locally before HTTP
            assertTrue(runCatching { scoped.renameDirection("dir-1", "   ") }.exceptionOrNull() is IllegalArgumentException)

            // PUT /api/v1/assistant/directions/{id}/notes with explicit null notes_at
            server.enqueue(MockResponse().setBody("""{"notes":"First notes","notes_at":"2026-12-10T10:05:00.000Z"}"""))
            val savedFirst = scoped.updateDirectionNotes("dir-1", "First notes", null)
            val firstNotesReq = server.takeRequest()
            assertEquals("PUT", firstNotesReq.method)
            assertEquals("/api/v1/assistant/directions/dir-1/notes", firstNotesReq.requestUrl?.encodedPath)
            val firstBody = bodyJson(firstNotesReq)
            assertEquals("First notes", firstBody["notes"]?.jsonPrimitive?.content)
            assertEquals(JsonNull, firstBody["notes_at"])
            assertEquals("2026-12-10T10:05:00.000Z", savedFirst.notesAt)

            // PUT /api/v1/assistant/directions/{id}/notes -> 409 notes_changed throws DirectionNotesConflictException
            server.enqueue(
                MockResponse().setResponseCode(409).setBody(
                    """{"error":"Notes changed elsewhere","code":"notes_changed","notes":"Server version","notes_at":"2026-12-10T10:06:00.000Z"}""",
                ),
            )
            val conflict = runCatching {
                scoped.updateDirectionNotes("dir-1", "Local draft", "2026-12-10T10:05:00.000Z")
            }.exceptionOrNull() as DirectionNotesConflictException
            val conflictReq = server.takeRequest()
            assertEquals("2026-12-10T10:05:00.000Z", bodyJson(conflictReq)["notes_at"]?.jsonPrimitive?.content)
            assertEquals("Server version", conflict.currentNotes)
            assertEquals("2026-12-10T10:06:00.000Z", conflict.currentNotesAt)

            // PUT /api/v1/assistant/sessions/{mid}/{sid}/direction (move, strip group suffix, undo with explicit null)
            server.enqueue(MockResponse().setBody("""{"direction":"dir-2","previous":"dir-1","changed":true}"""))
            val moved = scoped.fileSessionToDirection("mac-1~g1234abcd", "s-1", "dir-2")
            val moveReq = server.takeRequest()
            assertEquals("PUT", moveReq.method)
            assertEquals("/api/v1/assistant/sessions/mac-1/s-1/direction", moveReq.requestUrl?.encodedPath)
            assertEquals("dir-2", bodyJson(moveReq)["direction"]?.jsonPrimitive?.content)
            assertEquals("dir-2", moved.direction)
            assertEquals("dir-1", moved.previous)
            assertTrue(moved.changed)

            server.enqueue(MockResponse().setBody("""{"direction":null,"previous":"dir-2","changed":true}"""))
            val undone = scoped.fileSessionToDirection("mac-1", "s-1", null)
            val undoReq = server.takeRequest()
            assertEquals(JsonNull, bodyJson(undoReq)["direction"])
            assertNull(undone.direction)
            assertEquals("dir-2", undone.previous)
            assertTrue(undone.changed)
        }
    }
}
