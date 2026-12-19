package persona.core.hub

import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import okhttp3.OkHttpClient
import okhttp3.mockwebserver.MockResponse
import org.junit.Assert.assertEquals
import org.junit.Assert.fail
import org.junit.Test
import persona.core.contracts.InboxFolder
import persona.core.contracts.InboxFolderMove
import persona.core.contracts.InboxFolderSettingsPatch
import persona.core.contracts.InboxFolderState
import persona.core.contracts.InboxFolders
import persona.core.hub.ProtocolCompatibilityMockServer as MockWebServer

class InboxFoldersTransportTest {
    @Test fun getAndPutInboxFoldersSendExpectedPathsQueryAndBodies() = runBlocking {
        MockWebServer().use { server ->
            val transport = HttpInboxAssistantTransport("scope", server.url("/").toString(), "tok", OkHttpClient())
            val stateJson = """{"enabled":true,"rules":"Keep alerts together","folders":[{"path":"work/alerts","count":5,"open":2}]}"""

            server.enqueue(MockResponse().setBody(stateJson))
            val fetched = InboxFolders.parseFolderState(transport.inboxFolders("all"))
            assertEquals(
                InboxFolderState(enabled = true, rules = "Keep alerts together", folders = listOf(InboxFolder("work/alerts", 5, 2))),
                fetched,
            )
            val getReq = server.takeRequest()
            assertEquals("GET", getReq.method)
            assertEquals("/api/v1/inbox/folders?sources=all", getReq.path)
            assertEquals("Bearer tok", getReq.getHeader("Authorization"))

            server.enqueue(MockResponse().setBody("""{"enabled":false,"rules":"","folders":[]}"""))
            val updated = InboxFolders.parseFolderState(
                transport.updateInboxFolders(InboxFolderSettingsPatch(enabled = false, rules = ""), sources = "all"),
            )
            assertEquals(InboxFolderState(enabled = false, rules = "", folders = emptyList()), updated)
            val putReq = server.takeRequest()
            assertEquals("PUT", putReq.method)
            assertEquals("/api/v1/inbox/folders?sources=all", putReq.path)
            assertEquals("""{"enabled":false,"rules":""}""", putReq.body.readUtf8())
        }
    }

    @Test fun moveInboxItemFolderEncodesPathSegmentAndSendsAllThreePayloads() = runBlocking {
        MockWebServer().use { server ->
            val transport = HttpInboxAssistantTransport("scope", server.url("/").toString(), "tok", OkHttpClient())
            val itemId = "mail:acc/1?a#b工"
            val expectedPath = "/api/v1/inbox/mail:acc%2F1%3Fa%23b%E5%B7%A5/folder"

            // 1. Set path
            server.enqueue(MockResponse().setBody("""{"id":"$itemId","folder":"work/alerts","folder_by":"user"}"""))
            val setReply = transport.moveInboxItemFolder(itemId, InboxFolderMove.Set("work/alerts"))
            assertEquals("work/alerts", setReply["folder"]?.jsonPrimitive?.content)
            val req1 = server.takeRequest()
            assertEquals("PUT", req1.method)
            assertEquals(expectedPath, req1.path)
            assertEquals("""{"folder":"work/alerts"}""", req1.body.readUtf8())

            // 2. Manual Unfiled ("")
            server.enqueue(MockResponse().setBody("""{"id":"$itemId","folder_by":"user"}"""))
            transport.moveInboxItemFolder(itemId, InboxFolderMove.Unfiled)
            val req2 = server.takeRequest()
            assertEquals("PUT", req2.method)
            assertEquals(expectedPath, req2.path)
            assertEquals("""{"folder":""}""", req2.body.readUtf8())

            // 3. Let AI decide (explicit JSON null)
            server.enqueue(MockResponse().setBody("""{"id":"$itemId"}"""))
            transport.moveInboxItemFolder(itemId, InboxFolderMove.LetAiDecide)
            val req3 = server.takeRequest()
            assertEquals("PUT", req3.method)
            assertEquals(expectedPath, req3.path)
            assertEquals("""{"folder":null}""", req3.body.readUtf8())
        }
    }

    @Test fun mapsFolderHttpErrorsToHubFailureWithExactStatus() = runBlocking {
        MockWebServer().use { server ->
            val transport = HttpInboxAssistantTransport("scope", server.url("/").toString(), "tok", OkHttpClient())
            for (status in listOf(400, 404, 405, 409, 500)) {
                server.enqueue(MockResponse().setResponseCode(status).setBody("""{"code":"err_$status","error":"failed $status"}"""))
                try {
                    transport.moveInboxItemFolder("item-1", InboxFolderMove.Set("work/ci"))
                    fail("Expected HubFailure for status $status")
                } catch (failure: HubFailure) {
                    assertEquals(status, failure.status)
                    assertEquals("err_$status", failure.code)
                }
            }
        }
    }
}
