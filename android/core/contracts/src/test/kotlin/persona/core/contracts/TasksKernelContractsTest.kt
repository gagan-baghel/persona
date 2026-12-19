package persona.core.contracts

import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.encodeToJsonElement
import kotlinx.serialization.json.jsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.AssistantConfig
import persona.core.contracts.api.AssistantConfigUpdate
import persona.core.contracts.api.AssistantSnapshot
import persona.core.contracts.api.ConditionalTaskRead
import persona.core.contracts.api.CoreTaskAccept
import persona.core.contracts.api.CoreTaskAcceptance
import persona.core.contracts.api.CoreTaskBlocker
import persona.core.contracts.api.CoreTaskCreate
import persona.core.contracts.api.CoreTaskDecisionInput
import persona.core.contracts.api.CoreTaskDecisionWrite
import persona.core.contracts.api.CoreTaskDetail
import persona.core.contracts.api.CoreTaskDoneCheck
import persona.core.contracts.api.CoreTaskGate
import persona.core.contracts.api.CoreTaskHandoffInput
import persona.core.contracts.api.CoreTaskLinkInput
import persona.core.contracts.api.CoreTaskLinkRole
import persona.core.contracts.api.CoreTaskPatch
import persona.core.contracts.api.CoreTaskQuery
import persona.core.contracts.api.CoreTaskRetry
import persona.core.contracts.api.CoreTaskTimeline
import persona.core.contracts.api.CoreTaskWrite
import persona.core.contracts.api.CoreTasksAccess
import persona.core.contracts.api.CoreTasksApi
import persona.core.contracts.api.FieldUpdate
import persona.core.contracts.api.ManagerRoster
import persona.core.contracts.api.TaskAddress
import persona.core.contracts.api.TaskRevision
import persona.core.contracts.api.canSearchCoreTasks
import persona.core.contracts.api.coreTasksAccess
import persona.core.contracts.api.hasPersonalTodos
import persona.core.contracts.generated.TaskID
import persona.core.contracts.generated.TaskList
import persona.core.contracts.generated.TaskManagerID
import persona.core.contracts.generated.TaskPageCursor
import persona.core.contracts.generated.TodoAskAnswer
import persona.core.contracts.generated.TodoBlockerID

class TasksKernelContractsTest {
    @Test fun olderAssistantIsOffAndProfilePatchDistinguishesOptOutFromReset() {
        val old = JsonCodec.decodeFromString<AssistantConfig>("{}")
        assertNull(old.tasksKernel)
        assertFalse(old.tasksKernelEnabled)
        assertTrue(JsonCodec.decodeFromString<AssistantConfig>("""{"tasks_kernel":true}""").tasksKernelEnabled)
        assertFalse(JsonCodec.decodeFromString<AssistantConfig>("""{"tasks_kernel":false}""").tasksKernelEnabled)

        val off = JsonCodec.encodeToJsonElement(
            AssistantConfigUpdate(tasksKernel = FieldUpdate.Set(false), expectedTasksKernel = true),
        ).jsonObject
        assertEquals(JsonPrimitive(false), off["tasks_kernel"])
        assertEquals(JsonPrimitive(true), off["expected_tasks_kernel"])

        val reset = JsonCodec.encodeToJsonElement(
            AssistantConfigUpdate(tasksKernel = FieldUpdate.Clear, expectedTasksKernel = false),
        ).jsonObject
        assertEquals(JsonNull, reset["tasks_kernel"])
        assertEquals(JsonPrimitive(false), reset["expected_tasks_kernel"])
        assertEquals(FieldUpdate.Clear, JsonCodec.decodeFromString<AssistantConfigUpdate>(reset.toString()).tasksKernel)
        assertFalse("tasks_kernel" in JsonCodec.encodeToJsonElement(AssistantConfigUpdate(timelineHighlights = false)).jsonObject)
    }

    @Test fun onlyTheSelectedOnlineManagerAdvertisesAccess() {
        val roster = JsonCodec.decodeFromString<ManagerRoster>(
            """{"default":"assistant","managers":[
                {"id":"assistant","online":true,"tasks_contracts_v1":true,"tasks_write_routes_v1":true,
                 "tasks_search_v1":true,"module_features":["modules","module.personal-todos"]},
                {"id":"work","online":true,"tasks_contracts_v1":true,"module_features":["modules"]},
                {"id":"old","online":true},
                {"id":"offline","online":false}
            ]}""",
        )
        fun access(id: String, enabled: Boolean? = true) =
            AssistantSnapshot(managerId = id, tasksKernel = enabled).coreTasksAccess(roster)

        assertEquals(CoreTasksAccess.ReadWrite, access("assistant"))
        assertEquals(CoreTasksAccess.ReadOnly, access("work"))
        assertEquals(CoreTasksAccess.Unavailable, access("old"))
        assertEquals(CoreTasksAccess.Offline, access("offline"))
        assertEquals(CoreTasksAccess.Unavailable, access("assistant", false))
        assertEquals(CoreTasksAccess.Unavailable, access("assistant", null))
        assertTrue(roster.managers[0].canSearchCoreTasks)
        assertTrue(roster.managers[0].hasPersonalTodos)
        assertFalse(roster.managers[1].canSearchCoreTasks)
        assertFalse(roster.managers[1].hasPersonalTodos)
    }

    @Test fun coreTaskDetailWriteModelsSerializeAndDefaultMethodsThrowUnsupported() = runBlocking {
        val decisionInput = JsonCodec.encodeToJsonElement(
            CoreTaskDecisionInput(
                question = "Merge strategy?",
                choice = "Squash merge",
                reason = "Keep history linear",
                supersedesId = "dec_old",
            ),
        ).jsonObject
        assertEquals(JsonPrimitive("Merge strategy?"), decisionInput["question"])
        assertEquals(JsonPrimitive("Squash merge"), decisionInput["choice"])
        assertEquals(JsonPrimitive("Keep history linear"), decisionInput["reason"])
        assertEquals(JsonPrimitive("dec_old"), decisionInput["supersedes_id"])

        val decisionWrite = JsonCodec.decodeFromString<CoreTaskDecisionWrite>(
            """{"decision":{"id":"dec_new","todo_id":"task-1","question":"Merge strategy?","choice":"Squash merge","supersedes_id":"dec_old"},"inserted":false}""",
        )
        assertEquals("dec_new", decisionWrite.decision.id)
        assertEquals("dec_old", decisionWrite.decision.supersedesId)
        assertFalse(decisionWrite.inserted)

        val linkInput = JsonCodec.encodeToJsonElement(
            CoreTaskLinkInput(
                kind = "github_pr",
                externalRef = "nwverse/persona#31403",
                role = CoreTaskLinkRole.Delivery,
                label = "PR #31403",
                url = "https://github.com/nwverse/persona/pull/31403",
            ),
        ).jsonObject
        assertEquals(JsonPrimitive("github_pr"), linkInput["kind"])
        assertEquals(JsonPrimitive("nwverse/persona#31403"), linkInput["external_ref"])
        assertEquals(JsonPrimitive("delivery"), linkInput["role"])

        val address = TaskAddress(TaskManagerID("assistant"), TaskID("task-1"))
        val minimalApi = object : CoreTasksApi {
            override suspend fun list(manager: TaskManagerID, query: CoreTaskQuery, cursor: TaskPageCursor?, ifNoneMatch: String?): ConditionalTaskRead<TaskList> = error("unused")
            override suspend fun revision(manager: TaskManagerID, ifNoneMatch: TaskRevision?): ConditionalTaskRead<TaskRevision> = error("unused")
            override suspend fun detail(address: TaskAddress): CoreTaskDetail = error("unused")
            override suspend fun timeline(address: TaskAddress): CoreTaskTimeline = error("unused")
            override suspend fun image(address: TaskAddress, imageId: String): ByteArray = error("unused")
            override suspend fun create(manager: TaskManagerID, input: CoreTaskCreate, operationId: String): CoreTaskWrite = error("unused")
            override suspend fun patch(address: TaskAddress, input: CoreTaskPatch): CoreTaskWrite = error("unused")
            override suspend fun delete(address: TaskAddress) = error("unused")
            override suspend fun setSeen(address: TaskAddress, seen: Boolean): CoreTaskWrite = error("unused")
            override suspend fun setQuiet(address: TaskAddress, quiet: Boolean): CoreTaskWrite = error("unused")
            override suspend fun accept(address: TaskAddress, input: CoreTaskAccept): CoreTaskAcceptance = error("unused")
            override suspend fun doneCheck(address: TaskAddress, apply: Boolean): CoreTaskDoneCheck = error("unused")
            override suspend fun retry(address: TaskAddress, input: CoreTaskRetry): Todo = error("unused")
            override suspend fun blockers(address: TaskAddress): List<CoreTaskGate> = error("unused")
            override suspend fun addBlocker(address: TaskAddress, blocker: CoreTaskBlocker): CoreTaskGate = error("unused")
            override suspend fun satisfyBlocker(address: TaskAddress, blockerId: TodoBlockerID) = error("unused")
            override suspend fun removeBlocker(address: TaskAddress, blockerId: TodoBlockerID) = error("unused")
        }
        assertTrue(runCatching { minimalApi.answerAsk(address, "todo:decision@t", TodoAskAnswer(text = "ok"), "op-1") }.exceptionOrNull() is UnsupportedOperationException)
        assertTrue(runCatching { minimalApi.recordDecision(address, CoreTaskDecisionInput("q", "c")) }.exceptionOrNull() is UnsupportedOperationException)
        assertTrue(runCatching { minimalApi.editDecisionSupersedes(address, "dec-1", "") }.exceptionOrNull() is UnsupportedOperationException)
        assertTrue(runCatching { minimalApi.addLink(address, CoreTaskLinkInput("web", "https://example.com")) }.exceptionOrNull() is UnsupportedOperationException)
        assertTrue(runCatching { minimalApi.removeLink(address, "link-1") }.exceptionOrNull() is UnsupportedOperationException)
        assertTrue(runCatching { minimalApi.dismissDecision(address, "2026-12-12T00:00:00Z") }.exceptionOrNull() is UnsupportedOperationException)
        assertTrue(runCatching { minimalApi.undoDismissDecision(address, "2026-12-12T00:00:00Z", "dismiss_1") }.exceptionOrNull() is UnsupportedOperationException)
        assertTrue(
            runCatching {
                minimalApi.handoff(address, CoreTaskHandoffInput(operationId = "op-1", launcher = "claude"))
            }.exceptionOrNull() is UnsupportedOperationException,
        )
        assertTrue(runCatching { minimalApi.bindAgent(address, "studio", "sess-1") }.exceptionOrNull() is UnsupportedOperationException)
        assertTrue(runCatching { minimalApi.unbindAgent(address, "studio", "sess-1") }.exceptionOrNull() is UnsupportedOperationException)

        val handoffJson = JsonCodec.encodeToJsonElement(
            CoreTaskHandoffInput(
                operationId = "op-handoff-1",
                machine = "studio",
                launcher = "codex",
                prompt = "Continue rollout",
                regenerate = true,
                deferOnMissingSources = true,
            ),
        ).jsonObject
        assertEquals(JsonPrimitive("op-handoff-1"), handoffJson["operation_id"])
        assertEquals(JsonPrimitive("studio"), handoffJson["machine"])
        assertEquals(JsonPrimitive("codex"), handoffJson["launcher"])
        assertEquals(JsonPrimitive("Continue rollout"), handoffJson["prompt"])
        assertEquals(JsonPrimitive(true), handoffJson["regenerate"])
        assertEquals(JsonPrimitive(true), handoffJson["defer_on_missing_sources"])
    }
}
