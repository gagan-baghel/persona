package persona.core.domain.lines

import kotlinx.serialization.json.Json
import kotlinx.serialization.json.add
import kotlinx.serialization.json.buildJsonArray
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.put
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.Interaction
import persona.core.contracts.Item
import persona.core.contracts.SessionKey
import persona.core.contracts.ToolOutcome
import persona.core.domain.ChatTaps
import java.io.File

class ApprovalWaitTest {
    private val json = Json { ignoreUnknownKeys = true }

    private fun card(
        id: String = "ix1",
        machineId: String = "m1",
        sessionId: String = "s1",
        kind: String = "permission",
        toolName: String = "Bash",
        toolUseId: String? = "toolu_1",
        command: String? = null,
        createdAt: String? = null,
        mirrorOf: String? = null,
    ) = Interaction(
        id = id,
        machineId = machineId,
        sessionId = sessionId,
        kind = kind,
        toolName = toolName,
        toolUseId = toolUseId,
        toolInput = command?.let { buildJsonObject { put("command", it) } },
        createdAt = createdAt,
        mirrorOf = mirrorOf,
    )

    private fun toolCall(
        id: String,
        toolUseId: String? = id,
        command: String = "rm /tmp/x",
        result: LineItem? = null,
        ts: String? = null,
        toolName: String = "Bash",
    ): ToolCall {
        val use = LineItem(
            Item(
                id = id,
                seq = 1,
                ts = ts,
                role = "assistant",
                kind = "tool_use",
                toolName = toolName,
                toolUseId = toolUseId,
                toolInput = buildJsonObject { put("command", command) },
            ),
        )
        return ToolCall(use = use, result = result, images = emptyList())
    }

    private fun deniedItem(
        text: String,
        isError: Boolean? = true,
        outcome: ToolOutcome? = null,
    ): Item = Item(
        id = "r",
        seq = 2,
        role = "user",
        kind = "tool_result",
        isError = isError,
        outcome = outcome,
        text = text,
    )

    private fun repoRoot(): File {
        val configured = System.getProperty("persona.repo.root")?.takeIf(String::isNotBlank)?.let(::File)
        if (configured != null && configured.isDirectory) return configured
        return generateSequence(File("").absoluteFile) { it.parentFile }
            .first { File(it, "web/src/lib/approval-denial-prefixes.json").exists() }
    }

    @Test fun commandFromToolInputNormalizesStringsAndArgvArrays() {
        assertEquals("rm /tmp/x", commandFromToolInput(buildJsonObject { put("command", "  rm /tmp/x  ") }))
        assertEquals("ls -la", commandFromToolInput(buildJsonObject { put("cmd", " ls -la ") }))
        assertEquals(
            "git status --short",
            commandFromToolInput(
                buildJsonObject {
                    put(
                        "command",
                        buildJsonArray {
                            add("git")
                            add("status")
                            add("--short")
                        },
                    )
                },
            ),
        )
        assertEquals("", commandFromToolInput(null))
    }

    @Test fun interactionAwaitsCallMatchesToolUseIdAndScope() {
        val ref = CallRef(machineId = "m1", sessionId = "s1", toolUseId = "toolu_1", hasResult = false)
        assertTrue(interactionAwaitsCall(card(), ref))
        assertTrue(interactionAwaitsCall(card(kind = " PERMISSION ", toolUseId = " toolu_1 "), ref))
        assertFalse(interactionAwaitsCall(card(), ref.copy(toolUseId = "toolu_other")))
        assertFalse(interactionAwaitsCall(card(), ref.copy(machineId = "m2")))
        assertFalse(interactionAwaitsCall(card(), ref.copy(sessionId = "s2")))
    }

    @Test fun interactionAwaitsCallIgnoresNonPermissionAndMirrors() {
        val ref = CallRef(sessionId = "s1", toolUseId = "toolu_1", hasResult = false)
        assertFalse(interactionAwaitsCall(card(kind = "question"), ref))
        assertFalse(interactionAwaitsCall(card(kind = "plan"), ref))
        assertFalse(interactionAwaitsCall(card(mirrorOf = "ix_parent"), ref))
    }

    @Test fun interactionAwaitsCallFallsBackToCommandWhenEitherSideLacksId() {
        val idless = card(toolUseId = null, command = "rm /tmp/x")
        val refWithId = CallRef(sessionId = "s1", toolUseId = "toolu_step", command = "rm /tmp/x", hasResult = false)
        assertTrue(interactionAwaitsCall(idless, refWithId))
        assertTrue(interactionAwaitsCall(idless, CallRef(sessionId = "s1", command = "rm /tmp/x", hasResult = false)))
        assertFalse(interactionAwaitsCall(idless, CallRef(sessionId = "s1", command = "ls", hasResult = false)))
        assertFalse(interactionAwaitsCall(idless, CallRef(sessionId = "s1", command = "rm /tmp/x", hasResult = true)))
    }

    @Test fun interactionAwaitsCallTreatsFinishedResultAsNotWaiting() {
        val ref = CallRef(sessionId = "s1", toolUseId = "toolu_1", hasResult = true)
        assertFalse(interactionAwaitsCall(card(), ref))
    }

    @Test fun resolveAwaitingCallDisambiguatesIdenticalCommandsDeterministically() {
        val ix = card(toolUseId = null, createdAt = "2026-12-09T10:00:05Z", command = "rm /tmp/x")
        val calls = listOf(
            AwaitingStepCandidate(key = "a", command = "rm /tmp/x", hasResult = false, order = 0, useTs = "2026-12-09T09:59:00Z"),
            AwaitingStepCandidate(key = "b", command = "rm /tmp/x", hasResult = false, order = 1, useTs = "2026-12-09T10:00:02Z"),
        )
        assertEquals("b", resolveAwaitingCall(ix, calls)?.key)
        assertEquals("b", resolveAwaitingCall(ix.copy(createdAt = null), calls)?.key)

        val equalTs = listOf(
            AwaitingStepCandidate(key = "a", command = "rm /tmp/x", hasResult = false, order = 0, useTs = "2026-12-09T10:00:00Z"),
            AwaitingStepCandidate(key = "b", command = "rm /tmp/x", hasResult = false, order = 1, useTs = "2026-12-09T10:00:00Z"),
        )
        assertEquals("b", resolveAwaitingCall(ix, equalTs)?.key)

        val withDone = listOf(
            AwaitingStepCandidate(key = "done", command = "rm /tmp/x", hasResult = true, order = 0),
            AwaitingStepCandidate(key = "live", command = "rm /tmp/x", hasResult = false, order = 1),
        )
        assertEquals("live", resolveAwaitingCall(ix, withDone)?.key)

        val idCard = card(toolUseId = "toolu_9")
        val byId = listOf(
            AwaitingStepCandidate(key = "k1", toolUseId = "toolu_1", command = "x", hasResult = false),
            AwaitingStepCandidate(key = "k9", toolUseId = "toolu_9", command = "y", hasResult = false),
        )
        assertEquals("k9", resolveAwaitingCall(idCard, byId)?.key)
        assertNull(resolveAwaitingCall(card(kind = "question"), byId))
    }

    @Test fun assignAwaitingStepsEnforcesOneToOneAndPinsAcrossFinish() {
        val liveSteps = listOf(
            AwaitingStepCandidate(key = "old", toolUseId = "u_old", command = "rm x", hasResult = false, order = 0, useTs = "2026-12-09T09:59:00Z"),
            AwaitingStepCandidate(key = "new", toolUseId = "u_new", command = "rm x", hasResult = false, order = 1, useTs = "2026-12-09T10:00:02Z"),
        )
        val cmdCard1 = card(id = "c1", toolUseId = null, createdAt = "2026-12-09T10:00:05Z", command = "rm x")
        val cmdCard2 = card(id = "c2", toolUseId = null, createdAt = "2026-12-09T10:00:06Z", command = "rm x")

        assertEquals(setOf("new"), assignAwaitingSteps(listOf(cmdCard1), liveSteps))
        assertEquals(setOf("old", "new"), assignAwaitingSteps(listOf(cmdCard1, cmdCard2), liveSteps))

        // ID cards claim exact matches first.
        val idCard = card(id = "c_id", toolUseId = "u_old")
        assertEquals(setOf("old", "new"), assignAwaitingSteps(listOf(cmdCard1, idCard), liveSteps))

        // Scope filtering excludes other sessions/machines.
        val scope = AwaitingScope(machineId = "m1", sessionId = "s1")
        assertEquals(emptySet<String>(), assignAwaitingSteps(listOf(cmdCard1.copy(sessionId = "other")), liveSteps, scope))
        assertEquals(emptySet<String>(), assignAwaitingSteps(listOf(cmdCard1.copy(machineId = "m2")), liveSteps, scope))
        assertEquals(setOf("new"), assignAwaitingSteps(listOf(cmdCard1), liveSteps, scope))

        // Once the chosen call finishes, the card stays pinned to it rather than jumping to the older sibling.
        val afterFinish = listOf(liveSteps[0], liveSteps[1].copy(hasResult = true))
        assertEquals(emptySet<String>(), assignAwaitingSteps(listOf(cmdCard1), afterFinish))
        // A second card can still claim the remaining live sibling.
        assertEquals(setOf("old"), assignAwaitingSteps(listOf(cmdCard1, cmdCard2), afterFinish))
    }

    @Test fun awaitingApprovalStepIdsHandlesNonTerminalPlaceholdersAndDeduplicatesUnfoldedSteps() {
        val placeholderResult = LineItem(
            item = Item(id = "n1", seq = 2, role = "assistant", kind = "notice", toolUseId = "toolu_wait", text = "pending"),
            task = TaskNote(kind = "bash", title = "Waiting", status = "waiting", toolUseId = "toolu_wait"),
        )
        val waitingCall = toolCall(id = "call_wait", toolUseId = "toolu_wait", command = "rm /tmp/a", result = placeholderResult)
        val doneCall = toolCall(
            id = "call_done",
            toolUseId = "toolu_done",
            command = "echo ok",
            result = LineItem(Item(id = "r_done", seq = 3, role = "user", kind = "tool_result", toolUseId = "toolu_done", text = "ok")),
        )
        val lines = listOf(
            ChatLine.Work(
                id = "w1",
                steps = listOf(WorkItem.Tool(waitingCall), WorkItem.Tool(doneCall)),
                live = true,
                start = null,
                end = null,
                open = true,
            ),
            ChatLine.Step("w1", WorkItem.Tool(waitingCall), first = true),
            ChatLine.Step("w1", WorkItem.Tool(doneCall), first = false),
        )
        assertEquals(2, collectToolCalls(lines).size)
        val pending = listOf(card(id = "ix_wait", machineId = "m1", sessionId = "s1", toolUseId = "toolu_wait", command = "rm /tmp/a"))
        assertEquals(
            setOf("call_wait"),
            awaitingApprovalStepIds(pending, lines, SessionKey("m1", "s1")),
        )
    }

    @Test fun awaitingApprovalStepIdsRetainsCrossHomeAndFoldedSideCardsAndHonorsOptimisticTaps() {
        val childKey = SessionKey("m1", "child-agent")
        val waitingCall = toolCall(id = "call_child", toolUseId = "toolu_child", command = "rm /tmp/child")
        val lines = listOf(
            ChatLine.Work(
                id = "w-child",
                steps = listOf(WorkItem.Tool(waitingCall)),
                live = true,
                start = null,
                end = null,
                open = true,
            ),
        )
        // Cross-home task-dispatched card (homeKey = m1/main != childKey) and folded side card still belong to childKey.
        val crossHomeCard = card(
            id = "ix_cross",
            machineId = "m1",
            sessionId = "child-agent",
            toolUseId = "toolu_child",
            command = "rm /tmp/child",
        ).copy(foldedUnder = "main", foldedSide = "side-1")
        assertEquals(SessionKey("m1", "main"), crossHomeCard.homeKey)
        assertEquals(setOf("call_child"), awaitingApprovalStepIds(ChatTaps().shown(listOf(crossHomeCard)), lines, childKey))
        // Optimistic tap dismissal hides the waiting step immediately.
        assertEquals(
            emptySet<String>(),
            awaitingApprovalStepIds(ChatTaps(resolved = setOf("ix_cross")).shown(listOf(crossHomeCard)), lines, childKey),
        )
    }

    @Test fun resultIsApprovalDeniedMatchesStructuredOutcomeAndAllShippedPrefixes() {
        assertTrue(resultIsApprovalDenied(deniedItem("anything"), outcomeStatus = "denied"))
        assertTrue(resultIsApprovalDenied(deniedItem("anything"), outcomeStatus = " DENIED "))
        // Structured Item.outcome decoded from wire wins directly (Codex declined / Claude rule/auto-mode denial).
        assertTrue(resultIsApprovalDenied(deniedItem("denied by rule", isError = true, outcome = ToolOutcome(status = "denied"))))
        assertTrue(resultIsApprovalDenied(deniedItem("codex declined", isError = null, outcome = ToolOutcome(status = "denied"))))
        assertTrue(toolCall("c_outcome", result = LineItem(deniedItem("rule denied", outcome = ToolOutcome(status = "denied")))).isApprovalDenied())
        assertFalse(resultIsApprovalDenied(deniedItem("rm: Permission denied", isError = true, outcome = ToolOutcome(status = "failed"))))
        assertFalse(resultIsApprovalDenied(deniedItem("future status", isError = true, outcome = ToolOutcome(status = "unknown"))))
        assertFalse(resultIsApprovalDenied(null))
        assertFalse(resultIsApprovalDenied(deniedItem("The owner rejected this tool call from the Persona app.", isError = false)))

        assertEquals(12, ApprovalDenialPrefixes.all.size)
        for (prefix in ApprovalDenialPrefixes.all) {
            assertTrue("Expected prefix to match: $prefix", resultIsApprovalDenied(deniedItem("$prefix\nFeedback note")))
        }

        val osErrors = listOf(
            "rm: cannot remove '/root/x': Permission denied",
            "用户权限不足，拒绝访问该文件。",
            "権限がありません: ファイルへのアクセスが拒否されました。",
            "This permission request was not answered in time and the configured default was applied.",
        )
        for (text in osErrors) {
            assertFalse("OS/timeout error must not match as approval denial: $text", resultIsApprovalDenied(deniedItem(text)))
        }
    }

    @Test fun denialPrefixCatalogMatchesWebAndServerAgentReceiptsByteForByte() {
        val root = repoRoot()
        val webFile = File(root, "web/src/lib/approval-denial-prefixes.json")
        val webCatalog = json.decodeFromString<ApprovalDenialPrefixCatalog>(webFile.readText(Charsets.UTF_8))
        assertEquals(webCatalog, ApprovalDenialPrefixes.catalog)

        val keys = listOf("perm_prefix_owner", "perm_prefix_dispatcher", "perm_prefix_chain", "perm_prefix_policy")
        val langEntries = listOf(
            "en" to ApprovalDenialPrefixes.catalog.en,
            "zh-Hans" to ApprovalDenialPrefixes.catalog.zhHans,
            "ja" to ApprovalDenialPrefixes.catalog.ja,
        )
        for ((lang, actual) in langEntries) {
            val receiptsFile = File(root, "server/internal/i18n/locales/$lang/agent-receipts.json")
            val obj = json.parseToJsonElement(receiptsFile.readText(Charsets.UTF_8)).jsonObject
            val expected = keys.map { key -> obj.getValue(key).jsonPrimitive.content }
            assertEquals("Denial prefixes drifted from server catalog for $lang", expected, actual)
        }
    }
}
