package persona.core.data

import kotlinx.serialization.json.Json
import org.junit.Assert.assertEquals
import org.junit.Test
import persona.core.contracts.Elicitation
import persona.core.contracts.Interaction
import persona.core.contracts.Question
import persona.core.contracts.ScreenDialog

class InboxInteractionAskLineTest {
    private fun card(kind: String) = Interaction(id = "ix", machineId = "mac", sessionId = "s1", kind = kind)

    @Test fun permissionAndScreenKeepCommandsAndGlobsVerbatim() {
        val command = "find . -not -path '*/.*' | sort;\n  du -sh * __init__.py"
        assertEquals(
            "find . -not -path '*/.*' | sort; du -sh * __init__.py",
            inboxInteractionAskLine(card("permission").copy(toolName = "Bash", summary = command)),
        )
        assertEquals(
            "# check\nfind . -not -path '*/.*'".replace(Regex("\\s+"), " "),
            inboxInteractionAskLine(
                card("permission").copy(
                    toolName = "Bash",
                    toolInput = Json.parseToJsonElement("""{"command":"# check\nfind . -not -path '*/.*'"}"""),
                ),
            ),
        )
        assertEquals(
            "Run `ls *.go` in **repo**?",
            inboxInteractionAskLine(card("screen").copy(dialog = ScreenDialog(question = "Run `ls *.go` in **repo**?"))),
        )
    }

    @Test fun questionPlanAndElicitationStripMarkdown() {
        assertEquals(
            "Use which framework?",
            inboxInteractionAskLine(card("question").copy(questions = listOf(Question("Use **which**\n- `framework`?")))),
        )
        assertEquals(
            "Support HEIC",
            inboxInteractionAskLine(card("plan").copy(plan = "## **Support** HEIC\n1. Convert with `sips`")),
        )
        assertEquals(
            "Select target environment",
            inboxInteractionAskLine(card("elicitation").copy(elicitation = Elicitation(message = "Select **target** `environment`"))),
        )
    }
}
