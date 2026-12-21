package persona.core.contracts

import java.io.File
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.*
import persona.core.contracts.generated.*
import org.junit.Assert.*
import org.junit.Test

class MessagingEventTest {
    @Test fun sourceAndConversationInvalidationsKeepTheirOwner() {
        val raw = """{"type":"messaging","source":"collab","conversations":["grp_1","grp_2"],"manager":"other","future":42}"""
        val event = ServerEvent.decode(raw) as MessagingEvent
        assertEquals("other", event.manager)
        assertEquals("collab", event.change.source)
        assertEquals(listOf("grp_1", "grp_2"), event.change.conversations)
        assertEquals(event, ServerEvent.decode(JsonCodec.encodeToString<ServerEvent>(event)))

        val changed = ServerEvent.decode("""{"type":"messaging","source":"collab","settings_changed":true}""") as MessagingEvent
        assertTrue(changed.change.settingsChanged == true)
        assertTrue(changed.change.conversations.isNullOrEmpty())
        assertEquals("assistant", pushManager(changed.manager))
        assertEquals(changed, ServerEvent.decode(JsonCodec.encodeToString<ServerEvent>(changed)))
    }

    @Test fun theSharedGroupFixtureKeepsItsMemberAndTurnIdentities() {
        val file = File(System.getProperty("persona.repo.root"), "spec/fixtures/collab/cases.json")
        val cases = JsonCodec.parseToJsonElement(file.readText()).jsonObject.getValue("cases").jsonArray
            .associate { it.jsonObject.getValue("name").jsonPrimitive.content to it.jsonObject.getValue("expected").jsonObject.getValue("value") }
        val group = JsonCodec.decodeFromJsonElement<CollabGroup>(cases.getValue("group_linear"))
        val member = JsonCodec.decodeFromJsonElement<GroupMember>(cases.getValue("group_member_coding_agent"))
        val run = JsonCodec.decodeFromJsonElement<GroupRun>(cases.getValue("group_run_roundtable"))
        assertEquals(group.id, member.groupId)
        assertEquals(group.activeRunId, run.id)
        assertEquals(BindingEndpointKind.CodingA2a, member.binding.endpointKind)
        assertEquals(AgentRef(MachineID("mach_dev_01"), SessionID("sess_codex_99")), member.binding.agentRef)
        assertEquals(RoundtablePhase.Statements, run.roundtablePhase)
        assertEquals(member.participantId, run.activeTurn?.speakerId)
        assertEquals(run, JsonCodec.decodeFromString<GroupRun>(JsonCodec.encodeToString(run)))
        val future = JsonCodec.decodeFromString<GroupRun>("""{"status":"future_status"}""")
        assertEquals(GroupRunStatus.Unknown("future_status"), future.status)
    }

    @Test fun malformedHintsCannotInvalidateTheWrongScope() {
        assertNull(ServerEvent.decode("""{"type":"messaging"}"""))
        assertNull(ServerEvent.decode("""{"type":"messaging","source":" "}"""))
        assertNull(ServerEvent.decode("""{"type":"messaging","source":"collab","manager":123}"""))
        assertNull(ServerEvent.decode("""{"type":"messaging","source":"collab","conversations":"grp_1"}"""))
    }
}
