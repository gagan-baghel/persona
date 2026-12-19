package persona.feature.agents.taskskernel

import android.graphics.Bitmap
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.platform.UriHandler
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.hasScrollToIndexAction
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.isDialog
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.onRoot
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollToNode
import androidx.compose.ui.test.performTextInput
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.io.File
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.DecisionReview
import persona.core.contracts.Todo
import persona.core.contracts.TodoAsk
import persona.core.contracts.TodoDecision
import persona.core.contracts.api.ConditionalTaskRead
import persona.core.contracts.api.CoreTaskAccept
import persona.core.contracts.api.CoreTaskAcceptance
import persona.core.contracts.api.CoreTaskBlocker
import persona.core.contracts.api.CoreTaskContent
import persona.core.contracts.api.CoreTaskCreate
import persona.core.contracts.api.CoreTaskDecisionInput
import persona.core.contracts.api.CoreTaskDecisionWrite
import persona.core.contracts.api.CoreTaskDetail
import persona.core.contracts.api.CoreTaskDetailRow
import persona.core.contracts.api.CoreTaskDoneCheck
import persona.core.contracts.api.CoreTaskGate
import persona.core.contracts.api.CoreTaskLink
import persona.core.contracts.api.CoreTaskLinkInput
import persona.core.contracts.api.CoreTaskLinkRole
import persona.core.contracts.api.CoreTaskPatch
import persona.core.contracts.api.CoreTaskQuery
import persona.core.contracts.api.CoreTaskRetry
import persona.core.contracts.api.CoreTaskTimeline
import persona.core.contracts.api.CoreTaskValidators
import persona.core.contracts.api.CoreTaskWrite
import persona.core.contracts.api.CoreTaskWritten
import persona.core.contracts.api.CoreTasksApi
import persona.core.contracts.api.HubCodedFailure
import persona.core.contracts.api.TaskAddress
import persona.core.contracts.api.TaskRevision
import persona.core.contracts.generated.CoreTaskPhase
import persona.core.contracts.generated.TaskID
import persona.core.contracts.generated.TaskList
import persona.core.contracts.generated.TaskListCounts
import persona.core.contracts.generated.TaskManagerID
import persona.core.contracts.generated.TaskPageCursor
import persona.core.contracts.generated.TaskSummary
import persona.core.contracts.generated.TaskTitle
import persona.core.contracts.generated.TodoAskAnswer
import persona.core.contracts.generated.TodoAskAnswerOutcome
import persona.core.contracts.generated.TodoAskAnswered
import persona.core.contracts.generated.TodoAskOutcome
import persona.core.contracts.generated.TodoBlockerID
import persona.core.contracts.generated.TodoDecisionOption
import persona.core.designsystem.AppFeedback
import persona.core.designsystem.AppStyle
import persona.core.designsystem.FeedbackAction
import persona.core.designsystem.FeedbackStyle
import persona.core.designsystem.LocalAppFeedback
import persona.core.designsystem.PersonaTheme

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h900dp-xhdpi")
class CoreTaskDetailWritesUiTest {
    @get:Rule
    val rule = createComposeRule()

    private val managerId = TaskManagerID("assistant")
    private val taskId = TaskID("task-b26b")
    private val address = TaskAddress(managerId, taskId)
    private val askedAt = "2026-12-13T09:00:00Z"
    private val reviewAt = "2026-12-13T09:05:00Z"

    private fun textField(tag: String) = rule.onNode(hasSetTextAction() and hasAnyAncestor(hasTestTag(tag)))

    private fun baseDetail(
        ask: TodoAsk? = TodoAsk(
            outcome = "decide",
            askedAt = askedAt,
            headline = "How should Android handle superseded decisions?",
            detail = "Choose between an immutable revision ledger or replacing rows in place.",
            recommend = "Use revision ledger",
            options = listOf(
                TodoDecisionOption(label = "Use revision ledger"),
                TodoDecisionOption(label = "Wait for design review"),
            ),
        ),
        decisionReview: DecisionReview? = DecisionReview(reviewAt = reviewAt),
        decisions: List<TodoDecision> = listOf(
            TodoDecision(
                id = "dec-old",
                todoId = taskId.raw,
                question = "Where should write sheets live?",
                choice = "Inline inside CoreTaskDetailScreen",
                reason = "Initial draft",
                source = "manual",
                supersededBy = "dec-cur",
                createdAt = "2026-12-12T10:00:00Z",
            ),
            TodoDecision(
                id = "dec-cur",
                todoId = taskId.raw,
                question = "Where should write sheets live?",
                choice = "Dedicated CoreTaskDetailWrites helper file",
                reason = "Stay well under Compose budget caps",
                source = "manual",
                supersedesId = "dec-old",
                createdAt = "2026-12-13T08:30:00Z",
            ),
        ),
        links: List<CoreTaskLink> = listOf(
            CoreTaskLink(
                id = "link-pr",
                kind = "github_pr",
                role = "delivery",
                label = "PR #31403 read-only detail sections",
                url = "https://github.com/nwverse/persona/pull/31403",
                externalRef = "nwverse/persona#31403",
                deliveryState = "merged",
            ),
            CoreTaskLink(
                id = "link-managed",
                kind = "inbox_item",
                role = "context",
                label = "Inbox follow-up note",
                externalRef = "inbox:item-42",
            ),
        ),
    ): CoreTaskDetail = CoreTaskDetail(
        task = CoreTaskDetailRow(
            summary = TaskSummary(
                id = taskId,
                manager = managerId,
                title = TaskTitle("Add Core Task detail write interactions"),
                phase = CoreTaskPhase.NeedsYou,
                updatedAt = "2026-12-13T09:10:00Z",
            ),
            content = CoreTaskContent(
                notes = "Keep all forms accessible at 360dp width in Light and Dark themes.",
                createdAt = "2026-12-12T08:00:00Z",
                quiet = false,
                stage = "review",
                stageKind = "code",
                ask = ask,
                decisionReview = decisionReview,
            ),
        ),
        criteria = emptyList(),
        rounds = emptyList(),
        decisions = decisions,
        links = links,
    )

    private fun sampleTimeline(): CoreTaskTimeline = CoreTaskTimeline(
        id = taskId,
        manager = managerId,
        events = listOf(CoreTaskTimeline.Event(CoreTaskTimeline.Kind.Created, "2026-12-12T08:00:00Z")),
    )

    @Test
    fun askFreeTextReplySendsAnswerClearsOnSuccessAndPreservesDraftOnFailure() {
        val api = FakeWriteCoreTasksApi(baseDetail(), sampleTimeline())
        val feedback = RecordingFeedback()
        val controller = CoreTasksController(managerId, api, canWrite = true)

        api.nextAnswerAskError = IllegalStateException("Temporary hub timeout")
        rule.setContent {
            CompositionLocalProvider(LocalAppFeedback provides feedback) {
                PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                    CoreTaskDetailScreen(
                        address = address,
                        controller = controller,
                        canWrite = true,
                        onBack = {},
                        onOpenTask = {},
                        onOpenSession = {},
                        modifier = Modifier.fillMaxSize(),
                    )
                }
            }
        }
        rule.waitForIdle()

        val list = rule.onNode(hasScrollToIndexAction())
        list.performScrollToNode(hasTestTag("core-detail-ask-reply-send"))
        rule.onNodeWithTag("core-detail-ask-reply-send").assertIsNotEnabled()
        textField("core-detail-ask-reply-input").performTextInput("Keep the revision ledger")
        rule.waitForIdle()
        rule.onNodeWithTag("core-detail-ask-reply-send").assertIsEnabled().performClick()
        rule.waitForIdle()

        // Failure surfaces error banner and preserves draft text for retry.
        assertEquals(1, api.answerAskCalls.size)
        assertEquals("todo:decision@$askedAt", api.answerAskCalls.single().first)
        assertEquals("Keep the revision ledger", api.answerAskCalls.single().second.text)
        list.performScrollToNode(hasTestTag("core-detail-action-error"))
        rule.onNodeWithText("Temporary hub timeout").assertIsDisplayed()
        list.performScrollToNode(hasTestTag("core-detail-ask-reply-input"))
        rule.onNodeWithText("Keep the revision ledger").assertIsDisplayed()

        // Retry succeeds, refreshes detail (ask cleared), and records toast.
        api.nextAnswerAskError = null
        api.nextAnswerAskReply = TodoAskAnswered(
            ask = "todo:decision@$askedAt",
            outcome = TodoAskOutcome.ANSWERED,
            delivered = "pending",
        )
        list.performScrollToNode(hasTestTag("core-detail-ask-reply-send"))
        rule.onNodeWithTag("core-detail-ask-reply-send").performClick()
        rule.waitForIdle()

        assertEquals(2, api.answerAskCalls.size)
        assertTrue(feedback.notices.any { it.contains("delivering to Agent") })
        rule.onAllNodesWithTag("core-detail-ask-card").assertCountEquals(0)
    }

    @Test
    fun askDeclineAndUndoUseUnifiedAskRoute() {
        val api = FakeWriteCoreTasksApi(baseDetail(), sampleTimeline())
        val feedback = RecordingFeedback()
        val controller = CoreTasksController(managerId, api, canWrite = true)

        rule.setContent {
            CompositionLocalProvider(LocalAppFeedback provides feedback) {
                PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                    CoreTaskDetailScreen(
                        address = address,
                        controller = controller,
                        canWrite = true,
                        onBack = {},
                        onOpenTask = {},
                        onOpenSession = {},
                        modifier = Modifier.fillMaxSize(),
                    )
                }
            }
        }
        rule.waitForIdle()

        val list = rule.onNode(hasScrollToIndexAction())
        list.performScrollToNode(hasTestTag("core-detail-ask-decline"))
        rule.onNodeWithTag("core-detail-ask-decline").performClick()
        rule.waitForIdle()

        assertEquals(1, api.answerAskCalls.size)
        assertEquals(TodoAskAnswerOutcome.DECLINE, api.answerAskCalls.single().second.outcome)
        assertNotNull(feedback.lastAction)
        rule.onNodeWithTag("core-detail-ask-dismissed-card").assertIsDisplayed()

        // Trigger Toast Undo -> calls answerAsk with outcome="undo" and receipt.
        rule.runOnIdle { feedback.lastAction!!.run() }
        rule.waitForIdle()

        assertEquals(2, api.answerAskCalls.size)
        assertEquals(TodoAskAnswerOutcome.UNDO, api.answerAskCalls.last().second.outcome)
        assertEquals("dismiss_ask_1", api.answerAskCalls.last().second.receipt)
        rule.onNodeWithTag("core-detail-ask-card").assertIsDisplayed()
    }

    @Test
    fun decideLaterDismissShowsUndoAndHandlesOlderHubGracefully() {
        val api = FakeWriteCoreTasksApi(baseDetail(), sampleTimeline())
        val feedback = RecordingFeedback()
        val controller = CoreTasksController(managerId, api, canWrite = true)

        // Older hub returning 501 shows graceful localized message without flipping card state.
        api.nextDismissError = object : Exception("HTTP 501"), HubCodedFailure {
            override val status: Int = 501
            override val code: String? = null
            override val delivered: String? = null
        }

        rule.setContent {
            CompositionLocalProvider(LocalAppFeedback provides feedback) {
                PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                    CoreTaskDetailScreen(
                        address = address,
                        controller = controller,
                        canWrite = true,
                        onBack = {},
                        onOpenTask = {},
                        onOpenSession = {},
                        modifier = Modifier.fillMaxSize(),
                    )
                }
            }
        }
        rule.waitForIdle()

        val list = rule.onNode(hasScrollToIndexAction())
        list.performScrollToNode(hasTestTag("core-detail-ask-dismiss"))
        rule.onNodeWithTag("core-detail-ask-dismiss").performClick()
        rule.waitForIdle()

        assertEquals(1, api.dismissCalls.size)
        list.performScrollToNode(hasTestTag("core-detail-action-error"))
        rule.onNodeWithText("This Persona server version doesn't support dismissing decisions yet.").assertIsDisplayed()

        // When supported, dismiss flips card to dismissed state and inline Undo restores it.
        api.nextDismissError = null
        list.performScrollToNode(hasTestTag("core-detail-ask-dismiss"))
        rule.onNodeWithTag("core-detail-ask-dismiss").performClick()
        rule.waitForIdle()

        assertEquals(2, api.dismissCalls.size)
        assertEquals(reviewAt, api.dismissCalls.last())
        assertNotNull(feedback.lastAction)
        list.performScrollToNode(hasTestTag("core-detail-ask-undo-dismiss"))
        rule.onNodeWithTag("core-detail-ask-undo-dismiss").assertIsDisplayed().performClick()
        rule.waitForIdle()

        assertEquals(1, api.undoDismissCalls.size)
        assertEquals(reviewAt to "dismiss_rev_1", api.undoDismissCalls.single())
        rule.onNodeWithTag("core-detail-ask-card").assertIsDisplayed()
    }

    @Test
    fun decisionsAddReviseAndUndoRevisionWorkEndToEnd() {
        val api = FakeWriteCoreTasksApi(baseDetail(ask = null, decisionReview = null), sampleTimeline())
        val feedback = RecordingFeedback()
        val controller = CoreTasksController(managerId, api, canWrite = true)

        rule.setContent {
            CompositionLocalProvider(LocalAppFeedback provides feedback) {
                PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                    CoreTaskDetailScreen(
                        address = address,
                        controller = controller,
                        canWrite = true,
                        onBack = {},
                        onOpenTask = {},
                        onOpenSession = {},
                        modifier = Modifier.fillMaxSize(),
                    )
                }
            }
        }
        rule.waitForIdle()

        val list = rule.onNode(hasScrollToIndexAction())
        // 1. Add a new decision via sheet
        list.performScrollToNode(hasTestTag("core-detail-decision-add"))
        rule.onNodeWithTag("core-detail-decision-add").performClick()
        rule.waitForIdle()

        textField("core-decision-question-input").performTextInput("Use imePadding on sheets?")
        textField("core-decision-choice-input").performTextInput("Yes, on every form sheet")
        textField("core-decision-reason-input").performTextInput("Keeps buttons above keyboard")
        rule.onNodeWithTag("core-decision-save").performClick()
        rule.waitForIdle()

        assertEquals(1, api.recordDecisionCalls.size)
        assertEquals("Use imePadding on sheets?", api.recordDecisionCalls.single().question)
        assertEquals("Yes, on every form sheet", api.recordDecisionCalls.single().choice)
        assertNull(api.recordDecisionCalls.single().supersedesId)

        // 2. Revise an existing active decision
        list.performScrollToNode(hasTestTag("core-detail-decision-revise-dec-cur"))
        rule.onNodeWithTag("core-detail-decision-revise-dec-cur").performClick()
        rule.waitForIdle()

        rule.onNodeWithTag("core-decision-supersedes-note").assertIsDisplayed()
        textField("core-decision-choice-input").performTextInput("Split into CoreTaskDetailWrites.kt")
        rule.onNodeWithTag("core-decision-save").performClick()
        rule.waitForIdle()

        assertEquals(2, api.recordDecisionCalls.size)
        assertEquals("dec-cur", api.recordDecisionCalls.last().supersedesId)

        // 3. Undo revision link with confirmation dialog (PATCH supersedes_id = "")
        list.performScrollToNode(hasTestTag("core-detail-decision-unlink-dec-new-2"))
        rule.onNodeWithTag("core-detail-decision-unlink-dec-new-2").performClick()
        rule.waitForIdle()

        rule.onNodeWithText("Undo this revision link?").assertIsDisplayed()
        rule.onNode(hasText("Undo revision") and hasAnyAncestor(isDialog())).performClick()
        rule.waitForIdle()

        assertEquals(1, api.editDecisionCalls.size)
        assertEquals("dec-new-2" to "", api.editDecisionCalls.single())
    }

    @Test
    fun linksSectionValidatesUrlAddsRemovesAndProtectsManagedLinks() {
        val api = FakeWriteCoreTasksApi(baseDetail(ask = null, decisionReview = null), sampleTimeline())
        val feedback = RecordingFeedback()
        val openedUrls = mutableListOf<String>()
        val uriHandler = object : UriHandler {
            override fun openUri(uri: String) {
                openedUrls += uri
            }
        }
        val controller = CoreTasksController(managerId, api, canWrite = true)

        rule.setContent {
            CompositionLocalProvider(LocalAppFeedback provides feedback, LocalUriHandler provides uriHandler) {
                PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                    CoreTaskDetailScreen(
                        address = address,
                        controller = controller,
                        canWrite = true,
                        onBack = {},
                        onOpenTask = {},
                        onOpenSession = {},
                        modifier = Modifier.fillMaxSize(),
                    )
                }
            }
        }
        rule.waitForIdle()

        val list = rule.onNode(hasScrollToIndexAction())
        // Managed link has no remove button; regular link opens safely and has remove button.
        list.performScrollToNode(hasTestTag("core-detail-link-row-0"))
        rule.onNodeWithTag("core-detail-link-remove-link-pr").assertIsDisplayed()
        rule.onAllNodesWithTag("core-detail-link-remove-link-managed").assertCountEquals(0)
        rule.onNodeWithTag("core-detail-link-row-0").performClick()
        assertEquals(listOf("https://github.com/nwverse/persona/pull/31403"), openedUrls)

        // Open Add link sheet, test invalid URL feedback, then valid GitHub PR URL auto-detection.
        list.performScrollToNode(hasTestTag("core-detail-link-add"))
        rule.onNodeWithTag("core-detail-link-add").performClick()
        rule.waitForIdle()

        textField("core-link-url-input").performTextInput("javascript:alert(1)")
        rule.waitForIdle()
        rule.onNodeWithTag("core-link-invalid-status").assertIsDisplayed()
        rule.onNodeWithTag("core-link-save").assertIsNotEnabled()

        // Close and reopen fresh sheet to test valid URL cleanly
        rule.onNodeWithText("Cancel").performClick()
        rule.onNodeWithText("Discard").performClick()
        rule.waitForIdle()

        list.performScrollToNode(hasTestTag("core-detail-link-add"))
        rule.onNodeWithTag("core-detail-link-add").performClick()
        rule.waitForIdle()

        textField("core-link-url-input").performTextInput("https://github.com/nwverse/persona/pull/31426")
        textField("core-link-label-input").performTextInput("PR-B detail writes")
        rule.waitForIdle()
        rule.onNodeWithTag("core-link-detected-status").assertIsDisplayed()
        rule.onNodeWithTag("core-link-save").assertIsEnabled().performClick()
        rule.waitForIdle()

        assertEquals(1, api.addLinkCalls.size)
        val added = api.addLinkCalls.single()
        assertEquals("github_pr", added.kind)
        assertEquals("nwverse/persona#31426", added.externalRef)
        assertEquals(CoreTaskLinkRole.Delivery, added.role)
        assertEquals("PR-B detail writes", added.label)

        // Remove link with confirmation dialog
        list.performScrollToNode(hasTestTag("core-detail-link-remove-link-pr"))
        rule.onNodeWithTag("core-detail-link-remove-link-pr").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Remove this link?").assertIsDisplayed()
        rule.onNode(hasText("Remove") and hasAnyAncestor(isDialog())).performClick()
        rule.waitForIdle()

        assertEquals(listOf("link-pr"), api.removeLinkCalls)
    }

    @Test
    fun readOnlyControllerRejectsAllNewWriteOperations() = runTest {
        val api = FakeWriteCoreTasksApi(baseDetail(), sampleTimeline())
        val controller = CoreTasksController(managerId, api, canWrite = false)

        assertTrue(controller.answerAsk(address, "todo:decision@$askedAt", TodoAskAnswer(text = "hi")).isFailure)
        assertTrue(controller.recordDecision(address, CoreTaskDecisionInput("q", "c")).isFailure)
        assertTrue(controller.editDecisionSupersedes(address, "dec-cur", "").isFailure)
        assertTrue(controller.addLink(address, CoreTaskLinkInput("web", "https://example.com")).isFailure)
        assertTrue(controller.removeLink(address, "link-pr").isFailure)
        assertTrue(controller.dismissDecision(address, reviewAt).isFailure)
        assertTrue(controller.undoDismissDecision(address, reviewAt, "dismiss_1").isFailure)
        assertTrue(api.answerAskCalls.isEmpty())
        assertTrue(api.recordDecisionCalls.isEmpty())
        assertTrue(api.editDecisionCalls.isEmpty())
        assertTrue(api.addLinkCalls.isEmpty())
        assertTrue(api.removeLinkCalls.isEmpty())
        assertTrue(api.dismissCalls.isEmpty())
        assertTrue(api.undoDismissCalls.isEmpty())
    }

    @Test
    fun nonDecideAcceptanceAskHidesDeclineDismissAndFreeTextReply() {
        val acceptanceAsk = TodoAsk(
            outcome = "deployed",
            askedAt = askedAt,
            headline = "Confirm the release is live",
            detail = "Verify the rollout and accept when ready.",
        )
        val api = FakeWriteCoreTasksApi(
            baseDetail(
                ask = acceptanceAsk,
                decisionReview = DecisionReview(reviewAt = reviewAt, dismissalId = "stale_dismiss"),
            ),
            sampleTimeline(),
        )
        val controller = CoreTasksController(managerId, api, canWrite = true)

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                CoreTaskDetailScreen(
                    address = address,
                    controller = controller,
                    canWrite = true,
                    onBack = {},
                    onOpenTask = {},
                    onOpenSession = {},
                    modifier = Modifier.fillMaxSize(),
                )
            }
        }
        rule.waitForIdle()

        val list = rule.onNode(hasScrollToIndexAction())
        list.performScrollToNode(hasTestTag("core-detail-ask-card"))
        rule.onNodeWithTag("core-detail-ask-card").assertIsDisplayed()
        rule.onNodeWithTag("core-detail-accept").assertIsDisplayed()
        rule.onAllNodesWithTag("core-detail-ask-dismissed-card").assertCountEquals(0)
        rule.onAllNodesWithTag("core-detail-ask-decline").assertCountEquals(0)
        rule.onAllNodesWithTag("core-detail-ask-dismiss").assertCountEquals(0)
        rule.onAllNodesWithTag("core-detail-ask-reply-input").assertCountEquals(0)
        rule.onAllNodesWithTag("core-detail-ask-reply-send").assertCountEquals(0)
    }

    @Test
    fun dismissedCardClearsWhenServerReloadUndoesDismissalOrClearsAsk() {
        val api = FakeWriteCoreTasksApi(baseDetail(), sampleTimeline())
        val feedback = RecordingFeedback()
        val controller = CoreTasksController(managerId, api, canWrite = true)

        rule.setContent {
            CompositionLocalProvider(LocalAppFeedback provides feedback) {
                PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                    CoreTaskDetailScreen(
                        address = address,
                        controller = controller,
                        canWrite = true,
                        onBack = {},
                        onOpenTask = {},
                        onOpenSession = {},
                        modifier = Modifier.fillMaxSize(),
                    )
                }
            }
        }
        rule.waitForIdle()

        val list = rule.onNode(hasScrollToIndexAction())
        list.performScrollToNode(hasTestTag("core-detail-ask-dismiss"))
        rule.onNodeWithTag("core-detail-ask-dismiss").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("core-detail-ask-dismissed-card").assertIsDisplayed()

        // 1. Server refresh reports dismissal was cleared (decisionReview.dismissalId == null) -> card restores ask.
        api.currentDetail = api.currentDetail.copy(
            task = api.currentDetail.task.copy(
                content = api.currentDetail.task.content.copy(
                    decisionReview = DecisionReview(reviewAt = reviewAt, dismissalId = null),
                ),
            ),
        )
        runBlocking { controller.openDetail(address.id) }
        rule.waitForIdle()

        rule.onAllNodesWithTag("core-detail-ask-dismissed-card").assertCountEquals(0)
        list.performScrollToNode(hasTestTag("core-detail-ask-card"))
        rule.onNodeWithTag("core-detail-ask-card").assertIsDisplayed()

        // 2. Dismiss again, then server refresh clears the ask (task progressed/completed) -> dismissed card disappears.
        list.performScrollToNode(hasTestTag("core-detail-ask-dismiss"))
        rule.onNodeWithTag("core-detail-ask-dismiss").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("core-detail-ask-dismissed-card").assertIsDisplayed()

        api.currentDetail = api.currentDetail.copy(
            task = api.currentDetail.task.copy(
                content = api.currentDetail.task.content.copy(
                    ask = null,
                    decisionReview = null,
                ),
            ),
        )
        runBlocking { controller.openDetail(address.id) }
        rule.waitForIdle()

        rule.onAllNodesWithTag("core-detail-ask-dismissed-card").assertCountEquals(0)
        rule.onAllNodesWithTag("core-detail-ask-card").assertCountEquals(0)
    }

    @Test
    fun capture360dpLightAndDarkWriteScreenshotsWhenRequested() {
        val shotsDirPath = (System.getProperty("persona.shots") ?: System.getenv("PERSONA_SHOTS"))
            ?.takeIf(String::isNotBlank) ?: return
        val shotsDir = File(shotsDirPath).also { it.mkdirs() }

        var dark by mutableStateOf(false)
        val api = FakeWriteCoreTasksApi(baseDetail(), sampleTimeline())
        val controller = CoreTasksController(managerId, api, canWrite = true)

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = dark, reduceMotion = true) {
                CoreTaskDetailScreen(
                    address = address,
                    controller = controller,
                    canWrite = true,
                    onBack = {},
                    onOpenTask = {},
                    onOpenSession = {},
                    modifier = Modifier.fillMaxSize(),
                )
            }
        }
        rule.waitForIdle()

        fun saveRoot(name: String) {
            rule.waitForIdle()
            val bmp = rule.onRoot().captureToImage().asAndroidBitmap()
            File(shotsDir, "$name.png").outputStream().use {
                assertTrue(bmp.compress(Bitmap.CompressFormat.PNG, 100, it))
            }
        }

        fun saveDialog(name: String) {
            rule.waitForIdle()
            val bmp = rule.onNode(isDialog()).captureToImage().asAndroidBitmap()
            File(shotsDir, "$name.png").outputStream().use {
                assertTrue(bmp.compress(Bitmap.CompressFormat.PNG, 100, it))
            }
        }

        val list = rule.onNode(hasScrollToIndexAction())
        // Pre-fill ask reply text so both light and dark show the filled reply field clearly.
        list.performScrollToNode(hasTestTag("core-detail-ask-reply-input"))
        textField("core-detail-ask-reply-input").performTextInput("Proceed with immutable revision ledger")

        for (isDark in listOf(false, true)) {
            val suffix = if (isDark) "dark" else "light"
            rule.runOnIdle { dark = isDark }
            rule.waitForIdle()

            // 1. Ask card with options, quick responses, Decline, Decide later, and free-text reply
            list.performScrollToNode(hasTestTag("core-detail-toggle-done"))
            list.performScrollToNode(hasTestTag("core-detail-ask-reply-send"))
            saveRoot("01-ask-reply-form-$suffix")

            // 2. Decisions (with Add/Revise/Undo revision) + Links (with Add link & Remove)
            list.performScrollToNode(hasTestTag("core-detail-link-row-1"))
            saveRoot("02-decisions-and-links-$suffix")

            // 3. Revise Decision sheet open
            list.performScrollToNode(hasTestTag("core-detail-decision-revise-dec-cur"))
            rule.onNodeWithTag("core-detail-decision-revise-dec-cur").performClick()
            rule.waitForIdle()
            saveDialog("03-decision-revise-sheet-$suffix")
            rule.onNodeWithText("Cancel").performClick()
            rule.waitForIdle()

            // 4. Add Link sheet open with auto-detected GitHub PR
            list.performScrollToNode(hasTestTag("core-detail-link-add"))
            rule.onNodeWithTag("core-detail-link-add").performClick()
            rule.waitForIdle()
            textField("core-link-url-input").performTextInput("https://github.com/nwverse/persona/pull/31426")
            rule.waitForIdle()
            saveDialog("04-link-add-sheet-$suffix")
            rule.onNodeWithText("Cancel").performClick()
            rule.onNodeWithText("Discard").performClick()
            rule.waitForIdle()
        }

        // 5. Dismissed state card (Light + Dark)
        list.performScrollToNode(hasTestTag("core-detail-ask-dismiss"))
        rule.onNodeWithTag("core-detail-ask-dismiss").performClick()
        rule.waitForIdle()
        for (isDark in listOf(false, true)) {
            val suffix = if (isDark) "dark" else "light"
            rule.runOnIdle { dark = isDark }
            rule.waitForIdle()
            list.performScrollToNode(hasTestTag("core-detail-ask-dismissed-card"))
            saveRoot("05-ask-dismissed-undo-$suffix")
        }
    }

    private class RecordingFeedback : AppFeedback {
        val notices = mutableListOf<String>()
        var lastAction: FeedbackAction? = null

        override fun failure(error: Throwable, operation: Boolean): Boolean = true
        override fun notice(message: String): Boolean {
            notices += message
            return true
        }

        override fun notice(message: String, style: FeedbackStyle): Boolean = notice(message)

        override fun notice(message: String, action: FeedbackAction): Boolean {
            notices += message
            lastAction = action
            return true
        }

        override fun notice(message: String, action: FeedbackAction, style: FeedbackStyle): Boolean =
            notice(message, action)
    }

    private class FakeWriteCoreTasksApi(
        initialDetail: CoreTaskDetail,
        private val timeline: CoreTaskTimeline,
    ) : CoreTasksApi {
        var currentDetail: CoreTaskDetail = initialDetail
        val answerAskCalls = mutableListOf<Pair<String, TodoAskAnswer>>()
        val recordDecisionCalls = mutableListOf<CoreTaskDecisionInput>()
        val editDecisionCalls = mutableListOf<Pair<String, String>>()
        val addLinkCalls = mutableListOf<CoreTaskLinkInput>()
        val removeLinkCalls = mutableListOf<String>()
        val dismissCalls = mutableListOf<String>()
        val undoDismissCalls = mutableListOf<Pair<String, String>>()

        var nextAnswerAskError: Exception? = null
        var nextAnswerAskReply: TodoAskAnswered? = null
        var nextDismissError: Exception? = null

        override suspend fun list(
            manager: TaskManagerID,
            query: CoreTaskQuery,
            cursor: TaskPageCursor?,
            ifNoneMatch: String?,
        ): ConditionalTaskRead<TaskList> = ConditionalTaskRead.Updated(
            TaskList(tasks = listOf(currentDetail.task.summary), counts = TaskListCounts(1, 0, 1)),
            CoreTaskValidators(etag = null, revision = null),
        )

        override suspend fun revision(
            manager: TaskManagerID,
            ifNoneMatch: TaskRevision?,
        ): ConditionalTaskRead<TaskRevision> = ConditionalTaskRead.Updated(
            TaskRevision("rev-1"),
            CoreTaskValidators(etag = null, revision = TaskRevision("rev-1")),
        )

        override suspend fun detail(address: TaskAddress): CoreTaskDetail = currentDetail
        override suspend fun timeline(address: TaskAddress): CoreTaskTimeline = timeline
        override suspend fun image(address: TaskAddress, imageId: String): ByteArray = error("unused")
        override suspend fun create(manager: TaskManagerID, input: CoreTaskCreate, operationId: String): CoreTaskWrite = error("unused")
        override suspend fun patch(address: TaskAddress, input: CoreTaskPatch): CoreTaskWrite = CoreTaskWrite(
            CoreTaskWritten(
                id = address.id,
                manager = address.manager,
                title = currentDetail.task.summary.title,
                notes = currentDetail.task.content.notes,
                createdAt = currentDetail.task.content.createdAt,
                updatedAt = currentDetail.task.summary.updatedAt,
                quiet = currentDetail.task.content.quiet,
            ),
        )

        override suspend fun delete(address: TaskAddress) = Unit
        override suspend fun setSeen(address: TaskAddress, seen: Boolean): CoreTaskWrite = patch(address, CoreTaskPatch())
        override suspend fun setQuiet(address: TaskAddress, quiet: Boolean): CoreTaskWrite = patch(address, CoreTaskPatch())
        override suspend fun accept(address: TaskAddress, input: CoreTaskAccept): CoreTaskAcceptance = CoreTaskAcceptance(ok = true)
        override suspend fun doneCheck(address: TaskAddress, apply: Boolean): CoreTaskDoneCheck =
            CoreTaskDoneCheck(CoreTaskDoneCheck.Verdict.Done, "ok", true, "", 1)

        override suspend fun retry(address: TaskAddress, input: CoreTaskRetry): Todo =
            Todo(id = address.id.raw, title = currentDetail.task.summary.title.raw)

        override suspend fun blockers(address: TaskAddress): List<CoreTaskGate> = emptyList()
        override suspend fun addBlocker(address: TaskAddress, blocker: CoreTaskBlocker): CoreTaskGate = error("unused")
        override suspend fun satisfyBlocker(address: TaskAddress, blockerId: TodoBlockerID) = Unit
        override suspend fun removeBlocker(address: TaskAddress, blockerId: TodoBlockerID) = Unit

        override suspend fun answerAsk(
            address: TaskAddress,
            askId: String,
            input: TodoAskAnswer,
            operationId: String,
        ): TodoAskAnswered {
            answerAskCalls += askId to input
            nextAnswerAskError?.let { throw it }
            return when (input.outcome) {
                TodoAskAnswerOutcome.DECLINE -> {
                    val review = DecisionReview(
                        reviewAt = currentDetail.task.content.decisionReview?.reviewAt ?: currentDetail.task.content.ask?.askedAt,
                        dismissalId = "dismiss_ask_${answerAskCalls.size}",
                    )
                    currentDetail = currentDetail.copy(
                        task = currentDetail.task.copy(content = currentDetail.task.content.copy(decisionReview = review)),
                    )
                    TodoAskAnswered(ask = askId, outcome = TodoAskOutcome.DECLINED, receipt = review.dismissalId)
                }
                TodoAskAnswerOutcome.UNDO -> {
                    val review = DecisionReview(reviewAt = currentDetail.task.content.decisionReview?.reviewAt)
                    currentDetail = currentDetail.copy(
                        task = currentDetail.task.copy(content = currentDetail.task.content.copy(decisionReview = review)),
                    )
                    TodoAskAnswered(ask = askId, outcome = TodoAskOutcome.UNDONE)
                }
                else -> {
                    currentDetail = currentDetail.copy(
                        task = currentDetail.task.copy(content = currentDetail.task.content.copy(ask = null)),
                    )
                    nextAnswerAskReply ?: TodoAskAnswered(ask = askId, outcome = TodoAskOutcome.ANSWERED)
                }
            }
        }

        override suspend fun recordDecision(
            address: TaskAddress,
            input: CoreTaskDecisionInput,
        ): CoreTaskDecisionWrite {
            recordDecisionCalls += input
            val id = "dec-new-${recordDecisionCalls.size}"
            val created = TodoDecision(
                id = id,
                todoId = address.id.raw,
                question = input.question,
                choice = input.choice,
                reason = input.reason.orEmpty(),
                source = input.source ?: "manual",
                supersedesId = input.supersedesId.orEmpty(),
                createdAt = "2026-12-13T09:20:00Z",
            )
            val updatedList = currentDetail.decisions.map { existing ->
                if (existing.id == input.supersedesId) existing.copy(supersededBy = id) else existing
            } + created
            currentDetail = currentDetail.copy(decisions = updatedList)
            return CoreTaskDecisionWrite(decision = created, inserted = true)
        }

        override suspend fun editDecisionSupersedes(
            address: TaskAddress,
            decisionId: String,
            supersedesId: String,
        ): TodoDecision {
            editDecisionCalls += decisionId to supersedesId
            val target = currentDetail.decisions.first { it.id == decisionId }
            val updated = target.copy(supersedesId = supersedesId)
            val updatedList = currentDetail.decisions.map { row ->
                when {
                    row.id == decisionId -> updated
                    supersedesId.isEmpty() && row.supersededBy == decisionId -> row.copy(supersededBy = "")
                    else -> row
                }
            }
            currentDetail = currentDetail.copy(decisions = updatedList)
            return updated
        }

        override suspend fun addLink(address: TaskAddress, input: CoreTaskLinkInput): CoreTaskLink {
            addLinkCalls += input
            val created = CoreTaskLink(
                id = "link-new-${addLinkCalls.size}",
                kind = input.kind,
                role = input.role.wire,
                label = input.label,
                url = input.url,
                externalRef = input.externalRef,
            )
            currentDetail = currentDetail.copy(links = currentDetail.links + created)
            return created
        }

        override suspend fun removeLink(address: TaskAddress, linkId: String) {
            removeLinkCalls += linkId
            currentDetail = currentDetail.copy(links = currentDetail.links.filterNot { it.id == linkId })
        }

        override suspend fun dismissDecision(address: TaskAddress, reviewAt: String): DecisionReview {
            dismissCalls += reviewAt
            nextDismissError?.let { throw it }
            val review = DecisionReview(reviewAt = reviewAt, dismissalId = "dismiss_rev_1")
            currentDetail = currentDetail.copy(
                task = currentDetail.task.copy(content = currentDetail.task.content.copy(decisionReview = review)),
            )
            return review
        }

        override suspend fun undoDismissDecision(
            address: TaskAddress,
            reviewAt: String,
            dismissalId: String,
        ): DecisionReview {
            undoDismissCalls += reviewAt to dismissalId
            val review = DecisionReview(reviewAt = reviewAt, dismissalId = null)
            currentDetail = currentDetail.copy(
                task = currentDetail.task.copy(content = currentDetail.task.content.copy(decisionReview = review)),
            )
            return review
        }
    }
}
