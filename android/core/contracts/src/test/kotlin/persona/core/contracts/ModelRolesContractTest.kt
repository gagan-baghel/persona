package persona.core.contracts

import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.ModelProfileSaveInput
import persona.core.contracts.api.ModelProfileTier
import persona.core.contracts.api.ModelRoleSaveInput
import persona.core.contracts.api.ModelRolesView
import persona.core.contracts.api.SUPERVISE_ROLE

class ModelRolesContractTest {
    @Test fun roleKindIsAdditiveAndKeepsLegacyClassification() {
        val view = JsonCodec.decodeFromString<ModelRolesView>(
            """{"revision":7,"roles":{"dispatch":{"role_kind":"worker","built_in":true},"automatic":{"role_kind":"system"},
                "supervise":{},"legacy":{"built_in":true},"plain":{},"future":{"role_kind":"other","built_in":true}}}""",
        )
        val roles = view.roles
        assertEquals("system", roles.getValue("automatic").roleKind)
        listOf("automatic", "supervise", "legacy", "future").forEach { assertTrue(roles.getValue(it).isSystem(it)) }
        listOf("dispatch", "plain").forEach { assertFalse(roles.getValue(it).isSystem(it)) }
        assertEquals(view, JsonCodec.decodeFromString<ModelRolesView>(JsonCodec.encodeToString(ModelRolesView.serializer(), view)))
        assertFalse("role_kind" in ModelRoleSaveInput(view.revision, roles.getValue("automatic").tier).toJson())
    }

    @Test fun readsEmbeddedTierAndResolvedBinding() {
        val view = JsonCodec.decodeFromString<ModelRolesView>(
            """{"revision":9,"roles":{"supervise":{"built_in":true,"inherited":true,"display_name":"Supervision",
                "launcher":"local","model":"large","description":"Review decisions","prompt":"Check assumptions",
                "effective_resolved":{"model":"large","model_name":"Large"},
                "candidates":[{"launcher":"local","model":"large"},{"launcher":"remote","model":"small","speed":"fast"}]}}}""",
        )

        assertEquals(9L, view.revision)
        val role = view.roles.getValue(SUPERVISE_ROLE)
        assertTrue(role.builtIn)
        assertTrue(role.inherit)
        assertEquals("Supervision", role.tier.displayName)
        assertEquals("Review decisions", role.tier.description)
        assertEquals("Check assumptions", role.tier.prompt)
        assertEquals("fast", role.tier.candidates.last().speed)
        assertEquals("Large", role.resolved?.modelName)
        assertEquals(view, JsonCodec.decodeFromString<ModelRolesView>(JsonCodec.encodeToString(ModelRolesView.serializer(), view)))

        val write = ModelRoleSaveInput(view.revision, role.tier, previousId = "check", inherit = true).toJson()
        assertEquals(JsonPrimitive(9), write["revision"])
        assertEquals(JsonPrimitive("check"), write["previous_id"])
        assertEquals(JsonPrimitive("local"), write["launcher"])
        assertTrue("candidates" in write)
        assertTrue("effective_resolved" !in write && "built_in" !in write && "tier" !in write)
    }

    @Test fun readsManagerScopedInvalidations() {
        assertEquals(AssistantSettingsChangedEvent("work"),
            ServerEvent.decode("""{"type":"assistant_settings","manager":"work"}"""))
        assertEquals(ModelProfileChangedEvent(),
            ServerEvent.decode("""{"type":"model_profile","active":"daily"}"""))
    }

    @Test fun roleSaveNamesThePolicyContractWithCanonicalDefaults() {
        val default = ModelProfileTier(launcher = "local", candidatePolicy = "pace", delegationMode = "prefer")
        val sent = ModelRoleSaveInput(3, default).toJson()
        assertEquals(JsonPrimitive(""), sent["candidate_policy"])
        assertEquals(JsonPrimitive(""), sent["delegation_mode"])
        assertEquals(JsonPrimitive(false), sent["readonly"])

        val read = JsonCodec.decodeFromString<ModelProfileTier>(
            """{"launcher":"local","candidate_policy":"ordered","delegation_mode":"always","readonly":true}""",
        )
        assertEquals("ordered", read.candidatePolicy)
        assertEquals("always", read.delegationMode)
        assertEquals(true, read.readonly)
        val optIn = ModelRoleSaveInput(4, read).toJson()
        assertEquals(JsonPrimitive("ordered"), optIn["candidate_policy"])
        assertEquals(JsonPrimitive("always"), optIn["delegation_mode"])
        assertEquals(JsonPrimitive(true), optIn["readonly"])

        // A profile save still omits a field it does not set, so the hub keeps the stored policy.
        val profile = ModelProfileSaveInput(5, "Everyday", tiers = mapOf("dev" to ModelProfileTier(launcher = "local")))
        val tier = (profile.toJson()["tiers"] as JsonObject)["dev"] as JsonObject
        assertFalse("candidate_policy" in tier)
        assertFalse("delegation_mode" in tier)
        assertFalse("readonly" in tier)
    }

    @Test fun distinguishesUnsupportedDispatchFromAnEmptyEffectiveDefault() {
        val older = JsonCodec.decodeFromString<ModelRolesView>("""{"revision":3,"roles":{}}""")
        assertNull(older.defaultRole)
        assertNull(older.effectiveDefaultRole)

        val empty = JsonCodec.decodeFromString<ModelRolesView>("""{"revision":4,"roles":{},"effective_default_role":""}""")
        assertNull(empty.defaultRole)
        assertEquals("", empty.effectiveDefaultRole)

        val configured = JsonCodec.decodeFromString<ModelRolesView>(
            """{"revision":5,"roles":{},"default_role":"write","effective_default_role":"review"}""",
        )
        assertEquals("write", configured.defaultRole)
        assertEquals("review", configured.effectiveDefaultRole)

        val input = ModelRoleSaveInput(configured.revision, ModelProfileTier(launcher = "local"))
        assertTrue("default" !in input.toJson())
        assertEquals(JsonPrimitive(true), input.copy(default = true).toJson()["default"])
        assertEquals(JsonPrimitive(false), input.copy(default = false).toJson()["default"])
    }
}
