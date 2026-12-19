package persona.core.domain.lines

import kotlinx.serialization.json.buildJsonArray
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.Item
import persona.core.contracts.api.ModelProfileTier
import persona.core.contracts.api.ModelRole
import persona.core.domain.parseContexts

class CollaborationCallsTest {
    @Test fun aRoleTakesItsOwnTopLevelRowOnlyWhenEnabled() {
        val items = listOf(
            Item("question", 1, kind = "text", role = "user", text = "Check the notes"),
            Item("before", 2, kind = "tool_use", role = "assistant", toolUseId = "before", toolName = "Read"),
            Item("result-before", 3, kind = "tool_result", role = "user", toolUseId = "before", text = "Notes found"),
            Item("review", 4, kind = "tool_use", role = "assistant", toolUseId = "review", toolName = "mcp__persona__task_spawn",
                toolInput = buildJsonObject { put("tier", "@review") }),
            Item("review-result", 5, kind = "tool_result", role = "user", toolUseId = "review", text = "Checked"),
            Item("answer", 6, kind = "text", role = "assistant", text = "Ready"),
        ).map(::LineItem)
        val memo = ChatLinesMemo()
        val off = memo.lines(items).lines
        assertTrue(off.none { it is ChatLine.Collaboration })
        assertEquals(listOf("before", "review"), off.filterIsInstance<ChatLine.Work>().single().steps.map { it.id })
        val on = memo.lines(items, LineOptions(collaborationRoles = true)).lines
        val summary = on.filterIsInstance<ChatLine.Work>().single()
        val role = on.filterIsInstance<ChatLine.Collaboration>().single()
        assertEquals(listOf("before"), summary.steps.map { it.id })
        assertEquals("review", role.role)
        assertEquals("review-result", role.call.result?.id)
        assertTrue(on.indexOf(summary) < on.indexOf(role))
        assertEquals(off, memo.lines(items).lines)
    }

    @Test fun failedDispatchAttemptsAndRetriesStayInsideTheWorkSummary() {
        val role = buildJsonObject { put("tier", "@review") }
        val single = buildJsonObject { put("tasks", buildJsonArray { add(role) }) }
        val items = listOf(
            Item("question", 1, kind = "text", role = "user", text = "Check the notes"),
            Item("start", 2, kind = "tool_use", role = "assistant", toolUseId = "start", toolName = "mcp__persona__agent_start", toolInput = role),
            Item("start-failed", 3, kind = "tool_result", role = "user", toolUseId = "start", text = "No role was available.", isError = true),
            Item("retry", 4, kind = "tool_use", role = "assistant", toolUseId = "retry", toolName = "mcp__persona__agent_start", toolInput = role),
            Item("retry-ok", 5, kind = "tool_result", role = "user", toolUseId = "retry", text = "Started"),
            Item("plan", 6, kind = "tool_use", role = "assistant", toolUseId = "plan", toolName = "mcp__persona__task_plan", toolInput = single),
            Item("plan-ok", 7, kind = "tool_result", role = "user", toolUseId = "plan", text = "Planned"),
            Item("answer", 8, kind = "text", role = "assistant", text = "On it"),
        ).map(::LineItem)
        val lines = ChatLinesMemo().lines(items, LineOptions(collaborationRoles = true)).lines
        assertTrue(lines.none { it is ChatLine.Collaboration })
        assertEquals(listOf("start", "retry", "plan"), lines.filterIsInstance<ChatLine.Work>().single().steps.map { it.id })

        val spawn = listOf(
            Item("question", 1, kind = "text", role = "user", text = "Check the notes"),
            Item("spawn", 2, kind = "tool_use", role = "assistant", toolUseId = "spawn", toolName = "mcp__persona__task_spawn", toolInput = role),
            Item("spawn-failed", 3, kind = "tool_result", role = "user", toolUseId = "spawn", text = "Could not start.", isError = true),
            Item("answer", 4, kind = "text", role = "assistant", text = "No luck"),
        ).map(::LineItem)
        val failed = ChatLinesMemo().lines(spawn, LineOptions(collaborationRoles = true)).lines
        assertTrue(failed.none { it is ChatLine.Collaboration })
        assertEquals("spawn", failed.filterIsInstance<ChatLine.Work>().single().steps.single().id)
    }

    @Test fun roleNamesPreferTheRecordedNameThenTheCatalogThenTheHandle() {
        val catalog = mapOf("dev" to ModelRole(ModelProfileTier(displayName = "Developer", launcher = "codex", aliases = listOf("build"))))
        assertEquals("Build Engineer", CollaborationCalls.resolveRole(
            CollaborationCalls.RoleIdentity("dev", "Build Engineer", "claude"), catalog).name)
        assertEquals("Developer", CollaborationCalls.resolveRole(
            CollaborationCalls.RoleIdentity("@BUILD", null, null), catalog).name)
        assertEquals("@retired", CollaborationCalls.resolveRole(
            CollaborationCalls.RoleIdentity("retired", null, null), catalog).name)
        assertNull(CollaborationCalls.resolveRole(CollaborationCalls.RoleIdentity(null, null, null), catalog).name)
        assertEquals("codex", CollaborationCalls.resolveRole(
            CollaborationCalls.RoleIdentity("dev", null, null), catalog).engine)
    }

    @Test fun aLaunchReceiptCarriesTheRecordedRoleAndChild() {
        val receipt = CollaborationCalls.receipt(LineItem(Item("result", kind = "tool_result", text = """
            {"session_id":"child-1","machine_id":"mac","todo_id":"t1",
             "launch":{"preset":"dev","preset_display_name":"Build Engineer","agent":"claude","actual_model":"opus","speed":"fast"}}
        """.trimIndent())))
        assertEquals("child-1", receipt?.sessionId)
        assertEquals("mac", receipt?.machineId)
        assertEquals("t1", receipt?.todoId)
        assertEquals("dev", receipt?.role?.handle)
        assertEquals("Build Engineer", receipt?.role?.displayName)
        assertEquals("claude", receipt?.role?.engine)
        assertEquals("opus", receipt?.model)
        assertEquals("fast", receipt?.speed)
        assertNull(CollaborationCalls.receipt(LineItem(Item("plain", kind = "tool_result", text = "A worker started."))))
    }

    @Test fun anUnrelatedToolAndMultiTaskPlanStayOrdinary() {
        val one = buildJsonObject { put("tier", "review") }
        val tasks = buildJsonObject { put("tasks", buildJsonArray { add(one); add(one) }) }
        fun call(name: String, input: kotlinx.serialization.json.JsonObject) = ToolCall(
            LineItem(Item("call", role = "assistant", kind = "tool_use", toolName = name, toolInput = input)), null, emptyList(),
        )
        assertNull(CollaborationCalls.role(call("mcp__other__agent_start", one)))
        assertNull(CollaborationCalls.role(call("task_plan", tasks)))
        assertEquals("review", CollaborationCalls.role(call("agent_start", one)))
        val single = buildJsonObject { put("tasks", buildJsonArray { add(one) }) }
        assertEquals("review", CollaborationCalls.role(call("task_plan", single)))
    }

    @Test fun aSameEngineCompactHandoffRequiresOptIn() {
        val context = parseContexts("""
            <persona-context kind="engine-switch" from="runtime" to="runtime" handoff_id="artifact" todo_id="task" from_tier="collect" to_tier="review">Summary</persona-context>
        """.trimIndent()).first.single()
        assertNull(EngineChanges.fromContext(context))
        val change = EngineChanges.fromContext(context, collaborationRoles = true)
        assertEquals("Summary", change?.handoff)
        assertEquals(CompactHandoffReference("artifact", "task", "collect", "review"), change?.compact)
    }
}
