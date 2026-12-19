package persona.core.contracts

import java.io.File
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.decodeFromJsonElement
import kotlinx.serialization.json.encodeToJsonElement
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.ModelCatalog
import persona.core.contracts.api.ModelPurposeDetail
import persona.core.contracts.generated.ModelInheritanceCatalog
import persona.core.contracts.generated.ModelInheritanceCounts
import persona.core.contracts.generated.ModelInheritanceKind
import persona.core.contracts.generated.ModelInheritanceRoot
import persona.core.contracts.generated.ModelInheritanceState
import persona.core.contracts.generated.ModelOverrideResetRequest
import persona.core.contracts.generated.ModelOverrideResetResult
import persona.core.contracts.generated.ModelOverrideRestoreRequest
import persona.core.contracts.generated.ModelOverrideRestoreResult
import persona.core.contracts.generated.ModelOverrideScopeKind
import persona.core.contracts.generated.ModelPurposeID
import persona.core.contracts.generated.ModelPurposeInheritance

class ModelInheritanceCatalogTest {
    private val fixture = Json.parseToJsonElement(
        File(System.getProperty("persona.repo.root"), "spec/fixtures/model-inheritance/catalogs.json").readText()
    ).jsonObject

    private val commandsFixture = Json.parseToJsonElement(
        File(System.getProperty("persona.repo.root"), "spec/fixtures/model-inheritance/commands.json").readText()
    ).jsonObject

    @Test fun legacyDecoderKeepsRowOrderAndTheEditableParents() {
        val old = JsonCodec.decodeFromJsonElement<ModelCatalog>(fixture.getValue("legacy"))
        val newer = JsonCodec.decodeFromJsonElement<ModelCatalog>(fixture.getValue("inheritance"))
        assertFalse(old.hasInheritanceLayout)
        assertNull(old.layoutVersion)
        assertNull(old.counts)
        assertTrue(newer.hasInheritanceLayout)
        assertEquals(1, newer.layoutVersion)
        assertEquals("fixture-revision", newer.overridesRevision)
        assertEquals(
            ModelInheritanceCounts(
                total = 11,
                byRoot = mapOf("assistant" to 5, "agent.new" to 1, "kb" to 5),
                plugins = 1,
            ),
            newer.counts,
        )
        assertEquals(old.purposes, newer.purposes.take(old.purposes.size).map { it.copy(inheritance = null) })
        assertEquals(
            listOf("assistant", "agent.new", "kb", "inbox.triage", "agent.delegate", "translate"),
            old.purposes.take(6).map { it.id },
        )
        val rows = old.purposes.associateBy { it.id }
        assertEquals("agent.new", rows.getValue("inbox.agent").parent)
        assertEquals("assistant", rows.getValue("lark.agent").parent)
        assertTrue(rows.getValue("lark.agent").supports("model"))
        assertEquals(1, old.purposes.count { it.id == "assistant.supervise" })
        val detail = JsonCodec.decodeFromJsonElement<ModelPurposeDetail>(fixture.getValue("detail")).purpose
        assertEquals("inbox.triage", detail.parent)
        assertEquals(emptyList<String>(), detail.fields)
        assertEquals(ModelInheritanceKind.ReadOnly, detail.inheritance?.kind)
        assertEquals(ModelInheritanceRoot.Kb, detail.inheritance?.rootId)
        assertEquals(ModelPurposeID("inbox.triage"), detail.inheritance?.parentId)
        assertEquals(ModelInheritanceState.Inherited, detail.inheritance?.modelState)
    }

    @Test fun generatedResetReadsAndWritesAllThreeCompatibilityValues() {
        val view = fixture.getValue("inheritance").jsonObject
        val metadata = JsonCodec.decodeFromJsonElement<ModelInheritanceCatalog>(view)
        assertEquals(1, metadata.layoutVersion)
        assertEquals(11, metadata.counts.total)
        val decodedCatalog = JsonCodec.decodeFromJsonElement<ModelCatalog>(view)
        val byId = decodedCatalog.purposes.associateBy { it.id }
        val rows = view.getValue("purposes").jsonArray.associateBy { it.jsonObject.getValue("id").jsonPrimitive.content }
        for ((id, compatible) in listOf("inbox.agent" to null, "meeting.room" to false, "translate" to true)) {
            val raw = rows.getValue(id).jsonObject.getValue("inheritance")
            val decoded = JsonCodec.decodeFromJsonElement<ModelPurposeInheritance>(raw)
            assertEquals(compatible, requireNotNull(decoded.reset).compatible)
            assertEquals(decoded, byId.getValue(id).inheritance)
            assertEquals(raw, Json.encodeToJsonElement(decoded))
        }
    }

    @Test fun commandsFixtureDecodesResetAndRestorePayloads() {
        val catalogs = commandsFixture.getValue("ModelInheritanceCatalog").jsonArray
            .map { JsonCodec.decodeFromJsonElement<ModelInheritanceCatalog>(it) }
        assertEquals(1, catalogs.size)
        assertEquals(true, catalogs.single().overrideWrites)
        assertEquals("catalog-before", catalogs.single().overridesRevision)

        val requests = commandsFixture.getValue("ModelOverrideResetRequest").jsonArray
            .map { JsonCodec.decodeFromJsonElement<ModelOverrideResetRequest>(it) }
        assertEquals(
            listOf(
                ModelOverrideScopeKind.All,
                ModelOverrideScopeKind.Root,
                ModelOverrideScopeKind.Purpose,
                ModelOverrideScopeKind.Plugins,
            ),
            requests.map { it.scope.kind },
        )
        assertEquals(true, requests[0].dryRun)
        assertEquals(ModelPurposeID("assistant"), requests[1].scope.id)
        assertEquals(ModelPurposeID("assistant.supervise"), requests[2].scope.id)
        assertNull(requests[3].scope.id)

        val results = commandsFixture.getValue("ModelOverrideResetResult").jsonArray
            .map { JsonCodec.decodeFromJsonElement<ModelOverrideResetResult>(it) }
        val result = results.single()
        assertEquals("catalog-after", result.revision)
        assertEquals(listOf(ModelPurposeID("assistant.supervise")), result.applied.map { it.id })
        assertEquals(listOf(ModelPurposeID("meeting.room")), result.skipped.map { it.id })
        assertEquals("opaque-receipt", result.undoReceipt?.raw)

        val restoreReqs = commandsFixture.getValue("ModelOverrideRestoreRequest").jsonArray
            .map { JsonCodec.decodeFromJsonElement<ModelOverrideRestoreRequest>(it) }
        assertEquals("opaque-receipt", restoreReqs.single().undoReceipt.raw)

        val restoreResults = commandsFixture.getValue("ModelOverrideRestoreResult").jsonArray
            .map { JsonCodec.decodeFromJsonElement<ModelOverrideRestoreResult>(it) }
        assertEquals("catalog-restored", restoreResults.single().revision)
        assertEquals(2, restoreResults.single().counts.total)
        assertEquals(5L, restoreResults.single().restored.single().afterRevision)
    }
}
