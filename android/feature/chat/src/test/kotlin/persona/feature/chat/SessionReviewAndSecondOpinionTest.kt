package persona.feature.chat

import android.content.Context
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.dp
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.AutoReview
import persona.core.contracts.AutoReviewOutcome
import persona.core.contracts.Interaction
import persona.core.contracts.PlanTask
import persona.core.contracts.Question
import persona.core.contracts.QuestionOption
import persona.core.contracts.Resolution
import persona.core.contracts.ReviewKind
import persona.core.contracts.SECOND_OPINION_FEATURE
import persona.core.contracts.SecondOpinionDraftTask
import persona.core.contracts.SecondOpinionFinding
import persona.core.contracts.SecondOpinionFindingSeverity
import persona.core.contracts.SecondOpinionHash
import persona.core.contracts.SecondOpinionKind
import persona.core.contracts.SecondOpinionOutcome
import persona.core.contracts.SecondOpinionQuota
import persona.core.contracts.SecondOpinionRequest
import persona.core.contracts.SecondOpinionResponse
import persona.core.contracts.SecondOpinionStatus
import persona.core.contracts.SessionKey
import persona.core.contracts.SessionReviewOption
import persona.core.contracts.SessionReviewRequest
import persona.core.contracts.SessionReviewStartResponse
import persona.core.contracts.SessionReviewStateResponse
import persona.core.contracts.Supervision
import persona.core.contracts.TaskPlan
import persona.core.contracts.Todo
import persona.core.contracts.TodoAsk
import persona.core.contracts.SESSION_REVIEW_TOOL
import persona.core.contracts.api.AssistantManagerChoice
import persona.core.contracts.api.ReviewApi
import persona.core.contracts.api.SecondOpinionApiException
import persona.core.designsystem.LocalHubFeatures
import persona.core.designsystem.PersonaTheme
import persona.core.domain.tasks.SessionReviewPresentation
import persona.core.hub.HubError
import persona.core.hub.HubFailure

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en")
class SessionReviewAndSecondOpinionTest {
    @get:Rule
    val rule = createComposeRule()

    private class FakeReviewApi(
        var onGetState: suspend (String, String) -> SessionReviewStateResponse = { _, _ ->
            SessionReviewStateResponse(
                running = false,
                hasChanges = true,
                defaultLauncher = "codex",
                reviewers = listOf(
                    SessionReviewOption("codex", "Codex"),
                    SessionReviewOption("claude", "Claude"),
                ),
            )
        },
        var onStartReview: suspend (String, String, SessionReviewRequest) -> SessionReviewStartResponse = { _, _, _ ->
            SessionReviewStartResponse(running = true, reviewerSessionId = "rev-1")
        },
        var onSecondOpinion: suspend (SecondOpinionRequest, String?) -> SecondOpinionResponse = { req, _ ->
            SecondOpinionResponse(
                opinionId = "op-1",
                kind = req.kind,
                planId = req.planId,
                todoId = req.todoId,
                outcome = SecondOpinionOutcome.NoBlockingFound,
                summary = "No blocking issues detected.",
                uncoveredScope = listOf("Production traffic simulation not run"),
                contentHash = "sha256:placeholder",
                provider = "openai",
                model = "o3",
                cached = true,
                advisoryOnly = true,
                quota = SecondOpinionQuota(used = 2, limit = 10),
            )
        },
    ) : ReviewApi {
        val reviewRequests = mutableListOf<Triple<String, String, SessionReviewRequest>>()
        val secondOpinionRequests = mutableListOf<Pair<SecondOpinionRequest, String?>>()

        override suspend fun getSessionReviewState(machine: String, session: String): SessionReviewStateResponse =
            onGetState(machine, session)

        override suspend fun startSessionReview(
            machine: String,
            session: String,
            request: SessionReviewRequest,
        ): SessionReviewStartResponse {
            reviewRequests += Triple(machine, session, request)
            return onStartReview(machine, session, request)
        }

        override suspend fun getSecondOpinionStatus(manager: String?): SecondOpinionStatus =
            SecondOpinionStatus(configured = true, provider = "openai", model = "o3", dailyLimit = 10)

        override suspend fun requestSecondOpinion(
            request: SecondOpinionRequest,
            manager: String?,
        ): SecondOpinionResponse {
            secondOpinionRequests += request to manager
            return onSecondOpinion(request, manager)
        }
    }

    @Test
    fun sessionReviewControllerIsolatesSessionsClearsErrorsOnRefreshAndPreventsRunningLeak() = runBlocking {
        val gateA = CompletableDeferred<SessionReviewStartResponse>()
        var failFirstGetB = true
        val api = FakeReviewApi(
            onGetState = { _, sid ->
                if (sid == "sB" && failFirstGetB) {
                    failFirstGetB = false
                    throw IllegalStateException("temporary network error")
                }
                SessionReviewStateResponse(running = false, hasChanges = true, defaultLauncher = "codex")
            },
            onStartReview = { _, sid, _ ->
                if (sid == "sA") gateA.await()
                else SessionReviewStartResponse(running = true)
            },
        )
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.Unconfined)
        try {
            val controller = SessionReviewMenuController(api, scope)
            val keyA = SessionKey("m1", "sA")
            val keyB = SessionKey("m1", "sB")

            controller.refresh(keyA)
            controller.refresh(keyB)
            assertEquals("temporary network error", controller.errorFor(keyB))

            // Start review on session A while in flight; switch to session B and refresh.
            controller.startReview(keyA)
            assertTrue(controller.isStarting(keyA))
            assertFalse(controller.isStarting(keyB))

            // Refresh on B clears old error and loads cleanly.
            controller.refresh(keyB)
            assertNull(controller.errorFor(keyB))
            assertEquals(false, controller.stateFor(keyB)?.running)

            // Completing session A's POST must update ONLY session A, NEVER session B.
            assertTrue(gateA.complete(SessionReviewStartResponse(running = true, reviewerSessionId = "rev-A")))
            assertEquals(true, controller.stateFor(keyA)?.running)
            assertEquals(false, controller.stateFor(keyB)?.running)
        } finally {
            scope.cancel()
        }
    }

    @Test
    fun sessionReviewCardIsolatesStateByUidHidesToggleOnShortReportAndSubmitsFullQuestionKey() {
        val resolved = mutableListOf<Resolution>()
        val fullQuestion = "Review complete\nApply findings?"
        val longReport = (1..12).joinToString("\n") { "Line $it: detailed review finding with explanation text." }
        val shortCard = Interaction(
            id = "ix-short",
            kind = "question",
            machineId = "m1",
            sessionId = "s1",
            toolName = SESSION_REVIEW_TOOL,
            summary = "Summary from hub",
            reviewReport = "Concise finding.",
            reviewCount = 1,
            blockingCount = 0,
            reviewerLauncher = "codex",
            reviewerModel = "gpt-5",
            reviewKind = ReviewKind.Plan,
            questions = listOf(
                Question(
                    question = fullQuestion,
                    options = listOf(
                        QuestionOption("Apply fixes"),
                        QuestionOption("Dismiss", action = "defer"),
                    ),
                ),
            ),
        )
        val longCard = shortCard.copy(
            id = "ix-long",
            createdAt = "2026-12-06T12:00:00Z",
            reviewReport = longReport,
            reviewKind = ReviewKind.Code,
        )
        var current by mutableStateOf(longCard)

        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                val model = SessionReviewPresentation.cardOf(current)!!
                SessionReviewCard(
                    interaction = current,
                    model = model,
                    busy = false,
                    uncertain = false,
                    full = false,
                    showHeader = true,
                    onResolve = { resolved += it },
                )
            }
        }

        // Long report shows expand toggle, code kind hides advisory notice.
        rule.onNodeWithTag("session-review-toggle").assertIsDisplayed().performClick()
        rule.onNodeWithText("Show less").assertIsDisplayed()
        rule.onAllNodesWithTag("session-review-advisory").assertCountEquals(0)

        // Switching to short plan card isolates state (expanded reset), hides toggle, shows neutral advisory.
        rule.runOnUiThread { current = shortCard }
        rule.waitForIdle()
        rule.onAllNodesWithTag("session-review-toggle").assertCountEquals(0)
        rule.onNodeWithTag("session-review-advisory").assertIsDisplayed()
        rule.onNodeWithText("Plan second opinion · Summary from hub").assertIsDisplayed()

        // Clicking Send submits Resolution keyed by full multi-line question string.
        rule.onNodeWithText("Apply fixes").performClick()
        assertEquals(listOf(Resolution(answers = mapOf(fullQuestion to "Apply fixes"))), resolved)
    }

    @Test
    fun reviewViewsRenderAutoReviewRunningBadgeAndExpandableFindingsAndError() {
        val todo = Todo(
            id = "todo-ar-1",
            title = "Refactor auth",
            supervision = Supervision(
                supervisor = "main",
                state = "rework",
                round = 1,
                autoReviewRunning = true,
                autoReview = AutoReview(
                    id = "ar-1",
                    state = "done",
                    outcome = AutoReviewOutcome.Blocking,
                    launcher = "codex",
                    model = "gpt-5",
                    count = 2,
                    blocking = 1,
                    reworkRound = 2,
                    turns = 6,
                    toolCalls = 11,
                    dedupJoined = true,
                    findings = "Fix token expiry check",
                    error = "Partial diff truncated",
                ),
            ),
        )

        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                ReviewChecklist(todo)
            }
        }

        rule.onNodeWithTag("auto-review-running-badge").assertIsDisplayed()
        rule.onNodeWithTag("auto-review-card").assertIsDisplayed()
        rule.onNodeWithTag("auto-review-dedup").assertIsDisplayed()
        rule.onNodeWithTag("auto-review-meta").assertIsDisplayed()
        rule.onAllNodesWithTag("auto-review-findings").assertCountEquals(0)

        rule.onNodeWithTag("auto-review-toggle").performClick()
        rule.onNodeWithTag("auto-review-findings").assertIsDisplayed()
        rule.onNodeWithTag("auto-review-error").assertIsDisplayed()
    }

    @Test
    fun secondOpinionPanelShowsAntiRubberStampUiSingleCachedTagStaleBannerAndCancelsCleanlyOnSwitch() {
        val taskA = PlanTask(title = "Step 1", machine = "m1", cwd = "/repo", prompt = "Do step 1")
        val initialHash = SecondOpinionHash.planContentHash("plan-1", listOf(taskA))
        val deferred = CompletableDeferred<SecondOpinionResponse>()
        var blockSecondCall = false

        val api = FakeReviewApi(
            onSecondOpinion = { req, _ ->
                if (blockSecondCall) {
                    deferred.await()
                } else {
                    SecondOpinionResponse(
                        opinionId = "op-1",
                        kind = req.kind,
                        planId = req.planId,
                        outcome = SecondOpinionOutcome.NoBlockingFound,
                        summary = "Checked diff and assumptions.",
                        findings = listOf(
                            SecondOpinionFinding(
                                severity = SecondOpinionFindingSeverity.Concern,
                                title = "Timeout guard",
                                detail = "Verify 120s read timeout",
                            ),
                        ),
                        uncoveredScope = listOf("Did not test slow network"),
                        contentHash = initialHash,
                        provider = "openai",
                        model = "o3",
                        cached = true,
                        advisoryOnly = true,
                        quota = SecondOpinionQuota(used = 3, limit = 10),
                    )
                }
            },
        )

        var targetKey by mutableStateOf("plan:plan-1")
        var draftTasks by mutableStateOf(SecondOpinionHash.draftTasksFromPlan(listOf(taskA)))
        var mounted by mutableStateOf(true)

        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                CompositionLocalProvider(LocalHubFeatures provides setOf(SECOND_OPINION_FEATURE)) {
                    if (mounted) {
                        val hash = SecondOpinionHash.planDraftContentHash("plan-1", draftTasks)
                        SecondOpinionPanel(
                            kind = SecondOpinionKind.Plan,
                            targetKey = targetKey,
                            currentHash = hash,
                            buildRequest = { force ->
                                SecondOpinionRequest(
                                    kind = SecondOpinionKind.Plan,
                                    planId = "plan-1",
                                    draftTasks = draftTasks,
                                    forceRefresh = force,
                                )
                            },
                            manager = null,
                            reviewApi = api,
                        )
                    }
                }
            }
        }

        rule.waitForIdle()
        // Neutral no_blocking_found outcome, uncovered_scope expanded by default, Cached shown strictly once, advisory footer present.
        rule.onNodeWithTag("second-opinion-outcome-no-blocking").assertIsDisplayed()
        rule.onNodeWithTag("second-opinion-uncovered-list").assertIsDisplayed()
        rule.onAllNodesWithText("Cached").assertCountEquals(1)
        rule.onNodeWithTag("second-opinion-advisory").assertIsDisplayed()
        rule.onNodeWithText("o3 · Daily quota: 3/10").assertIsDisplayed()
        rule.onAllNodesWithTag("second-opinion-stale").assertCountEquals(0)
        rule.onNodeWithTag("second-opinion-reevaluate").assertIsEnabled()

        // Mutating draft tasks immediately changes hash and surfaces stale banner.
        rule.runOnUiThread {
            draftTasks = listOf(
                SecondOpinionDraftTask(title = "Step 1 edited", machine = "m1", cwd = "/repo", prompt = "Do step 1"),
            )
        }
        rule.waitForIdle()
        rule.onNodeWithTag("second-opinion-stale").assertIsDisplayed()

        // Trigger re-evaluate while blocked -> loading disables Re-evaluate button.
        blockSecondCall = true
        rule.onNodeWithTag("second-opinion-stale-reevaluate").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("second-opinion-loading").assertIsDisplayed()
        rule.onNodeWithTag("second-opinion-reevaluate").assertIsNotEnabled()

        // Switching target cancels in-flight request without surfacing CancellationException error banner.
        blockSecondCall = false
        rule.runOnUiThread { targetKey = "plan:plan-2" }
        rule.waitForIdle()
        rule.onAllNodesWithTag("second-opinion-error").assertCountEquals(0)
        rule.onNodeWithTag("second-opinion-summary").assertIsDisplayed()

        // Scroll-out disposal during in-flight request cancels cleanly and auto-recovers when scrolled back in.
        blockSecondCall = true
        val scrollDeferred = CompletableDeferred<SecondOpinionResponse>()
        api.onSecondOpinion = { _, _ -> scrollDeferred.await() }
        rule.runOnUiThread { targetKey = "plan:plan-3" }
        rule.waitForIdle()
        rule.onNodeWithTag("second-opinion-loading").assertIsDisplayed()

        rule.runOnUiThread { mounted = false }
        rule.waitForIdle()
        // Now return a fast response on scroll-back -> must auto-recover without error.
        api.onSecondOpinion = { req, _ ->
            SecondOpinionResponse(
                opinionId = "op-recovered",
                kind = req.kind,
                planId = req.planId,
                outcome = SecondOpinionOutcome.BlockingFound,
                summary = "Recovered after scroll-back.",
                contentHash = "sha256:recovered",
                provider = "openai",
                model = "o3",
                advisoryOnly = true,
                quota = SecondOpinionQuota(used = 4, limit = 10),
            )
        }
        rule.runOnUiThread { mounted = true }
        rule.waitForIdle()
        rule.onAllNodesWithTag("second-opinion-error").assertCountEquals(0)
        rule.onNodeWithText("Recovered after scroll-back.").assertIsDisplayed()
    }

    @Test
    fun secondOpinionPanelDisplaysClassifiedQuotaExceededAndNotConfiguredErrors() {
        val api = FakeReviewApi(
            onSecondOpinion = { _, _ ->
                throw SecondOpinionApiException(
                    code = "quota_exceeded",
                    serverMessage = "limit reached",
                    httpStatus = 429,
                    quota = SecondOpinionQuota(used = 10, limit = 10),
                )
            },
        )
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                SecondOpinionPanel(
                    kind = SecondOpinionKind.Decision,
                    targetKey = "decision:t1:2026-12-06T00:00:00Z",
                    currentHash = "sha256:abc",
                    buildRequest = { force ->
                        SecondOpinionRequest(kind = SecondOpinionKind.Decision, todoId = "t1", forceRefresh = force)
                    },
                    manager = null,
                    reviewApi = api,
                )
            }
        }
        rule.waitForIdle()
        rule.onNodeWithTag("second-opinion-error").assertIsDisplayed()
        rule.onNodeWithText("Daily second-opinion limit reached (10/10).").assertIsDisplayed()
    }

    @Test
    fun readOnlyHistorySuppressesInheritedLocalReviewApiAndHidesSecondOpinion() {
        val outerApi = FakeReviewApi()
        assertNull(resolveChatReviewApi(wiringReview = outerApi, inheritedReview = outerApi, historyReadOnly = true))
        assertEquals(outerApi, resolveChatReviewApi(wiringReview = null, inheritedReview = outerApi, historyReadOnly = false))

        val plan = TaskPlan(
            id = "plan-ro",
            conversation = "conv-1",
            tasks = listOf(PlanTask(title = "Task 1", machine = "m1", cwd = "/repo", prompt = "Do work")),
        )
        val ask = TodoAsk(verdict = "Decide", outcome = "decide", askedAt = "2026-12-06T00:00:00Z", question = "Proceed?")

        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                CompositionLocalProvider(
                    LocalHubFeatures provides setOf(SECOND_OPINION_FEATURE),
                    LocalReviewApi provides outerApi,
                ) {
                    val activeReview = resolveChatReviewApi(
                        wiringReview = outerApi,
                        inheritedReview = LocalReviewApi.current,
                        historyReadOnly = true,
                    )
                    CompositionLocalProvider(LocalReviewApi provides activeReview) {
                        PlanSecondOpinionSection(plan = plan)
                        DecisionSecondOpinionSection(todoId = "todo-ro", title = "Ship", ask = ask)
                    }
                }
            }
        }
        rule.waitForIdle()
        rule.onAllNodesWithTag("second-opinion-trigger-plan-plan-ro").assertCountEquals(0)
        rule.onAllNodesWithTag("second-opinion-trigger-decision-todo-ro").assertCountEquals(0)
    }

    @Test
    fun sessionReviewCardStaysClickableWhenUpstreamBusyRemainsFalse() {
        val resolved = mutableListOf<Resolution>()
        val ix = Interaction(
            id = "ix-retry-1",
            kind = "question",
            machineId = "m1",
            sessionId = "s1",
            toolName = SESSION_REVIEW_TOOL,
            summary = "1 finding",
            reviewReport = "Check error path",
            questions = listOf(
                Question(
                    question = "Review complete",
                    options = listOf(
                        QuestionOption("Send findings"),
                        QuestionOption("Dismiss", action = "defer"),
                    ),
                ),
            ),
        )
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                SessionReviewCard(
                    interaction = ix,
                    model = SessionReviewPresentation.cardOf(ix)!!,
                    busy = false,
                    uncertain = false,
                    full = false,
                    onResolve = { resolved += it },
                )
            }
        }

        // First click leaves busy == false (e.g. early return or failed send keeping the same uid);
        // buttons must stay enabled for immediate retry or Dismiss.
        rule.onNodeWithText("Send findings").assertIsEnabled().performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Send findings").assertIsEnabled()
        rule.onNodeWithText("Dismiss").assertIsEnabled().performClick()
        assertEquals(
            listOf(
                Resolution(answers = mapOf("Review complete" to "Send findings")),
                Resolution(answers = mapOf("Review complete" to "Dismiss")),
            ),
            resolved,
        )
    }

    @Test
    fun sessionReviewMenuControllerSurfacesVerbatim409ReadOnlyUnsupportedAcrossLocales() = runBlocking {
        val resources = ApplicationProvider.getApplicationContext<Context>().resources
        val messages = listOf(
            "Current reviewer does not support read-only mode.",
            "当前评审器不支持只读模式。",
            "現在のレビュアーは読み取り専用モードに対応していません。",
        )
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.Unconfined)
        try {
            for ((idx, serverMessage) in messages.withIndex()) {
                val api = FakeReviewApi(
                    onStartReview = { _, _, _ ->
                        throw HubFailure(
                            HubError.Server,
                            serverMessage,
                            status = 409,
                            code = "read_only_unsupported",
                            retryable = false,
                            delivered = "none",
                        )
                    },
                )
                val controller = SessionReviewMenuController(api, scope)
                val key = SessionKey("m1", "s-ro-$idx")
                val notices = mutableListOf<String>()
                controller.startReview(key, resources = resources, onNotice = { notices += it })
                assertEquals(serverMessage, controller.errorFor(key))
                assertTrue(notices.last().contains(serverMessage))
            }
        } finally {
            scope.cancel()
        }
    }

    @Test
    fun sessionReviewControllerIgnoresLateRefreshCompletionAfterStartReviewSucceeds() = runBlocking {
        val earlyGetGate = CompletableDeferred<SessionReviewStateResponse>()
        val midPostGetGate = CompletableDeferred<SessionReviewStateResponse>()
        val startGate = CompletableDeferred<SessionReviewStartResponse>()
        var getCalls = 0
        val api = FakeReviewApi(
            onGetState = { _, _ ->
                getCalls += 1
                if (getCalls == 1) earlyGetGate.await() else midPostGetGate.await()
            },
            onStartReview = { _, _, _ -> startGate.await() },
        )
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.Unconfined)
        try {
            val controller = SessionReviewMenuController(api, scope)
            val key = SessionKey("m1", "s-race")

            // 1. Refresh #1 is in flight before startReview.
            controller.refresh(key)
            assertTrue(controller.isChecking(key))

            // 2. startReview invalidates refresh #1 and enters in-flight POST.
            controller.startReview(key)
            assertFalse(controller.isChecking(key))
            assertTrue(controller.isStarting(key))

            // 3. Refresh #2 starts while POST is still in flight.
            controller.refresh(key)
            assertTrue(controller.isChecking(key))

            // 4. POST succeeds -> running = true and refresh #2 is invalidated too.
            assertTrue(startGate.complete(SessionReviewStartResponse(running = true, reviewerSessionId = "rev-race")))
            assertEquals(true, controller.stateFor(key)?.running)
            assertFalse(controller.isChecking(key))

            // 5. Both stale GETs resolve with running = false -> MUST NOT clobber running = true.
            assertTrue(earlyGetGate.complete(SessionReviewStateResponse(running = false, hasChanges = true)))
            assertTrue(midPostGetGate.complete(SessionReviewStateResponse(running = false, hasChanges = true)))
            assertEquals(true, controller.stateFor(key)?.running)
            assertFalse(controller.isChecking(key))
        } finally {
            scope.cancel()
        }
    }

    @Test
    fun toDecidePanelAndInteractionPanelShowShortReviewTitleAndSummaryKickerInsteadOfLongMarkdown() {
        val longBody = (1..25).joinToString("\n") { "Finding #$it: " + "x".repeat(65) }
        val fullQuestion = "Review complete\n$longBody"
        assertTrue(fullQuestion.length > 1600)
        val ix = Interaction(
            id = "ix-long-md",
            kind = "question",
            machineId = "m1",
            sessionId = "s1",
            toolName = SESSION_REVIEW_TOOL,
            summary = "2 findings · 1 blocking · codex",
            reviewReport = "## Blocking\n- Fix null check",
            reviewCount = 2,
            blockingCount = 1,
            reviewerLauncher = "codex",
            reviewKind = ReviewKind.Code,
            questions = listOf(
                Question(
                    question = fullQuestion,
                    header = "Independent review",
                    options = listOf(
                        QuestionOption("Send findings"),
                        QuestionOption("Dismiss", action = "defer"),
                    ),
                ),
            ),
        )
        val model = SessionReviewPresentation.cardOf(ix)!!
        assertEquals("Review complete", toDecideReviewHeadline(model, fullQuestion))
        assertEquals("Auth task · 2 findings · 1 blocking · codex", toDecideReviewKicker("Auth task", "2 findings · 1 blocking · codex"))
        assertEquals("2 findings · 1 blocking · codex", toDecideReviewKicker(null, "2 findings · 1 blocking · codex"))
        assertEquals("2 findings · 1 blocking · codex", toDecideReviewKicker("codex", "2 findings · 1 blocking · codex"))

        val expandLabel = ApplicationProvider.getApplicationContext<Context>()
            .getString(persona.core.designsystem.R.string.designsystem_decision_open_full)
        var showToDecide by mutableStateOf(true)

        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                if (showToDecide) {
                    ToDecidePanel(
                        card = ToDecideCard(request = ix, task = true, title = "Auth task"),
                        ids = listOf(ix.id),
                        index = 0,
                        state = ToDecideState(),
                        height = 420.dp,
                        machine = null,
                        busy = false,
                        uncertain = false,
                        linkVisible = false,
                        blocked = null,
                        onViewSource = null,
                        onAnswer = {},
                    )
                } else {
                    InteractionPanel(
                        requests = listOf(ix),
                        machine = null,
                        maxHeight = 420.dp,
                        busyId = null,
                        uncertainIds = emptySet(),
                        onResolve = { _, _ -> },
                        onTerminal = null,
                        onOverlay = {},
                    )
                }
            }
        }

        // Docked ToDecidePanel shows short title + combined kicker, NEVER the 1600+ char full Markdown question.
        rule.onNodeWithText("Review complete").assertIsDisplayed()
        rule.onNodeWithText("Auth task · 2 findings · 1 blocking · codex").assertIsDisplayed()
        rule.onAllNodesWithText(fullQuestion).assertCountEquals(0)

        // Full-screen JSheet in ToDecidePanel also uses the short title.
        rule.onNodeWithContentDescription(expandLabel).performClick()
        rule.waitForIdle()
        rule.onAllNodesWithText("Review complete").assertCountEquals(2)
        rule.onAllNodesWithText(fullQuestion).assertCountEquals(0)

        // Switch to InteractionPanel (docked + full-screen JSheet) and verify same invariant.
        rule.runOnUiThread { showToDecide = false }
        rule.waitForIdle()
        rule.onNodeWithText("Review complete").assertIsDisplayed()
        rule.onNodeWithText("2 findings · 1 blocking · codex").assertIsDisplayed()
        rule.onAllNodesWithText(fullQuestion).assertCountEquals(0)

        rule.onNodeWithContentDescription(expandLabel).performClick()
        rule.waitForIdle()
        rule.onAllNodesWithText("Review complete").assertCountEquals(2)
        rule.onAllNodesWithText(fullQuestion).assertCountEquals(0)
    }

    @Test
    fun secondOpinionResolvesPlanManagerFallbackAndReevaluatesWhenManagerChanges() {
        try {
            AssistantManagerChoice.atHub("hub-1")
            AssistantManagerChoice.noteItem(listOf("assistant", "conversations", "conv-work"), "mgr-work", "hub-1")
            val plan = TaskPlan(
                id = "plan-mgr",
                conversation = "conv-work",
                tasks = listOf(PlanTask(title = "Task", machine = "m1", cwd = "/repo", prompt = "Do work")),
            )
            assertEquals("mgr-work", resolvePlanSecondOpinionManager(plan, null))
            assertEquals("mgr-explicit", resolvePlanSecondOpinionManager(plan, "mgr-explicit"))

            val api = FakeReviewApi()
            var activeManager by mutableStateOf<String?>(null)
            rule.setContent {
                PersonaTheme(reduceMotion = true) {
                    SecondOpinionPanel(
                        kind = SecondOpinionKind.Plan,
                        targetKey = "plan:plan-mgr",
                        currentHash = "sha256:placeholder",
                        buildRequest = { force ->
                            SecondOpinionRequest(kind = SecondOpinionKind.Plan, planId = "plan-mgr", forceRefresh = force)
                        },
                        manager = activeManager,
                        reviewApi = api,
                    )
                }
            }
            rule.waitForIdle()
            assertEquals(listOf(null), api.secondOpinionRequests.map { it.second })

            // Switching manager on the same plan id MUST trigger a fresh evaluation against the new manager.
            rule.runOnUiThread { activeManager = "mgr-work" }
            rule.waitForIdle()
            assertEquals(listOf(null, "mgr-work"), api.secondOpinionRequests.map { it.second })
        } finally {
            AssistantManagerChoice.forgetItems()
            AssistantManagerChoice.reset()
        }
    }

    @Test
    fun reviewChecklistShowsDecisionSecondOpinionWithoutSupervision() {
        val api = FakeReviewApi()
        val unsupervisedDecisionTodo = Todo(
            id = "todo-nosup-decide",
            title = "Approve rollout window",
            supervision = null,
            ask = TodoAsk(
                verdict = "Need decision",
                outcome = "decide",
                askedAt = "2026-12-06T12:00:00Z",
                question = "Deploy tonight?",
            ),
            manager = "mgr-work",
        )
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                CompositionLocalProvider(
                    LocalHubFeatures provides setOf(SECOND_OPINION_FEATURE),
                    LocalReviewApi provides api,
                ) {
                    ReviewChecklist(unsupervisedDecisionTodo)
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithTag("second-opinion-trigger-decision-todo-nosup-decide").assertIsDisplayed()
    }
}
