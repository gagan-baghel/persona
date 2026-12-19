package persona.core.contracts

import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.ExternalBinding
import persona.core.contracts.api.ExternalBindingInput
import persona.core.contracts.api.ExternalBindingSummary
import persona.core.contracts.api.ExternalEffectivePolicy
import persona.core.contracts.api.ExternalNode
import persona.core.contracts.api.ExternalPolicy
import persona.core.contracts.api.ExternalPreFilter
import persona.core.contracts.api.ExternalRef
import persona.core.contracts.api.ExternalSourcesErrorCodes
import persona.core.contracts.api.ExternalTargetStatus
import persona.core.contracts.api.ExternalTodoInfo
import persona.core.contracts.api.HubCodedFailure
import persona.core.contracts.api.isExternalBatchPolicyUnsupported
import persona.core.contracts.api.isExternalSourcesUnsupported

class ExternalSourcesWireTest {
    private fun codedFailure(status: Int?, code: String?) = object : Exception("http $status"), HubCodedFailure {
        override val status: Int? = status
        override val code: String? = code
    }

    @Test fun externalRefWireJsonOmitsAbsentFieldsAndPreservesPresentNodes() {
        val channelOnly = ExternalRef(provider = "github")
        assertEquals("""{"provider":"github"}""", channelOnly.toWireJson().toString())

        val full = ExternalRef(
            provider = "lark",
            channel = "2",
            container = ExternalNode(kind = "chat", id = "oc_example"),
            item = ExternalNode(kind = "thread", id = "topic/42"),
        )
        val encoded = full.toWireJson()
        assertEquals("lark", encoded["provider"]?.jsonPrimitive?.content)
        assertEquals("2", encoded["channel"]?.jsonPrimitive?.content)
        assertEquals("chat", encoded["container"]?.jsonObject?.get("kind")?.jsonPrimitive?.content)
        assertEquals("oc_example", encoded["container"]?.jsonObject?.get("id")?.jsonPrimitive?.content)
        assertEquals("thread", encoded["item"]?.jsonObject?.get("kind")?.jsonPrimitive?.content)
        assertEquals("topic/42", encoded["item"]?.jsonObject?.get("id")?.jsonPrimitive?.content)

        val decoded = JsonCodec.decodeFromString(ExternalRef.serializer(), encoded.toString())
        assertEquals(full, decoded)
    }

    @Test fun externalPolicyWireJsonOmitsInheritedFieldsAndKeepsExplicitEmptyPreFilter() {
        assertEquals("{}", ExternalPolicy().toWireJson().toString())

        val clearFilter = ExternalPolicy(preFilter = ExternalPreFilter())
        assertEquals("""{"pre_filter":{}}""", clearFilter.toWireJson().toString())

        val custom = ExternalPolicy(
            mode = "digest",
            digestIntervalMinutes = 45,
            actionRole = "owner",
            newItemPolicy = "auto_todo",
            preFilter = ExternalPreFilter(keywords = listOf("release"), mentions = listOf("team")),
        )
        val json = custom.toWireJson()
        assertEquals("digest", json["mode"]?.jsonPrimitive?.content)
        assertEquals("45", json["digest_interval_minutes"]?.jsonPrimitive?.content)
        assertEquals("owner", json["action_role"]?.jsonPrimitive?.content)
        assertEquals("auto_todo", json["new_item_policy"]?.jsonPrimitive?.content)
        assertFalse(json["pre_filter"]?.jsonObject?.containsKey("senders") == true)

        val roundTrip = JsonCodec.decodeFromString(ExternalPolicy.serializer(), json.toString())
        assertEquals(custom, roundTrip)
    }

    @Test fun decodesSummaryEffectivePolicyAndBindingInputRoundTrip() {
        val input = ExternalBindingInput(
            externalRef = ExternalRef("github", container = ExternalNode("repository", "example/web")),
            targetKind = "direction",
            targetId = "dir-1",
            policy = ExternalPolicy(mode = "realtime", actionRole = "owner"),
        )
        val wire = input.toWireJson()
        assertEquals("direction", wire["target_kind"]?.jsonPrimitive?.content)
        assertEquals("dir-1", wire["target_id"]?.jsonPrimitive?.content)

        val binding = JsonCodec.decodeFromString(
            ExternalBinding.serializer(),
            """{"id":"b-1","external_ref":{"provider":"github","container":{"kind":"repository","id":"example/web"}},"target_kind":"direction","target_id":"dir-1","policy":{"mode":"realtime","pre_filter":{}}}""",
        )
        assertEquals("b-1", binding.id)
        assertNotNull(binding.policy.preFilter)
        assertFalse(binding.policy.preFilter!!.hasTerms())

        val summary = JsonCodec.decodeFromString(
            ExternalBindingSummary.serializer(),
            """{"bindings":[{"external_ref":{"provider":"github","container":{"kind":"repository","id":"example/web"}},"target_kind":"todo","target_id":"t-1","source":"repository_link","repository_role":"delivery","target_title":"Ship","target_done":true,"target_status":"completed"}],"omitted_done_count":3,"total_count":1,"done_only_supported":true,"page":{"limit":5,"offset":0,"total":1,"has_more":false}}""",
        )
        assertEquals(1, summary.bindings.size)
        assertEquals(3, summary.omittedDoneCount)
        assertTrue(summary.doneOnlySupported)
        assertEquals(ExternalTargetStatus.Completed, ExternalTargetStatus.fromWire(summary.bindings[0].targetStatus, summary.bindings[0].targetDone))

        val effective = JsonCodec.decodeFromString(
            ExternalEffectivePolicy.serializer(),
            """{"external_ref":{"provider":"lark","channel":"2"},"policy":{"mode":"digest","digest_interval_minutes":60,"action_role":"fyi"},"provenance":{"mode":{"source":"channel"},"digest_interval_minutes":{"source":"channel"},"action_role":{"source":"default"}}}""",
        )
        assertEquals("channel", effective.provenance.originFor("mode")?.source)
        assertEquals("default", effective.provenance.originFor("action_role")?.source)
        assertNull(effective.provenance.originFor("unknown"))
    }

    @Test fun inboxEventFieldsParsesExternalPathWithoutTriggeringEventPresence() {
        val raw = JsonCodec.parseToJsonElement(
            """{"id":"item-1","external_path":[{"provider":"lark","channel":"2","container":{"kind":"chat","id":"oc_1"},"item":{"kind":"thread","id":"t_1"}},{"provider":"lark","channel":"2"}]}""",
        ).jsonObject
        val fields = inboxEventFields(raw)
        assertFalse(fields.present)
        assertEquals(2, fields.externalPath.size)
        assertEquals("lark", fields.externalPath[0].provider)
        assertEquals("t_1", fields.externalPath[0].item?.id)

        assertEquals(InboxEventFields.None, inboxEventFields(JsonObject(emptyMap())))
    }

    @Test fun unsupportedErrorClassifiersMatchServerAndWebContract() {
        assertTrue(isExternalSourcesUnsupported(codedFailure(404, null)))
        assertTrue(isExternalSourcesUnsupported(codedFailure(404, "not_found")))
        assertFalse(isExternalSourcesUnsupported(codedFailure(404, ExternalSourcesErrorCodes.BINDING_NOT_FOUND)))
        assertFalse(isExternalSourcesUnsupported(codedFailure(500, null)))

        assertTrue(isExternalBatchPolicyUnsupported(codedFailure(404, null)))
        assertTrue(isExternalBatchPolicyUnsupported(codedFailure(405, "method_not_allowed")))
        assertTrue(isExternalBatchPolicyUnsupported(codedFailure(501, "not_implemented")))
        assertFalse(isExternalBatchPolicyUnsupported(codedFailure(400, ExternalSourcesErrorCodes.INVALID_REF)))
    }

    @Test fun externalTodoInfoParsesOptionalViewSectionAndSomedayUntil() {
        val withView = JsonCodec.decodeFromString<ExternalTodoInfo>(
            """{"id":"td-1","title":"Deferred","direction_id":"dir-1","someday_until":"2026-12-31T00:00:00Z","view":{"section":"someday","phase":"waiting"}}""",
        )
        assertEquals("someday", withView.view?.section)
        assertEquals("2026-12-31T00:00:00Z", withView.somedayUntil)
        assertEquals("dir-1", withView.resolvedDirectionId)

        val legacy = JsonCodec.decodeFromString<ExternalTodoInfo>(
            """{"id":"td-2","title":"Open","effective_direction_id":"dir-2"}""",
        )
        assertNull(legacy.view)
        assertNull(legacy.somedayUntil)
        assertEquals("dir-2", legacy.resolvedDirectionId)
    }
}
