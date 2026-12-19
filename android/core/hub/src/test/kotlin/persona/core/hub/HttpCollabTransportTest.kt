package persona.core.hub

import java.util.concurrent.LinkedBlockingQueue
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeout
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.RecordedRequest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.CollabCreate
import persona.core.contracts.api.CollabMemberInput
import persona.core.contracts.api.CollabSettings
import persona.core.contracts.api.RequestManager
import persona.core.contracts.generated.AgentRef
import persona.core.contracts.generated.BindingEndpointKind
import persona.core.contracts.generated.ConversationID
import persona.core.contracts.generated.ExtensionMessagingMention
import persona.core.contracts.generated.ExtensionMessagingOutgoing
import persona.core.contracts.generated.GroupID
import persona.core.contracts.generated.GroupMemberRole
import persona.core.contracts.generated.GroupRunID
import persona.core.contracts.generated.GroupRunStatus
import persona.core.contracts.generated.MachineID
import persona.core.contracts.generated.ParticipantBinding
import persona.core.contracts.generated.ParticipantID
import persona.core.contracts.generated.ParticipantKind
import persona.core.contracts.generated.SessionID

class HttpCollabTransportTest {
    private val group = GroupID("g/1")
    private val clientId = "00000000-0000-4000-8000-000000000001"
    private val requests = LinkedBlockingQueue<RecordedRequest>()
    private val responses = LinkedBlockingQueue<() -> MockResponse>()
    @Volatile private var current = true

    private fun withHub(block: suspend (HttpCollabTransport) -> Unit) = runBlocking {
        LoopbackHub(api = { request ->
            requests.add(request)
            responses.poll()?.invoke() ?: MockResponse().setResponseCode(500)
        }).use { hub ->
            OkHttpHubConnection(
                HubConnectionConfig(hub.hubId, null, "fixture-device", listOf(hub.endpoint("lan")), "test"),
                HubNetwork("loopback"),
            ).use { connection ->
                withTimeout(8_000) { connection.currentHello.first { it != null } }
                withContext(RequestManager("another")) { block(HttpCollabTransport(connection, "work") { current }) }
                assertTrue(requests.isEmpty())
                assertTrue(responses.isEmpty())
            }
        }
    }

    private fun reply(body: String, status: Int = 200) {
        responses.add { MockResponse().setResponseCode(status).setBody(body) }
    }

    private fun request(method: String, path: String, body: String? = null): RecordedRequest =
        requests.remove().also {
            assertEquals(method, it.method)
            assertEquals("/api/v1/$path", it.requestUrl!!.encodedPath)
            assertEquals(listOf("work"), it.requestUrl!!.queryParameterValues(ManagerQuery))
            assertEquals("work", it.getHeader(ManagerHeader))
            assertEquals("Bearer fixture-device", it.getHeader("Authorization"))
            if (body == null) assertEquals(0L, it.bodySize)
            else assertEquals(JsonCodec.parseToJsonElement(body), JsonCodec.parseToJsonElement(it.body.readUtf8()))
        }

    @Test
    fun settingsAndSourceDiscoveryStayOnTheSameManager() = withHub { api ->
        reply("""{"enabled":false,"writable":false,"future":1}""")
        assertEquals(CollabSettings(false, false), api.settings())
        request("GET", "settings/collab")
        reply("""{"enabled":true,"writable":true}""")
        assertTrue(api.setEnabled(true).enabled)
        request("PUT", "settings/collab", """{"enabled":true}""")
        reply("""{"sources":[{"extension":"collab","id":"collab","name":"Groups","capabilities":["send","read"]}]}""")
        assertEquals("collab", api.sources().sources.single().id)
        request("GET", "messaging")
        val cursor = "next +/&?=#"
        reply("""{"conversations":[{"id":"g/1","name":"Plans"}],"next_cursor":"$cursor"}""")
        val page = api.conversations()
        assertEquals(group.raw, page.conversations.single().id)
        assertNull(request("GET", "messaging/collab/conversations").requestUrl!!.queryParameter("cursor"))
        reply("""{"conversations":[]}""")
        assertTrue(api.conversations(page.nextCursor).conversations.isEmpty())
        assertEquals(cursor, request("GET", "messaging/collab/conversations").requestUrl!!.queryParameter("cursor"))
        reply("""{"enabled":false,"writable":true}""")
        assertFalse(api.setEnabled(false).enabled)
        request("PUT", "settings/collab", """{"enabled":false}""")
    }

    private fun createInput(): CollabCreate {
        fun coding(id: String, role: GroupMemberRole, machine: String) = CollabMemberInput(
            ParticipantID(id), id, ParticipantKind.CodingAgent, role,
            ParticipantBinding(BindingEndpointKind.CodingA2a, agentRef = AgentRef(MachineID(machine), SessionID("same"))),
        )
        return CollabCreate("Plans", members = listOf(
            coding("architect", GroupMemberRole.Chair, "one"),
            coding("implementer", GroupMemberRole.Member, "two"),
            CollabMemberInput(
                ParticipantID("reviewer"), "Review", ParticipantKind.PersonaAgent, GroupMemberRole.Reviewer,
                ParticipantBinding(BindingEndpointKind.PersonaConversation, conversationId = ConversationID("chat")),
            ),
        ))
    }

    @Test
    fun creationSendsOnlySeatInputsAndReadsTheGroupDetail() = withHub { api ->
        reply("""{"group":{"id":"g/1","name":"Plans"},"members":[],"messages":[],"budget":{}}""", 201)
        assertEquals(group, api.create(createInput()).group.id)
        request("POST", "collab/groups", """
            {"name":"Plans","members":[
              {"participant_id":"architect","display_name":"architect","kind":"coding_agent","role":"chair",
                "binding":{"endpoint_kind":"coding_a2a","agent_ref":{"machine":"one","session":"same"}}},
              {"participant_id":"implementer","display_name":"implementer","kind":"coding_agent","role":"member",
                "binding":{"endpoint_kind":"coding_a2a","agent_ref":{"machine":"two","session":"same"}}},
              {"participant_id":"reviewer","display_name":"Review","kind":"persona_agent","role":"reviewer",
                "binding":{"endpoint_kind":"persona_conversation","conversation_id":"chat"}}]}
        """)
        reply("""
            {"group":{"id":"g/1","active_run_id":"r"},"members":[{"group_id":"g/1","participant_id":"reviewer"}],
             "active_run":{"group_id":"g/1","id":"r","status":"future"},
             "messages":[{"id":"m","group_id":"g/1","run_id":"r","turn_id":"t","position":4294967297,
               "sender_id":"reviewer","client_id":"$clientId","text":"Received","future":true}]}
        """)
        val detail = api.detail(group)
        assertEquals(GroupRunStatus.Unknown("future"), detail.activeRun?.status)
        assertEquals("reviewer", detail.members.single().participantId.raw)
        val message = detail.messages.single()
        assertEquals(clientId, message.clientId?.raw)
        assertEquals("t", message.turnId?.raw)
        assertEquals(4294967297L, message.position)
        request("GET", "collab/groups/g%2F1")
        reply("{}")
        api.markRead(group, message.position)
        request("POST", "messaging/collab/conversations/g%2F1/read", """{"position":"4294967297"}""")
    }

    @Test
    fun manualRetryKeepsStructuredMentionsAndClientId() = withHub { api ->
        val message = ExtensionMessagingOutgoing(clientId, "Review", listOf(
            ExtensionMessagingMention("reviewer", "Review"), ExtensionMessagingMention("architect", "Design"),
        ))
        val outgoing = """{"client_id":"$clientId","text":"Review","mentions":[
            {"user_id":"reviewer","name":"Review"},{"user_id":"architect","name":"Design"}]}"""
        reply("""{"code":"result_unknown","error":"Not confirmed"}""", 502)
        val error = runCatching { api.send(group, message) }.exceptionOrNull() as HubFailure
        assertEquals("result_unknown", error.code)
        request("POST", "messaging/collab/conversations/g%2F1/messages", outgoing)
        reply("""{"message_id":"m1"}""")
        assertEquals("m1", api.send(group, message).messageId)
        request("POST", "messaging/collab/conversations/g%2F1/messages", outgoing)
        reply("{}")
        val unknown = runCatching { api.send(group, message) }.exceptionOrNull() as HubFailure
        assertEquals("result_unknown", unknown.code)
        request("POST", "messaging/collab/conversations/g%2F1/messages", outgoing)
    }

    @Test
    fun roundtableAndStopEncodeEachIdAsOneSegment() = withHub { api ->
        reply("""{"run":{"id":"r/?#","group_id":"g/1","status":"running"}}""")
        val run = api.roundtable(group, "Plan")
        request("POST", "collab/groups/g%2F1/roundtable", """{"topic":"Plan"}""")
        reply("""{"group":{"id":"g/1"},"run":{"id":"r/?#","group_id":"g/1","status":"stopped"}}""")
        assertEquals(GroupRunStatus.Stopped, api.stop(group, run.id).status)
        request("POST", "collab/groups/g%2F1/runs/r%2F%3F%23/stop", "{}")
        assertTrue(runCatching { api.detail(GroupID("..")) }.exceptionOrNull() is IllegalArgumentException)
        assertTrue(runCatching { api.stop(group, GroupRunID(".")) }.exceptionOrNull() is IllegalArgumentException)
    }

    @Test
    fun noAutomaticRecreationOnAnImmediateRetryResponse() = withHub { api ->
        responses.add {
            MockResponse().setResponseCode(503).setHeader("Retry-After", "0")
                .setBody("""{"code":"collab_unavailable","error":"Unavailable"}""")
        }
        val error = runCatching { api.create(createInput()) }.exceptionOrNull() as HubFailure
        assertEquals(503, error.status)
        assertEquals("collab_unavailable", error.code)
        assertEquals(1, requests.size)
        assertEquals("/api/v1/collab/groups", requests.remove().requestUrl!!.encodedPath)
    }

    @Test
    fun preservesCodedRefusalsAndRejectsIncompleteOrForeignResponses() = withHub { api ->
        for ((status, code) in listOf(404 to "collab_off", 403 to "messaging_write_needs_device", 409 to "guardrail")) {
            reply("""{"code":"$code","error":"Refused"}""", status)
            val error = runCatching { api.detail(group) }.exceptionOrNull() as HubFailure
            assertEquals(status, error.status)
            assertEquals(code, error.code)
            assertEquals(HubError.Server, error.kind)
            request("GET", "collab/groups/g%2F1")
        }
        for (bad in listOf("{", """{"group":{"id":"g/1"}}""", """{"group":{"id":"other"},"members":[],"messages":[]}""")) {
            reply(bad)
            val error = runCatching { api.detail(group) }.exceptionOrNull() as HubFailure
            assertEquals(HubError.Protocol, error.kind)
            request("GET", "collab/groups/g%2F1")
        }
        reply("""{"enabled":true}""")
        val error = runCatching { api.settings() }.exceptionOrNull() as HubFailure
        assertEquals(HubError.Protocol, error.kind)
        request("GET", "settings/collab")
    }

    @Test
    fun duplicateKeysAndInvalidNavigationTargetsAreProtocolFailures() = withHub { api ->
        val member = """{"group_id":"g/1","participant_id":"coder"}"""
        val message = """{"group_id":"g/1","id":"message","position":1}"""
        for ((members, messages) in listOf("$member,$member" to "", "" to "$message,$message")) {
            reply("""{"group":{"id":"g/1"},"members":[$members],"messages":[$messages]}""")
            val failure = runCatching { api.detail(group) }.exceptionOrNull() as HubFailure
            assertEquals(HubError.Protocol, failure.kind)
            request("GET", "collab/groups/g%2F1")
        }
        reply("""{"conversations":[{"id":"..","name":"group"}]}""")
        val failure = runCatching { api.conversations() }.exceptionOrNull() as HubFailure
        assertEquals(HubError.Protocol, failure.kind)
        request("GET", "messaging/collab/conversations")
    }

    @Test
    fun aScopeChangeDiscardsTheOldResponseAndPreventsAnyMoreWrites() = withHub { api ->
        responses.add {
            current = false
            MockResponse().setBody("""{"enabled":true,"writable":true}""")
        }
        assertTrue(runCatching { api.settings() }.exceptionOrNull() is CancellationException)
        request("GET", "settings/collab")
        assertTrue(runCatching { api.setEnabled(false) }.exceptionOrNull() is CancellationException)
    }
}
