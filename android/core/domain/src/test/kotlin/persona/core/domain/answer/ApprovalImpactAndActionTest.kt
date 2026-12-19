package persona.core.domain.answer

import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.GatedCommandSummary
import persona.core.contracts.Interaction

class ApprovalImpactAndActionTest {
    private fun bash(command: String, readOnly: Boolean? = null, gated: GatedCommandSummary? = null) = Interaction(
        id = "ix-bash",
        kind = "permission",
        toolName = "Bash",
        toolInput = buildJsonObject { put("command", JsonPrimitive(command)) },
        readOnlyCommand = readOnly,
        gatedCommand = gated,
    )

    @Test
    fun readOnlyFindSortPipelineWithTildeApprovesInOneTapWithDescriptiveVerb() {
        val ix = bash("find ~/docs -maxdepth 2 | sort")
        val action = approvalAction(ix)
        assertEquals(ActionImpact.LocalRead, action.impact)
        assertEquals(listOf("read_files"), action.verbs)
        assertFalse(action.complex)
        assertNull(confirmationImpact(ix))
    }

    @Test
    fun commonLocalInspectionAndTestCommandsApproveInOneTap() {
        for (cmd in listOf(
            "npm test",
            "go test ./...",
            "swift test",
            "pytest -q",
            "cargo check",
            "git diff",
            "git branch -a",
            "git status",
            "ls -la ~/workspace",
        )) {
            val ix = bash(cmd)
            assertNull("Expected one-tap approval for `$cmd`", confirmationImpact(ix))
            assertFalse("Expected non-unknown verb for `$cmd`", approvalAction(ix).verbs == listOf("unknown"))
        }
    }

    @Test
    fun dangerousCommandsRequireTwoTapConfirmationAndHideAlwaysAllow() {
        val cases = listOf(
            "git push origin main" to ApprovalImpact.Push,
            "npm publish" to ApprovalImpact.Publish,
            "kubectl apply -f deploy.yaml" to ApprovalImpact.Deploy,
            "rm -rf dist/" to ApprovalImpact.Irreversible,
            "curl -X POST https://api.example.com/hook" to ApprovalImpact.External,
            "ssh prod 'systemctl restart app'" to ApprovalImpact.External,
        )
        for ((cmd, expected) in cases) {
            val ix = bash(cmd)
            val confirm = confirmationImpact(ix)
            assertEquals("Unexpected confirmation impact for `$cmd`", expected, confirm)
            assertTrue("Expected dangerous confirm impact for `$cmd`", isDangerousConfirmImpact(confirm))
        }
    }

    @Test
    fun quotedAndUnquotedUnsafeRedirectsAndGitOutputFlagStayGuarded() {
        val redirected = bash("git diff > /tmp/patch.diff")
        assertEquals(ActionImpact.Unknown, approvalAction(redirected).impact)
        assertEquals(ApprovalImpact.Unknown, confirmationImpact(redirected))

        val quotedRedirect = bash("""echo hi > "/etc/hosts"""")
        assertEquals(ApprovalImpact.Unknown, approvalImpact(quotedRedirect))

        val gitOutput = bash("git diff --output=/tmp/out.patch")
        assertEquals(listOf("write_files"), approvalAction(gitOutput).verbs)

        val opaque = bash("python3 -c 'import os; print(os.getcwd())'")
        assertEquals(ApprovalImpact.Unknown, confirmationImpact(opaque))
        assertFalse(isDangerousConfirmImpact(ApprovalImpact.Unknown))
    }

    @Test
    fun sendAndOutwardToolsRequireTwoTapConfirmation() {
        val larkSend = Interaction(id = "ix-send", kind = "permission", toolName = "lark_send")
        assertEquals(ApprovalImpact.Send, confirmationImpact(larkSend))
        assertTrue(isDangerousConfirmImpact(ApprovalImpact.Send))

        val outwardWrite = Interaction(
            id = "ix-outward",
            kind = "permission",
            toolName = "custom_tool",
            outwardWrite = true,
        )
        assertEquals(ApprovalImpact.External, confirmationImpact(outwardWrite))
        assertTrue(isDangerousConfirmImpact(ApprovalImpact.External))
    }

    @Test
    fun gatedNonReadCommandKeepsConfirmationGate() {
        val gatedWrite = bash(
            "npm test",
            gated = GatedCommandSummary(risk = "write", script = true, lineCount = 5),
        )
        assertEquals(ApprovalImpact.Unknown, confirmationImpact(gatedWrite))
    }

    @Test
    fun sentenceCaseActionsLowercasesFollowUpVerbsExceptAcronyms() {
        assertEquals(
            listOf("Inspect local files", "run tests or checks", "API request"),
            sentenceCaseActions(listOf("Inspect local files", "Run tests or checks", "API request")),
        )
    }
}
