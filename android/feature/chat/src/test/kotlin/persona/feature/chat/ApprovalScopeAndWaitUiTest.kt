package persona.feature.chat

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshots.Snapshot
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.test.SemanticsMatcher
import androidx.compose.ui.test.assert
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithContentDescription
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import coil3.ImageLoader
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.Interaction
import persona.core.contracts.Item
import persona.core.contracts.Resolution
import persona.core.contracts.SessionKey
import persona.core.contracts.ToolOutcome
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.domain.ChatTaps
import persona.core.domain.lines.ChatLine
import persona.core.domain.lines.LineItem
import persona.core.domain.lines.TaskNote
import persona.core.domain.lines.ToolCall
import persona.core.domain.lines.WorkItem
import persona.core.domain.lines.awaitingApprovalStepIds
import java.io.File
import java.time.Instant

/**
 * Verifies #27830 on 360dp phone viewports across EN/ZH/JA and light/dark themes:
 * 1) Bash Always-allow scope warning copy matches Web #27844 without redundant prefixing or clipping;
 * 2) Tool step rows and WorkGroup summaries distinguish Waiting for approval vs Approval declined vs Generic failure.
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class ApprovalScopeAndWaitUiTest {
    @get:Rule val rule = createComposeRule()

    private fun shotDir(): File? = (System.getProperty("persona.shots") ?: System.getenv("PERSONA_SHOTS"))
        ?.takeIf(String::isNotBlank)
        ?.let { File(it).also(File::mkdirs) }

    private fun saveShot(name: String) {
        val dir = shotDir() ?: return
        val bitmap = rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap()
        File(dir, name).outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
    }

    private fun readOnlyBashCard() = Interaction(
        id = "ix-bash-scope",
        machineId = "mac",
        sessionId = "s1",
        kind = "permission",
        toolName = "Bash",
        toolUseId = "toolu_scope",
        toolInput = buildJsonObject { put("command", JsonPrimitive("ls -la ~/workspace")) },
        alwaysHonored = true,
        alwaysKeys = listOf("tool:Bash"),
    )

    private fun assertAlwaysScopeAt360dp(
        lang: String,
        expectedCopy: String,
        forbiddenPrefix: String,
        alwaysButtonLabel: String,
    ) {
        val sent = mutableListOf<Resolution>()
        var dark by mutableStateOf(false)
        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                Column(
                    Modifier
                        .testTag("shot")
                        .width(360.dp)
                        .background(PersonaTheme.palette.background)
                        .padding(Tokens.Space.m),
                ) {
                    InteractionPanel(
                        requests = listOf(readOnlyBashCard()),
                        machine = null,
                        maxHeight = 600.dp,
                        busyId = null,
                        uncertainIds = emptySet(),
                        onResolve = { _, res -> sent += res },
                        onTerminal = null,
                        onOverlay = {},
                    )
                }
            }
        }
        rule.waitForIdle()
        val scopeNode = rule.onNodeWithTag("permission-always-scope")
        scopeNode.assertIsDisplayed()
        val bounds = scopeNode.fetchSemanticsNode().boundsInRoot
        assertTrue("Scope warning must have positive height", bounds.height > 0f)
        assertTrue("Scope warning must fit within 360dp width", bounds.right <= bounds.left + 1200f)
        rule.onNodeWithText(expectedCopy).assertIsDisplayed()
        assertFalse(
            "Bash Always-allow caption should not stutter with redundant prefix",
            rule.onNodeWithTag("permission-always-scope")
                .fetchSemanticsNode()
                .config[SemanticsProperties.Text]
                .joinToString("")
                .startsWith(forbiddenPrefix),
        )
        saveShot("always-allow-$lang-light.png")

        dark = true
        rule.waitForIdle()
        saveShot("always-allow-$lang-dark.png")

        // Verify the Always allow action still submits Resolution(allow = true, always = true) in one tap.
        rule.onNodeWithText(alwaysButtonLabel).performClick()
        rule.waitForIdle()
        assertEquals(1, sent.size)
        assertEquals(true, sent.single().allow)
        assertEquals(true, sent.single().always)
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h800dp-xhdpi", application = QuestionTestApplication::class)
    @Test fun bashAlwaysAllowWarningCopyEnglish360dp() = assertAlwaysScopeAt360dp(
        lang = "en",
        expectedCopy = "Always allow covers every shell command in this conversation, not only the command shown here — including later commands that change or delete files.",
        forbiddenPrefix = "Always allowing lets through:",
        alwaysButtonLabel = "Always allow in this session",
    )

    @Config(sdk = [35], qualifiers = "zh-w360dp-h800dp-xhdpi", application = QuestionTestApplication::class)
    @Test fun bashAlwaysAllowWarningCopyChinese360dp() = assertAlwaysScopeAt360dp(
        lang = "zh",
        expectedCopy = "选择「总是允许」后，本对话中的所有命令都属于授权范围，而不只是当前这一条，包括之后会修改或删除文件的命令。",
        forbiddenPrefix = "总是同意会放行：",
        alwaysButtonLabel = "本会话总是允许",
    )

    @Config(sdk = [35], qualifiers = "ja-w360dp-h800dp-xhdpi", application = QuestionTestApplication::class)
    @Test fun bashAlwaysAllowWarningCopyJapanese360dp() = assertAlwaysScopeAt360dp(
        lang = "ja",
        expectedCopy = "常に許可すると、この会話のすべてのシェルコマンドが許可の対象になります。表示されているこのコマンドだけでなく、後でファイルを変更・削除するコマンドも含まれます。",
        forbiddenPrefix = "常に許可すると次を通します：",
        alwaysButtonLabel = "このセッションでは常に許可",
    )

    private fun buildApprovalScenario(): Triple<List<ChatLine>, Set<String>, ChatLine.Work> {
        val sessionKey = SessionKey("mac", "s1")
        val now = Instant.parse("2026-12-15T06:00:00Z")
        val waitingUse = LineItem(
            Item(
                id = "step-wait",
                seq = 1,
                ts = now.toString(),
                role = "assistant",
                kind = "tool_use",
                toolName = "Bash",
                toolUseId = "toolu_wait",
                toolInput = buildJsonObject { put("command", JsonPrimitive("rm /tmp/scratch.txt")) },
            ),
        )
        // Non-terminal placeholder result still must show Waiting for approval, never Done.
        val waitingPlaceholder = LineItem(
            item = Item(
                id = "step-wait-placeholder",
                seq = 2,
                role = "assistant",
                kind = "notice",
                toolUseId = "toolu_wait",
                text = "waiting",
            ),
            task = TaskNote(kind = "bash", title = "Waiting", status = "waiting", toolUseId = "toolu_wait"),
        )
        val waitingCall = ToolCall(waitingUse, waitingPlaceholder, emptyList())

        val declinedUse = LineItem(
            Item(
                id = "step-declined",
                seq = 3,
                ts = now.plusSeconds(5).toString(),
                role = "assistant",
                kind = "tool_use",
                toolName = "Bash",
                toolUseId = "toolu_declined",
                toolInput = buildJsonObject { put("command", JsonPrimitive("git push --force")) },
            ),
        )
        val declinedResult = LineItem(
            Item(
                id = "step-declined-r",
                seq = 4,
                role = "user",
                kind = "tool_result",
                toolUseId = "toolu_declined",
                isError = true,
                text = "The owner rejected this tool call from the Persona app.",
            ),
        )
        val declinedCall = ToolCall(declinedUse, declinedResult, emptyList())

        val failedUse = LineItem(
            Item(
                id = "step-failed",
                seq = 5,
                ts = now.plusSeconds(10).toString(),
                role = "assistant",
                kind = "tool_use",
                toolName = "Bash",
                toolUseId = "toolu_failed",
                toolInput = buildJsonObject { put("command", JsonPrimitive("rm /root/protected")) },
            ),
        )
        val failedResult = LineItem(
            Item(
                id = "step-failed-r",
                seq = 6,
                role = "user",
                kind = "tool_result",
                toolUseId = "toolu_failed",
                isError = true,
                text = "rm: cannot remove '/root/protected': Permission denied",
            ),
        )
        val failedCall = ToolCall(failedUse, failedResult, emptyList())

        val doneUse = LineItem(
            Item(
                id = "step-done",
                seq = 7,
                ts = now.plusSeconds(15).toString(),
                role = "assistant",
                kind = "tool_use",
                toolName = "Bash",
                toolUseId = "toolu_done",
                toolInput = buildJsonObject { put("command", JsonPrimitive("git status --short")) },
            ),
        )
        val doneResult = LineItem(
            Item(
                id = "step-done-r",
                seq = 8,
                role = "user",
                kind = "tool_result",
                toolUseId = "toolu_done",
                isError = false,
                text = "clean",
            ),
        )
        val doneCall = ToolCall(doneUse, doneResult, emptyList())

        val steps = listOf(
            WorkItem.Tool(waitingCall),
            WorkItem.Tool(declinedCall),
            WorkItem.Tool(failedCall),
            WorkItem.Tool(doneCall),
        )
        val work = ChatLine.Work("w-approval", steps, live = false, start = now, end = now.plusSeconds(20), open = true)
        val lines = listOf(work) + steps.mapIndexed { index, step ->
            ChatLine.Step(work.id, step, first = index == 0)
        }
        val pendingCard = Interaction(
            id = "ix_wait",
            machineId = "mac",
            sessionId = "s1",
            kind = "permission",
            toolName = "Bash",
            toolUseId = "toolu_wait",
            toolInput = buildJsonObject { put("command", JsonPrimitive("rm /tmp/scratch.txt")) },
        )
        val awaitingIds = awaitingApprovalStepIds(listOf(pendingCard), lines, sessionKey)
        return Triple(lines, awaitingIds, work)
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h900dp-xhdpi", application = QuestionTestApplication::class)
    @Test fun approvalStepsAndWorkSummaryDistinguishWaitingDeclinedAndFailedEnglish() {
        val (lines, awaitingIds, work) = buildApprovalScenario()
        assertEquals(setOf("step-wait"), awaitingIds)

        var style by mutableStateOf(AppStyle.Glass)
        var dark by mutableStateOf(false)
        var summaryLive = ""
        var summaryPaused = ""
        rule.setContent {
            val res = LocalContext.current.resources
            summaryLive = remember(work, awaitingIds) {
                workSummary(res, work.copy(live = true), recordedDuration = null, awaitingSteps = awaitingIds)
            }
            summaryPaused = remember(work, awaitingIds) {
                workSummary(res, work, recordedDuration = 20, awaitingSteps = awaitingIds)
            }
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
                val context = LocalContext.current
                val loader = remember { ImageLoader.Builder(context).build() }
                DisposableEffect(loader) { onDispose { loader.shutdown() } }
                CompositionLocalProvider(LocalChatAwaitingApprovalSteps provides awaitingIds) {
                    Column(
                        Modifier
                            .testTag("shot")
                            .width(360.dp)
                            .background(PersonaTheme.palette.background)
                            .padding(Tokens.Space.m),
                        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    ) {
                        lines.forEachIndexed { idx, line ->
                            ChatLineContent(
                                line = line,
                                session = SessionKey("mac", "s1"),
                                loader = loader,
                                recordedDuration = 20,
                                onToggle = {},
                                onFold = {},
                                folding = emptySet(),
                                foldErrors = emptyMap(),
                                onFullText = {},
                                workRunning = true,
                                lastWorkStep = idx == lines.lastIndex,
                            )
                        }
                    }
                }
            }
        }
        rule.waitForIdle()
        // Live work group with an awaiting step says Waiting for approval, never Done/Running.
        assertEquals("Waiting for approval", summaryLive)
        // Paused work group surfaces waiting, declined, and generic failed separately.
        assertTrue("Paused summary should include waiting count: $summaryPaused", summaryPaused.contains("1 waiting for approval"))
        assertTrue("Paused summary should include declined count: $summaryPaused", summaryPaused.contains("1 declined"))
        assertTrue("Paused summary should include failed count: $summaryPaused", summaryPaused.contains("1 failed"))

        rule.onNodeWithTag("work-step-step-wait")
            .assertIsDisplayed()
            .assert(SemanticsMatcher.expectValue(SemanticsProperties.StateDescription, "Waiting for approval"))
        rule.onNodeWithTag("work-step-step-declined")
            .assertIsDisplayed()
            .assert(SemanticsMatcher.expectValue(SemanticsProperties.StateDescription, "Declined"))
        // Distinct icons: 1 waiting icon, 1 declined icon, 1 failed icon (not 2 failed icons).
        assertEquals(1, rule.onAllNodesWithContentDescription("Waiting for you").fetchSemanticsNodes().size)
        assertEquals(1, rule.onAllNodesWithContentDescription("Declined").fetchSemanticsNodes().size)
        assertEquals(1, rule.onAllNodesWithContentDescription("Failed").fetchSemanticsNodes().size)

        val corners = mutableListOf<Int>()
        for (s in listOf(AppStyle.Glass, AppStyle.Board)) {
            for (d in listOf(false, true)) {
                style = s
                dark = d
                Snapshot.sendApplyNotifications()
                rule.waitForIdle()
                val bitmap = rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap()
                corners += bitmap.getPixel(2, 2)
                saveShot("approval-steps-en-${s.name.lowercase()}-${if (d) "dark" else "light"}.png")
            }
        }
        assertNotEquals("light and dark backgrounds must differ", corners[0], corners[1])
    }

    @Config(sdk = [35], qualifiers = "zh-w360dp-h900dp-xhdpi", application = QuestionTestApplication::class)
    @Test fun approvalStepsAndWorkSummaryLocalizedChinese360dp() {
        val (lines, awaitingIds, work) = buildApprovalScenario()
        var dark by mutableStateOf(false)
        var summaryPaused = ""
        rule.setContent {
            val res = LocalContext.current.resources
            summaryPaused = remember(work, awaitingIds) {
                workSummary(res, work, recordedDuration = 20, awaitingSteps = awaitingIds)
            }
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                val context = LocalContext.current
                val loader = remember { ImageLoader.Builder(context).build() }
                DisposableEffect(loader) { onDispose { loader.shutdown() } }
                CompositionLocalProvider(LocalChatAwaitingApprovalSteps provides awaitingIds) {
                    Column(
                        Modifier
                            .testTag("shot")
                            .width(360.dp)
                            .background(PersonaTheme.palette.background)
                            .padding(Tokens.Space.m),
                        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    ) {
                        lines.forEachIndexed { idx, line ->
                            ChatLineContent(
                                line = line,
                                session = SessionKey("mac", "s1"),
                                loader = loader,
                                recordedDuration = 20,
                                onToggle = {},
                                onFold = {},
                                folding = emptySet(),
                                foldErrors = emptyMap(),
                                onFullText = {},
                                workRunning = true,
                                lastWorkStep = idx == lines.lastIndex,
                            )
                        }
                    }
                }
            }
        }
        rule.waitForIdle()
        assertTrue("ZH summary should include waiting: $summaryPaused", summaryPaused.contains("1 项等待审批"))
        assertTrue("ZH summary should include declined: $summaryPaused", summaryPaused.contains("1 项未批准"))
        assertTrue("ZH summary should include failed: $summaryPaused", summaryPaused.contains("1 项失败"))
        rule.onNodeWithText("等待批准").assertIsDisplayed()
        rule.onNodeWithText("未批准").assertIsDisplayed()
        saveShot("approval-steps-zh-glass-light.png")

        dark = true
        rule.waitForIdle()
        saveShot("approval-steps-zh-glass-dark.png")
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h900dp-xhdpi", application = QuestionTestApplication::class)
    @Test fun structuredOutcomeDenialCrossHomeCardAndAwaitingCollapsedErrorGuard() {
        val childKey = SessionKey("mac", "child-agent")
        val now = Instant.parse("2026-12-15T06:00:00Z")
        // Awaiting step that also carries a failed non-terminal placeholder: collapsed error text must stay suppressed.
        val waitingUse = LineItem(
            Item(
                id = "step-cross-wait",
                seq = 1,
                ts = now.toString(),
                role = "assistant",
                kind = "tool_use",
                toolName = "Bash",
                toolUseId = "toolu_cross",
                toolInput = buildJsonObject { put("command", JsonPrimitive("rm /tmp/child.txt")) },
            ),
        )
        val failedPlaceholder = LineItem(
            item = Item(
                id = "step-cross-placeholder",
                seq = 2,
                role = "assistant",
                kind = "notice",
                toolUseId = "toolu_cross",
                isError = true,
                text = "should not leak while waiting",
            ),
            task = TaskNote(kind = "bash", title = "Waiting", status = "waiting", toolUseId = "toolu_cross"),
        )
        val waitingCall = ToolCall(waitingUse, failedPlaceholder, emptyList())

        // Codex / local-rule denial with structured Item.outcome.status == "denied" and NO hub receipt prefix.
        val codexDeniedUse = LineItem(
            Item(
                id = "step-codex-denied",
                seq = 3,
                ts = now.plusSeconds(4).toString(),
                role = "assistant",
                kind = "tool_use",
                toolName = "Bash",
                toolUseId = "toolu_codex_denied",
                toolInput = buildJsonObject { put("command", JsonPrimitive("rm -rf /tmp/demo")) },
            ),
        )
        val codexDeniedResult = LineItem(
            Item(
                id = "step-codex-denied-r",
                seq = 4,
                role = "user",
                kind = "tool_result",
                toolUseId = "toolu_codex_denied",
                isError = true,
                outcome = ToolOutcome(status = "denied"),
                text = "Command declined by local policy",
            ),
        )
        val codexDeniedCall = ToolCall(codexDeniedUse, codexDeniedResult, emptyList())

        val steps = listOf(WorkItem.Tool(waitingCall), WorkItem.Tool(codexDeniedCall))
        val work = ChatLine.Work("w-child", steps, live = false, start = now, end = now.plusSeconds(10), open = true)
        val lines = listOf(work) + steps.mapIndexed { idx, step -> ChatLine.Step(work.id, step, first = idx == 0) }

        // Cross-home card (homeKey = mac/main != childKey): chatPageCards drops it, taps.shown(allRequests) keeps it.
        val crossHomeCard = Interaction(
            id = "ix_cross_home",
            machineId = "mac",
            sessionId = "child-agent",
            foldedUnder = "main",
            kind = "permission",
            toolName = "Bash",
            toolUseId = "toolu_cross",
            toolInput = buildJsonObject { put("command", JsonPrimitive("rm /tmp/child.txt")) },
        )
        assertEquals(emptyList<Interaction>(), chatPageCards(listOf(crossHomeCard), childKey, emptySet(), sideFold = false, sidePage = false))
        val awaitingIds = awaitingApprovalStepIds(ChatTaps().shown(listOf(crossHomeCard)), lines, childKey)
        assertEquals(setOf("step-cross-wait"), awaitingIds)

        var summaryPaused = ""
        rule.setContent {
            val res = LocalContext.current.resources
            summaryPaused = remember(work, awaitingIds) {
                workSummary(res, work, recordedDuration = 10, awaitingSteps = awaitingIds)
            }
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                val context = LocalContext.current
                val loader = remember { ImageLoader.Builder(context).build() }
                DisposableEffect(loader) { onDispose { loader.shutdown() } }
                CompositionLocalProvider(LocalChatAwaitingApprovalSteps provides awaitingIds) {
                    Column(
                        Modifier.width(360.dp).background(PersonaTheme.palette.background).padding(Tokens.Space.m),
                        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    ) {
                        lines.forEachIndexed { idx, line ->
                            ChatLineContent(
                                line = line,
                                session = childKey,
                                loader = loader,
                                recordedDuration = 10,
                                onToggle = {},
                                onFold = {},
                                folding = emptySet(),
                                foldErrors = emptyMap(),
                                onFullText = {},
                                workRunning = true,
                                lastWorkStep = idx == lines.lastIndex,
                            )
                        }
                    }
                }
            }
        }
        rule.waitForIdle()
        // Cross-home awaiting step shows Waiting for approval and suppresses collapsed failed preview text.
        rule.onNodeWithTag("work-step-step-cross-wait")
            .assertIsDisplayed()
            .assert(SemanticsMatcher.expectValue(SemanticsProperties.StateDescription, "Waiting for approval"))
        rule.onAllNodesWithText("should not leak while waiting").assertCountEquals(0)
        // Structured outcome="denied" renders Declined (not Failed) even without any hub receipt prefix.
        rule.onNodeWithTag("work-step-step-codex-denied")
            .assertIsDisplayed()
            .assert(SemanticsMatcher.expectValue(SemanticsProperties.StateDescription, "Declined"))
        assertEquals(1, rule.onAllNodesWithContentDescription("Declined").fetchSemanticsNodes().size)
        assertEquals(0, rule.onAllNodesWithContentDescription("Failed").fetchSemanticsNodes().size)
        assertTrue("Summary must count waiting: $summaryPaused", summaryPaused.contains("1 waiting for approval"))
        assertTrue("Summary must count declined: $summaryPaused", summaryPaused.contains("1 declined"))
        assertFalse("Summary must not count outcome-denied as generic failed: $summaryPaused", summaryPaused.contains("failed"))
    }
}
