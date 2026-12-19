package persona.core.contracts

import org.junit.Assert.*
import org.junit.Test
import persona.core.contracts.api.ExtensionUiResult
import persona.core.contracts.stream.NativeStreamSchema

class ExtensionConversationTest {
    private val fields = """"scope":"item","object_ref":"obj_123a""""
    private fun http(raw: String) = JsonCodec.decodeFromString(ExtensionUiResult.serializer(), raw).conversation
    private fun stream(raw: String) = NativeStreamSchema.parse(raw, "UIStreamActionResult")

    private fun reject(raw: String) {
        assertThrows(raw, IllegalArgumentException::class.java) { http(raw) }
        assertThrows(raw, IllegalArgumentException::class.java) { stream(raw) }
    }

    @Test fun bothTransportsUseTheClosedWorkspaceVocabularyAndBounds() {
        val minimal = """{"conversation":{$fields}}"""
        assertEquals("obj_123a", http(minimal)?.objectRef?.raw)
        assertNull(http(minimal)?.presentation)
        stream(minimal)
        for (name in listOf("adaptive", "panel", "sheet", "page")) {
            val id = "1_a-" + "b".repeat(28)
            val hex = "a0".repeat(32)
            val raw = """{"toast":"Ready","conversation":{"scope":"$id","object_ref":"obj_$hex","context_ref":"ctx_$hex","prompt_id":"$id","presentation":"$name"}}"""
            val intent = checkNotNull(http(raw))
            assertEquals(id, intent.scope.raw)
            assertEquals(id, intent.promptId?.raw)
            assertEquals("ctx_$hex", intent.contextRef?.raw)
            assertEquals(name, intent.presentation?.raw)
            stream(raw)
        }
    }

    @Test fun missingUnknownAndIllTypedFieldsFailBeforeDefaultsApply() {
        for (value in listOf("null", "[]", "1", "{}", """{"scope":"item"}""", """{"object_ref":"obj_1234"}""",
            """{"scope":1,"object_ref":"obj_1234"}""", """{"scope":"item","object_ref":null}""")) {
            reject("""{"conversation":$value}""")
        }
        for (extra in listOf("machine", "session", "send", "prompt", "extra", "objectRef")) {
            reject("""{"conversation":{$fields,"$extra":"value"}}""")
        }
        for (key in listOf("prompt_id", "context_ref", "presentation")) {
            reject("""{"conversation":{$fields,"$key":null}}""")
            reject("""{"conversation":{$fields,"$key":false}}""")
        }
        for (id in listOf("", "X", "_x", "-x", "a.b", "item\n", "a".repeat(33))) {
            reject("""{"conversation":{"scope":"$id","object_ref":"obj_1234"}}""")
            reject("""{"conversation":{$fields,"prompt_id":"$id"}}""")
        }
        for (suffix in listOf("abc", "ABCD", "123x", "1234\n", "f".repeat(65))) {
            reject("""{"conversation":{"scope":"a","object_ref":"obj_$suffix"}}""")
            reject("""{"conversation":{$fields,"context_ref":"ctx_$suffix"}}""")
        }
        reject("""{"conversation":{"scope":"a","object_ref":"ctx_abcd"}}""")
        reject("""{"conversation":{$fields,"context_ref":"obj_abcd"}}""")
        reject("""{"conversation":{$fields,"presentation":"dialog"}}""")
    }

    @Test fun navigationIsExclusiveByPresenceEvenForDefaultValues() {
        for (other in listOf(""""open_url":"https://example.com"""", "\"open_url\":\"\"",
            """"push":{"ui":"next"}""", """"pop":true""", """"pop":false""")) {
            reject("""{"conversation":{$fields},$other}""")
        }
    }
}
