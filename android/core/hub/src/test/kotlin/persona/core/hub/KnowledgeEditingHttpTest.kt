package persona.core.hub

import kotlinx.coroutines.runBlocking
import okhttp3.OkHttpClient
import okhttp3.mockwebserver.MockResponse
import org.junit.Assert.*
import org.junit.Test
import persona.core.contracts.HubScope
import persona.core.contracts.api.*
import persona.core.hub.ProtocolCompatibilityMockServer as MockWebServer

class KnowledgeEditingHttpTest {
    @Test fun entryWithQuerySendsQueryParamAndDecodesMatchesAndInbox() = runBlocking {
        MockWebServer().use { server ->
            val repo = HttpKnowledgeRepository(HubScope("demo", "gen"), server.url("/").toString(), "tok", OkHttpClient(), { true })
            server.enqueue(
                MockResponse().setBody(
                    """
                    {
                      "detail": {"kind": "chats", "id": "team-chat", "path": "data/chats/team-chat"},
                      "matches": [{"path": "chats/team-chat/summary.md", "n": 4, "line": "- Release readiness"}],
                      "inbox": [{"id": "in-1", "title": "Release sign-off", "status": "action", "tier": "action", "updated_at": "2026-12-14T10:00:00Z"}]
                    }
                    """.trimIndent(),
                ),
            )
            val response = repo.entryWithQuery(KnowledgeKind.Chats, "team-chat", "  release readiness ")
            val req = server.takeRequest()
            assertEquals("/api/v1/kb/chats/team-chat", req.requestUrl?.encodedPath)
            assertEquals("release readiness", req.requestUrl?.queryParameter("q"))
            assertEquals(1, response.matches?.size)
            assertEquals("- Release readiness", response.matches?.single()?.line)
            assertEquals("in-1", response.inbox?.single()?.id)

            // Blank query omits ?q=
            server.enqueue(MockResponse().setBody("""{"detail":{"kind":"chats","id":"team-chat","path":"x"}}"""))
            repo.entryWithQuery(KnowledgeKind.Chats, "team-chat", "   ")
            assertNull(server.takeRequest().requestUrl?.queryParameter("q"))
        }
    }

    @Test fun updateEntrySendsPutBodyAndDecodesUndoAndTree() = runBlocking {
        MockWebServer().use { server ->
            val repo = HttpKnowledgeRepository(HubScope("demo", "gen"), server.url("/").toString(), "tok", OkHttpClient(), { true })
            server.enqueue(
                MockResponse().setBody(
                    """
                    {
                      "id": "weather",
                      "undo": {"parent": "old-parent"},
                      "tree": {"parent": {"id": "mobile", "name": "Mobile"}, "ancestors": [{"id": "mobile", "name": "Mobile"}], "children": [], "milestones": [], "parent_locked": true, "depth": 2}
                    }
                    """.trimIndent(),
                ),
            )
            val answer = repo.updateEntry(KnowledgeKind.Projects, "weather", KnowledgeUpdate(parent = "mobile"))
            val put = server.takeRequest()
            assertEquals("PUT", put.method)
            assertEquals("/api/v1/kb/projects/weather", put.path)
            assertEquals("""{"parent":"mobile"}""", put.body.readUtf8())
            assertEquals("weather", answer.id)
            assertEquals("old-parent", answer.undo?.parent)
            assertEquals("mobile", answer.tree?.parent?.id)
            assertTrue(answer.tree?.parentLocked == true)
        }
    }

    @Test fun projectLessonsListEditDeleteAndHandle409LessonChanged() = runBlocking {
        MockWebServer().use { server ->
            val repo = HttpKnowledgeRepository(HubScope("demo", "gen"), server.url("/").toString(), "tok", OkHttpClient(), { true })

            server.enqueue(
                MockResponse().setBody(
                    """{"enabled":true,"lessons":[{"id":"l1","kind":"repeated_mistake","text":"Check dark mode","seen":2,"stale":false,"edited":false,"sources":[]}]}""",
                ),
            )
            val listed = repo.projectLessons("weather")
            val getReq = server.takeRequest()
            assertEquals("GET", getReq.method)
            assertEquals("/api/v1/kb/projects/weather/lessons", getReq.path)
            assertTrue(listed.enabled)
            assertEquals("Check dark mode", listed.lessons.single().text)

            server.enqueue(
                MockResponse().setBody(
                    """{"enabled":true,"lessons":[{"id":"l2","kind":"repeated_mistake","text":"Check dark and light mode","seen":2,"stale":false,"edited":true,"sources":[]}]}""",
                ),
            )
            val edited = repo.editProjectLesson("weather", "l1", "Check dark and light mode")
            val putReq = server.takeRequest()
            assertEquals("PUT", putReq.method)
            assertEquals("/api/v1/kb/projects/weather/lessons/l1", putReq.path)
            assertEquals("""{"text":"Check dark and light mode"}""", putReq.body.readUtf8())
            assertTrue(edited is ProjectLessonMutationResult.Updated)
            assertEquals("l2", edited.list.lessons.single().id)

            server.enqueue(
                MockResponse().setResponseCode(409).setBody(
                    """{"error":"changed","code":"lesson_changed","enabled":true,"lessons":[{"id":"l3","kind":"improvement","text":"Latest from desktop","seen":3,"stale":false,"edited":true,"sources":[]}]}""",
                ),
            )
            val conflict = repo.editProjectLesson("weather", "l2", "Stale edit")
            assertTrue(conflict is ProjectLessonMutationResult.ChangedElsewhere)
            assertEquals("Latest from desktop", conflict.list.lessons.single().text)
            server.takeRequest()

            server.enqueue(MockResponse().setBody("""{"enabled":true,"lessons":[]}"""))
            val deleted = repo.deleteProjectLesson("weather", "l3")
            val delReq = server.takeRequest()
            assertEquals("DELETE", delReq.method)
            assertEquals("/api/v1/kb/projects/weather/lessons/l3", delReq.path)
            assertTrue(deleted is ProjectLessonMutationResult.Updated)
            assertTrue(deleted.list.lessons.isEmpty())

            server.enqueue(MockResponse().setResponseCode(409).setBody("""{"error":"other conflict","code":"reference_only"}"""))
            val err = runCatching { repo.deleteProjectLesson("weather", "l4") }.exceptionOrNull() as HubFailure
            assertEquals(409, err.status)
            assertEquals("reference_only", err.code)
        }
    }
}
