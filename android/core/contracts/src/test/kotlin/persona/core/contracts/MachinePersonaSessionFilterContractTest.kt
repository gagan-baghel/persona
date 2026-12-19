package persona.core.contracts

import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.jsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test
import persona.core.contracts.api.LegacyPersonaSessionFilterWire
import persona.core.contracts.api.MachinePersonaSessionFilter
import persona.core.contracts.api.MachinePersonaSessionFilterCodec
import persona.core.contracts.api.MachinePersonaSessionFilterScope
import persona.core.contracts.api.MachinePersonaSessionFilterSource
import persona.core.contracts.api.MachinePersonaSessionFilterWire

class MachinePersonaSessionFilterContractTest {
    @Test fun decodesMachineFilterWithCountsAndIgnoresUnknownFields() {
        val raw = """{"on":true,"source":"machine","hidden_count":3,"total_count":7,"future_flag":"v2"}"""
        val obj = JsonCodec.parseToJsonElement(raw).jsonObject
        val decoded = MachinePersonaSessionFilterCodec.decodeMachine(obj)
        assertEquals(
            MachinePersonaSessionFilter(
                on = true,
                scope = MachinePersonaSessionFilterScope.Machine,
                source = MachinePersonaSessionFilterSource.Machine,
                hiddenCount = 3,
                totalCount = 7,
            ),
            decoded,
        )
        assertEquals(decoded, JsonCodec.decodeFromString<MachinePersonaSessionFilterWire>(raw).toModel())
    }

    @Test fun decodesMachineFilterWithoutCountsForOlderHubsOrNodes() {
        val raw = """{"on":true,"source":"default"}"""
        val decoded = MachinePersonaSessionFilterCodec.decodeMachine(JsonCodec.parseToJsonElement(raw).jsonObject)
        assertEquals(
            MachinePersonaSessionFilter(
                on = true,
                scope = MachinePersonaSessionFilterScope.Machine,
                source = MachinePersonaSessionFilterSource.Default,
                hiddenCount = null,
                totalCount = null,
            ),
            decoded,
        )
    }

    @Test fun ignoresNegativeCountsAndRejectsMissingOn() {
        val negative = JsonCodec.parseToJsonElement("""{"on":true,"source":"machine","hidden_count":-2,"total_count":-1}""").jsonObject
        val decoded = MachinePersonaSessionFilterCodec.decodeMachine(negative)
        assertEquals(true, decoded?.on)
        assertNull(decoded?.hiddenCount)
        assertNull(decoded?.totalCount)

        assertNull(MachinePersonaSessionFilterCodec.decodeMachine(JsonObject(emptyMap())))
        assertNull(MachinePersonaSessionFilterCodec.decodeMachine(JsonCodec.parseToJsonElement("""{"on":"true"}""").jsonObject))
        assertNull(MachinePersonaSessionFilterCodec.decodeLegacy(JsonObject(emptyMap())))
    }

    @Test fun decodesLegacyHubFilter() {
        val raw = """{"on":true,"configured":true,"extra":123}"""
        val decoded = MachinePersonaSessionFilterCodec.decodeLegacy(JsonCodec.parseToJsonElement(raw).jsonObject)
        assertEquals(
            MachinePersonaSessionFilter(
                on = true,
                scope = MachinePersonaSessionFilterScope.Hub,
                configured = true,
            ),
            decoded,
        )
        assertEquals(decoded, JsonCodec.decodeFromString<LegacyPersonaSessionFilterWire>(raw).toModel())
    }

    @Test fun personaSessionFilterEventRoundTripsAndNormalizesBlankFields() {
        val machineScoped = ServerEvent.decode("""{"type":"persona_session_filter","machine_id":"mac-1","manager":"m-2","unknown":true}""")
        assertEquals(PersonaSessionFilterEvent(machineId = "mac-1", manager = "m-2"), machineScoped)

        val encoded = JsonCodec.encodeToString<ServerEvent>(PersonaSessionFilterEvent(machineId = "mac-1", manager = "m-2"))
        assertEquals(PersonaSessionFilterEvent(machineId = "mac-1", manager = "m-2"), ServerEvent.decode(encoded))

        val legacyWide = ServerEvent.decode("""{"type":"persona_session_filter","machine_id":"","manager":"   "}""")
        assertEquals(PersonaSessionFilterEvent(machineId = null, manager = null), legacyWide)
    }
}
