package persona.core.contracts

import kotlinx.serialization.json.JsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class AgentCommunicationContractsTest {
    @Test
    fun decodesFullDelegationGrantAndIgnoresUnknownFields() {
        val raw = """
            {
              "revision": 7,
              "unknown_top": "ignored",
              "authorizations": [
                {
                  "id": "sa_comm_1",
                  "machine_id": "",
                  "directory": "",
                  "actions": ["send"],
                  "conditions": [],
                  "quote": "Let the release agent coordinate in the release chat until tonight.",
                  "source": "Main conversation",
                  "granted_at": "2026-12-14T08:00:00Z",
                  "reversible": true,
                  "extra_grant_field": 123,
                  "messages": {
                    "channel": "larkcli",
                    "target": "agent_communication",
                    "scenario": "assistant_message",
                    "identity": "user",
                    "unknown_msg_field": true,
                    "delegation": {
                      "machine_id": "workstation-1",
                      "session_id": "sess-alpha",
                      "todo_id": "todo_42",
                      "recipients": ["oc_release_room", "ou_owner_peer", "oc_release_room", " "],
                      "topic": "Release coordination",
                      "expires_at": "2026-12-14T20:00:00Z",
                      "allow_groups": true,
                      "allow_everyone": false,
                      "future_flag": "keep-compatible"
                    }
                  }
                }
              ]
            }
        """.trimIndent()

        val list = decodeStandingAuthorizations(JsonCodec.parseToJsonElement(raw))
        assertEquals(7L, list.revision)
        assertEquals(1, list.authorizations.size)
        val grant = list.authorizations.single()
        assertTrue(grant.isAgentCommunication)
        val messages = grant.messages
        assertNotNull(messages)
        assertEquals("larkcli", messages!!.channel)
        assertEquals("agent_communication", messages.target)
        assertEquals("assistant_message", messages.scenario)
        assertEquals("user", messages.identity)
        val scope = messages.delegation
        assertNotNull(scope)
        assertEquals("workstation-1", scope!!.machineId)
        assertEquals("sess-alpha", scope.sessionId)
        assertEquals("todo_42", scope.todoId)
        assertEquals(listOf("oc_release_room", "ou_owner_peer"), scope.recipients)
        assertEquals("Release coordination", scope.topic)
        assertEquals("2026-12-14T20:00:00Z", scope.expiresAt)
        assertTrue(scope.allowGroups)
        assertFalse(scope.allowEveryone)
    }

    @Test
    fun legacyGrantAndEmptyDelegationDecodeSafely() {
        val raw = """
            {
              "revision": 3,
              "authorizations": [
                {
                  "id": "sa_dir",
                  "machine_id": "mac-mini",
                  "directory": "/code/persona",
                  "actions": ["merge"]
                },
                {
                  "id": "sa_empty_del",
                  "actions": ["send"],
                  "messages": {
                    "channel": "larkcli",
                    "identity": "unexpected",
                    "delegation": {}
                  }
                }
              ]
            }
        """.trimIndent()

        val list = decodeStandingAuthorizations(JsonCodec.parseToJsonElement(raw))
        assertEquals(2, list.authorizations.size)
        assertNull(list.authorizations[0].messages)
        assertFalse(list.authorizations[0].isAgentCommunication)

        val second = list.authorizations[1]
        assertNotNull(second.messages)
        assertEquals("bot", second.messages!!.identity)
        assertNull(second.messages!!.delegation)
        assertFalse(second.isAgentCommunication)
    }

    @Test
    fun outboundMessagesDefaultsOffUnlessStrictBooleanTrue() {
        val enabled = decodeOutboundMessagesState(
            JsonCodec.parseToJsonElement(
                """{"identity":"user","privacy":"rules_only","agent_communication":true,"approval_id":"ix_outbound_settings_1","extra":99}""",
            ),
        )
        assertEquals("user", enabled.identity)
        assertEquals("rules_only", enabled.privacy)
        assertTrue(enabled.agentCommunication)
        assertEquals("ix_outbound_settings_1", enabled.approvalId)

        val stringTrue = decodeOutboundMessagesState(
            JsonCodec.parseToJsonElement("""{"identity":"bot","agent_communication":"true"}"""),
        )
        assertFalse(stringTrue.agentCommunication)
        assertEquals("bot", stringTrue.identity)

        val empty = decodeOutboundMessagesState(JsonCodec.parseToJsonElement("{}"))
        assertFalse(empty.agentCommunication)
        assertEquals("bot", empty.identity)
        assertNull(empty.approvalId)
        assertEquals(OutboundMessagesState(), decodeOutboundMessagesState(JsonPrimitive("bad")))
    }

    @Test
    fun outboundApprovalResultDecodesAllStatuses() {
        assertEquals(
            OutboundApprovalResult(OutboundApprovalStatus.Pending, "ix_outbound_settings_abc"),
            decodeOutboundApprovalResult(
                JsonCodec.parseToJsonElement("""{"status":"pending","approval_id":"ix_outbound_settings_abc"}"""),
            ),
        )
        assertEquals(
            OutboundApprovalResult(OutboundApprovalStatus.Approved, null),
            decodeOutboundApprovalResult(JsonCodec.parseToJsonElement("""{"status":"approved"}""")),
        )
        assertEquals(
            OutboundApprovalResult(OutboundApprovalStatus.Declined, null),
            decodeOutboundApprovalResult(JsonCodec.parseToJsonElement("""{"status":"declined"}""")),
        )
        assertEquals(
            OutboundApprovalResult(OutboundApprovalStatus.Unchanged, null),
            decodeOutboundApprovalResult(JsonCodec.parseToJsonElement("""{"status":"unchanged"}""")),
        )
        assertEquals(
            OutboundApprovalResult(OutboundApprovalStatus.Failed, null),
            decodeOutboundApprovalResult(JsonCodec.parseToJsonElement("""{"status":"failed"}""")),
        )
        assertEquals(
            OutboundApprovalResult(OutboundApprovalStatus.Unknown, null),
            decodeOutboundApprovalResult(JsonCodec.parseToJsonElement("""{"status":"mystery"}""")),
        )
    }
}
