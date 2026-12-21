package persona.feature.agents

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.todoContextXml
import persona.core.contracts.todoHandOffPrompt

class TodosLogicTest {
    @Test
    fun contextXmlAndHandOffPromptFormatting() {
        val xml = todoContextXml("优化冷启动", "说明内容")
        assertTrue(xml.startsWith("<persona-context kind=\"context\" title=\"待办 · 优化冷启动\" url=\"\">"))
        assertTrue(xml.contains("说明内容"))
        assertTrue(xml.endsWith("</persona-context>"))

        val promptWithInstruction = todoHandOffPrompt("优化冷启动", "说明内容", "先查 Profiler trace")
        assertTrue(promptWithInstruction.contains(xml))
        assertTrue(promptWithInstruction.endsWith("\n\n先查 Profiler trace"))

        val promptEmptyInstruction = todoHandOffPrompt("优化冷启动", "说明内容", "   ")
        assertEquals(xml, promptEmptyInstruction)
    }
}
