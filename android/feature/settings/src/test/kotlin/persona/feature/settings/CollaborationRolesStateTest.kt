package persona.feature.settings

import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.SessionKey
import persona.core.contracts.api.*

class CollaborationRolesStateTest {
    @Test fun twelveCustomRolesLeaveTheSupervisionRoleEditable() = runTest {
        val supervise = ModelRole(ModelProfileTier(launcher = "example", description = "Review work"), builtIn = true, inherit = true)
        val original = ModelRolesView(41, (1 until MODEL_ROLE_LIMIT).associate { "role-$it" to ModelRole() } + (SUPERVISE_ROLE to supervise))
        val api = RoleCatalogFixture(original)
        val model = CollaborationRolesModel(api)
        assertTrue(requireNotNull(model.load()).canAddRole())

        val create = RoleEditorSession(41)
        val newRole = RoleDraft.from(create).copy(handle = "@extra", candidates = listOf(ModelProfileTierCandidate(launcher = "example")))
        assertTrue(model.save(create, newRole))
        assertFalse(api.view.canAddRole())
        assertEquals(MODEL_ROLE_LIMIT + 1, api.view.roles.size)
        assertFalse(model.save(RoleEditorSession(api.view.revision), newRole.copy(handle = "over-limit")))
        assertEquals(1, api.saves.size)

        val editor = RoleEditorSession(api.view.revision, SUPERVISE_ROLE, supervise)
        val draft = RoleDraft.from(editor).copy(description = "Check results")
        assertTrue(model.save(editor, draft))
        assertEquals("Check results", api.saves.last().second.tier.description)
        assertTrue(api.saves.last().second.inherit)
        assertFalse(model.delete(RoleEditorSession(api.view.revision, SUPERVISE_ROLE, supervise)))
        assertTrue(api.deletes.isEmpty())
    }

    @Test fun olderCatalogsAndBuiltInRolesCanNeverWriteADefault() {
        val role = ModelRole(ModelProfileTier(launcher = "example"))
        val view = ModelRolesView(41, mapOf("review" to role, SUPERVISE_ROLE to role))
        val legacy = view.openEditor("review")
        assertFalse(RoleDraft.from(legacy).canSetDefault(legacy))
        assertNull(RoleDraft.from(legacy).copy(makeDefault = true).input(legacy).default)

        val modern = view.copy(defaultRole = "review", effectiveDefaultRole = "review")
        val review = modern.openEditor("review")
        assertNull(RoleDraft.from(review).input(review).default)
        val supervise = modern.openEditor(SUPERVISE_ROLE)
        assertNull(RoleDraft.from(supervise).copy(makeDefault = true).input(supervise).default)

        val create = modern.copy(effectiveDefaultRole = "").openEditor()
        val draft = RoleDraft.from(create).copy(handle = "write", makeDefault = true)
        assertTrue(draft.canSetDefault(create))
        assertEquals(true, draft.input(create).default)
        assertNull(draft.copy(handle = "@supervise").input(create).default)
    }

    @Test fun rolePolicyRoundTripsWithReadOnlyLockedToPlan() = runTest {
        val primary = ModelProfileTierCandidate(launcher = "example", model = "primary", permissionMode = "plan")
        val fallback = ModelProfileTierCandidate(launcher = "backup", model = "secondary", permissionMode = "acceptEdits")
        val tier = ModelProfileTier(launcher = primary.launcher, model = primary.model, permissionMode = "plan",
            candidates = listOf(primary, fallback), candidatePolicy = "ordered", delegationMode = "always", readonly = true)
        val api = RoleCatalogFixture(ModelRolesView(41, mapOf("guard" to ModelRole(tier))))
        val model = CollaborationRolesModel(api)
        model.load()
        val editor = RoleEditorSession(41, "guard", api.view.roles.getValue("guard"))
        val draft = RoleDraft.from(editor)
        assertEquals("ordered", draft.candidatePolicy)
        assertEquals("always", draft.delegationMode)
        assertTrue(draft.readonly)
        assertNull(draft.validation(api.view, editor))

        val input = draft.input(editor)
        assertEquals("ordered", input.tier.candidatePolicy)
        assertEquals("always", input.tier.delegationMode)
        assertEquals(true, input.tier.readonly)
        assertEquals("plan", input.tier.candidates[0].permissionMode)
        assertNull("a hidden write fallback would widen a read-only role", input.tier.candidates[1].permissionMode)
        val json = input.toJson()
        assertEquals("ordered", json.getValue("candidate_policy").toString().trim('"'))
        assertEquals("always", json.getValue("delegation_mode").toString().trim('"'))
        assertEquals("true", json.getValue("readonly").toString())

        val relaxed = draft.copy(candidatePolicy = "pace", delegationMode = "prefer", readonly = false)
        val cleared = relaxed.input(editor).toJson()
        assertEquals("", cleared.getValue("candidate_policy").toString().trim('"'))
        assertEquals("", cleared.getValue("delegation_mode").toString().trim('"'))
        assertEquals("false", cleared.getValue("readonly").toString())
        assertEquals("acceptEdits", relaxed.input(editor).tier.candidates[1].permissionMode)
    }

    @Test fun fallbackDiversityFlagsOneSharedPointOfFailure() {
        assertEquals(FallbackDiversity.Source, fallbackDiversity(listOf(
            ModelProfileTierCandidate(launcher = "example", model = "one"),
            ModelProfileTierCandidate(launcher = "example", model = "two"),
        )))
        assertEquals(FallbackDiversity.Model, fallbackDiversity(listOf(
            ModelProfileTierCandidate(launcher = "example", model = "same"),
            ModelProfileTierCandidate(launcher = "backup", model = " same "),
        )))
        assertNull(fallbackDiversity(listOf(
            ModelProfileTierCandidate(launcher = "example", model = "one"),
            ModelProfileTierCandidate(launcher = "backup", model = "two"),
        )))
        assertNull(fallbackDiversity(listOf(ModelProfileTierCandidate(launcher = "example"))))
    }

    @Test fun editingKeepsTheOriginalRevisionAndUneditedCandidateFields() = runTest {
        val primary = ModelProfileTierCandidate(launcher = "example", model = "primary", runtime = "runtime", channel = "stable", permissionMode = "plan")
        val fallback = ModelProfileTierCandidate(launcher = "backup", model = "secondary", speed = "fast")
        val role = ModelRole(ModelProfileTier(launcher = primary.launcher, model = primary.model,
            candidates = listOf(primary, fallback), aliases = listOf("previous"), candidatePolicy = "pace"))
        val api = RoleCatalogFixture(ModelRolesView(41, mapOf("writer" to role)))
        val model = CollaborationRolesModel(api)
        model.load()
        val original = RoleEditorSession(41, "writer", role)
        val draft = RoleDraft.from(original).copy(handle = "@reviewer", name = " Reviewer ", prompt = "Check the evidence")
        val updated = draft.input(original)
        assertEquals("writer", updated.previousId)
        assertEquals("Reviewer", updated.tier.displayName)
        assertEquals(primary.channel, updated.tier.channel)
        assertEquals(primary.permissionMode, updated.tier.permissionMode)
        assertEquals(listOf(primary, fallback), updated.tier.candidates)
        assertEquals(listOf("previous"), updated.tier.aliases)
        assertEquals("pace", updated.tier.candidatePolicy)
        assertNull(draft.validation(api.view, original))

        api.view = api.view.copy(revision = 42)
        assertFalse(model.save(original, draft))
        assertEquals(41L, api.saves.single().second.revision)
        assertEquals(R.string.settings_roles_conflict, model.state.value.error?.id)
        model.load()
        assertFalse(model.save(original, draft))
        assertEquals(1, api.saves.size)

        val refreshed = original.copy(revision = 42)
        assertTrue(model.save(refreshed, draft))
        assertEquals(setOf("reviewer"), api.view.roles.keys)
        assertTrue(model.delete(RoleEditorSession(43, "reviewer", api.view.roles.getValue("reviewer"))))
        assertEquals(listOf("reviewer" to 43L), api.deletes)
    }
}

internal class RoleCatalogFixture(var view: ModelRolesView) : AssistantManagement {
    val scopedManagers = mutableListOf<String?>()
    var reads = 0
    val saves = mutableListOf<Pair<String, ModelRoleSaveInput>>()
    val deletes = mutableListOf<Pair<String, Long>>()

    override fun forManager(manager: String?): AssistantManagement = apply { scopedManagers += manager }
    override suspend fun modelRoles(): ModelRolesView = view.also { reads++ }
    override suspend fun saveModelRole(id: String, input: ModelRoleSaveInput): ModelRoleSave {
        saves += id to input
        if (input.revision != view.revision) return ModelRoleSave.Conflict
        val previous = view.roles[input.previousId ?: id]
        val role = ModelRole(tier = input.tier, builtIn = previous?.builtIn == true, inherit = input.inherit)
        val default = when {
            input.default == true -> id
            input.default == false && view.defaultRole == (input.previousId ?: id) -> null
            input.previousId != null && input.previousId == view.defaultRole -> id
            else -> view.defaultRole
        }
        view = view.copy(
            revision = view.revision + 1,
            roles = (view.roles - input.previousId.orEmpty()) + (id to role),
            defaultRole = default,
            effectiveDefaultRole = default ?: view.effectiveDefaultRole,
        )
        return ModelRoleSave.Saved(view)
    }
    override suspend fun deleteModelRole(id: String, revision: Long): ModelRoleSave {
        deletes += id to revision
        if (revision != view.revision) return ModelRoleSave.Conflict
        view = view.copy(revision = view.revision + 1, roles = view.roles - id)
        return ModelRoleSave.Saved(view)
    }

    override suspend fun warm() = Unit
    override suspend fun endConversation(session: SessionKey): Unit = error("Unexpected conversation write")
    override suspend fun tasks(): List<ScheduledTask> = error("Unexpected task read")
    override suspend fun saveTask(task: ScheduledTask): ScheduledTask = error("Unexpected task write")
    override suspend fun deleteTask(id: String): Unit = error("Unexpected task write")
    override suspend fun runTask(id: String): SessionKey = error("Unexpected task write")
    override suspend fun freshTask(id: String): ScheduledTask = error("Unexpected task write")
    override suspend fun runs(): List<Run> = error("Unexpected run read")
    override suspend fun notes(): AssistantNotes = error("Unexpected notes read")
    override suspend fun setNotes(text: String): Unit = error("Unexpected notes write")
    override suspend fun memory(): List<MemoryFile> = error("Unexpected memory read")
    override suspend fun saveMemory(name: String, content: String): Unit = error("Unexpected memory write")
    override suspend fun deleteMemory(name: String): Unit = error("Unexpected memory write")
}
