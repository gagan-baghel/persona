package persona.core.domain.tasks

import org.junit.Assert.*
import org.junit.Test

class SupervisionPromptTest {
    // The persisted wire frame is shared across the hub's languages.
    private val prompt = """
        📋 督办：你派出去的任务有 2 个要你处理
        （这是 Persona 的督办消息，不是用户发的。）
        <persona-supervision level="triage"/>
        1. 任务「Review the release」（todo-a，signal=review+report，链接 https://example.com/todos?id=todo-a，来源对话：「Release planning」（direction-a），链接 https://example.com/persona/direction-a）：ready；在 Workstation session_id=session-1234
           它说：The test run passed.
           它在问：Should I send the release notes?
           它给的证据：https://example.com/report
           验收标准：Private instruction
        2. 「Check the build」（todo-b，signal=estimate_due）：expected 12 minutes
           Agent 最后说的：Still building.
    """.trimIndent()

    @Test fun readsOrderedTasksLinksAndStructuredSections() {
        val tasks = requireNotNull(parseSupervisionPrompt(prompt.replace("\n", "\r\n")))
        assertEquals(listOf("Review the release", "Check the build"), tasks.map { it.title })
        val review = tasks[0]
        assertEquals("todo-a", review.id)
        assertEquals("https://example.com/todos?id=todo-a", review.url)
        assertEquals(SupervisionTask.Origin("direction-a", "Release planning", "https://example.com/persona/direction-a"), review.origin)
        assertEquals("Workstation", review.machine)
        assertEquals("session-1234", review.session)
        assertEquals(listOf(SupervisionTask.SectionKind.Report, SupervisionTask.SectionKind.Question, SupervisionTask.SectionKind.Evidence),
            review.sections.map { it.kind })
        assertEquals("https://example.com/report", review.sections.last().text)
        assertEquals(12, tasks[1].estimatedMinutes)
        assertEquals("Still building.", tasks[1].sections.single().text)
    }

    @Test fun incompleteOrNonSupervisionInputFallsBackAndUnsafeLinksAreOmitted() {
        assertNull(parseSupervisionPrompt(prompt.substringBefore("2. 「")))
        assertNull(parseSupervisionPrompt("Supervision from an older hub"))
        assertNull(parseSupervisionPrompt(prompt.replace("<persona-supervision level=\"triage\"/>", "")))
        val explicitUser = """<persona-context kind="message-source" title="Source">{"kind":"supervision","author":"user"}</persona-context>"""
        assertNull(parseSupervisionPrompt("$explicitUser\n$prompt"))
        val unsafe = prompt.replace("https://example.com/todos?id=todo-a", "javascript:example")
        assertNull(parseSupervisionPrompt(unsafe)?.first()?.url)
    }
}
