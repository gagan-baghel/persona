package persona.spacepro

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import kotlinx.coroutines.withTimeout
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.HubScope
import persona.core.contracts.Interaction
import persona.core.contracts.Item
import persona.core.contracts.ItemsResponse
import persona.core.contracts.Machine
import persona.core.contracts.Question
import persona.core.contracts.QuestionOption
import persona.core.contracts.Resolution
import persona.core.contracts.ReviewKind
import persona.core.contracts.SESSION_REVIEW_FEATURE
import persona.core.contracts.SESSION_REVIEW_TOOL
import persona.core.contracts.SecondOpinionRequest
import persona.core.contracts.SecondOpinionResponse
import persona.core.contracts.SecondOpinionStatus
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.SessionReviewOption
import persona.core.contracts.SessionReviewRequest
import persona.core.contracts.SessionReviewStartResponse
import persona.core.contracts.SessionReviewStateResponse
import persona.core.contracts.api.ChatTransport
import persona.core.contracts.api.ItemsQuery
import persona.core.contracts.api.MessageRequest
import persona.core.contracts.api.MessageTransport
import persona.core.contracts.api.MessageTransportResult
import persona.core.contracts.api.ResolveOutcome
import persona.core.contracts.api.ReviewApi
import persona.core.domain.answer.AnswerAction
import persona.core.domain.answer.AnswerBuilder
import persona.core.domain.answer.AnswerDraft
import persona.core.domain.tasks.SessionReviewPresentation
import persona.core.hub.HubError
import persona.core.hub.HubFailure
import persona.spacepro.state.SpatialAppController
import persona.spacepro.state.SpatialUiState
import persona.spacepro.ui.coreOrHubErrorRes
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.atomic.AtomicInteger

class SpaceProCrossModelReviewTest {

    private class FakeSpaceProReviewApi(
        var onGet: suspend (String, String) -> SessionReviewStateResponse,
        var onStart: suspend (String, String, SessionReviewRequest) -> SessionReviewStartResponse,
    ) : ReviewApi {
        val started = CopyOnWriteArrayList<Triple<String, String, SessionReviewRequest>>()
        val fetched = CopyOnWriteArrayList<Pair<String, String>>()

        override suspend fun getSessionReviewState(machine: String, session: String): SessionReviewStateResponse {
            fetched += machine to session
            return onGet(machine, session)
        }

        override suspend fun startSessionReview(
            machine: String,
            session: String,
            request: SessionReviewRequest,
        ): SessionReviewStartResponse {
            started += Triple(machine, session, request)
            return onStart(machine, session, request)
        }

        override suspend fun getSecondOpinionStatus(manager: String?): SecondOpinionStatus =
            SecondOpinionStatus(configured = false)

        override suspend fun requestSecondOpinion(
            request: SecondOpinionRequest,
            manager: String?,
        ): SecondOpinionResponse = error("unused")
    }

    private suspend fun awaitUntil(predicate: () -> Boolean) = withTimeout(5_000) {
        while (!predicate()) delay(5)
    }

    @Test
    fun controllerIsolatesPerSessionReviewStatesClearsErrorsAndRefreshesOnReviewCardResolution() = runBlocking {
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
        val startGateA = CompletableDeferred<SessionReviewStartResponse>()
        var failFirstB = true
        var runningAOnHub = true

        val api = FakeSpaceProReviewApi(
            onGet = { _, sid ->
                if (sid == "sB" && failFirstB) {
                    failFirstB = false
                    throw IllegalStateException("offline")
                }
                SessionReviewStateResponse(
                    running = if (sid == "sA") runningAOnHub else false,
                    hasChanges = true,
                    defaultLauncher = "codex",
                    reviewers = listOf(
                        SessionReviewOption("codex", "Codex"),
                        SessionReviewOption("claude", "Claude"),
                    ),
                )
            },
            onStart = { _, sid, _ ->
                if (sid == "sA") startGateA.await()
                else SessionReviewStartResponse(running = true)
            },
        )

        try {
            val controller = SpatialAppController(scope)
            controller.reviewApiOverride = api
            val keyA = SessionKey("m1", "sA")
            val keyB = SessionKey("m1", "sB")
            val reviewCardA = Interaction(
                id = "ix-rev-A",
                kind = "question",
                machineId = "m1",
                sessionId = "sA",
                toolName = SESSION_REVIEW_TOOL,
                questions = listOf(
                    Question(
                        question = "Apply review findings?",
                        options = listOf(QuestionOption("Send"), QuestionOption("Dismiss", action = "defer")),
                    ),
                ),
            )
            controller.seedTestStateForTest(
                SpatialUiState(
                    hubFeatures = setOf(SESSION_REVIEW_FEATURE),
                    sessions = listOf(
                        Session(machineId = "m1", sessionId = "sA", status = "idle"),
                        Session(machineId = "m1", sessionId = "sB", status = "idle"),
                    ),
                    pendingInteractions = listOf(reviewCardA),
                ),
            )

            // Open picker on B: first GET fails, then second refresh clears error and loads reviewers.
            controller.openSessionReviewPicker(keyB)
            awaitUntil { controller.state.value.sessionReviews[keyB]?.error != null }
            assertTrue(controller.state.value.sessionReviews[keyB]?.pickerOpen == true)

            controller.refreshSessionReview(keyB)
            awaitUntil {
                val st = controller.state.value.sessionReviews[keyB]
                st != null && !st.loading && st.error == null && st.status?.reviewers?.size == 2
            }

            // Start heterogeneous review on A; while in flight, B remains completely unaffected.
            controller.startSessionReview(keyA, SessionReviewRequest(launcher = "claude"))
            awaitUntil { controller.state.value.sessionReviews[keyA]?.starting == true }
            assertFalse(controller.state.value.sessionReviews[keyB]?.starting == true)
            assertEquals(false, controller.state.value.sessionReviews[keyB]?.status?.running)

            // Complete A's start POST -> A becomes running, B stays not running.
            assertTrue(startGateA.complete(SessionReviewStartResponse(running = true, reviewerSessionId = "rev-A")))
            awaitUntil { controller.state.value.sessionReviews[keyA]?.status?.running == true }
            assertEquals(false, controller.state.value.sessionReviews[keyB]?.status?.running)
            assertEquals("claude", api.started.single().third.launcher)

            // Resolving A's review card refreshes A so `running` clears when hub reports false.
            runningAOnHub = false
            controller.applyInteractionResolvedForTest("ix-rev-A")
            awaitUntil { controller.state.value.sessionReviews[keyA]?.status?.running == false }
            assertNull(controller.state.value.sessionReviews[keyA]?.error)
        } finally {
            scope.cancel()
        }
    }

    @Test
    fun spatialSessionReviewCardBuildsExactFullQuestionResolutionViaAnswerBuilder() {
        val fullQuestion = "Independent review finished\nSend blocking issues back to agent?"
        val ix = Interaction(
            id = "ix-sp-1",
            kind = "question",
            machineId = "m1",
            sessionId = "s1",
            toolName = SESSION_REVIEW_TOOL,
            summary = "2 findings · 1 blocking · codex (gpt-5)",
            reviewReport = "## Blocking\n1. Race condition in cache",
            reviewCount = 2,
            blockingCount = 1,
            reviewerLauncher = "codex",
            reviewerModel = "gpt-5",
            reviewKind = ReviewKind.Decision,
            questions = listOf(
                Question(
                    question = fullQuestion,
                    options = listOf(
                        QuestionOption("Send findings"),
                        QuestionOption("Dismiss", action = "defer"),
                    ),
                ),
            ),
        )
        val model = SessionReviewPresentation.cardOf(ix)
        assertNotNull(model)
        assertTrue(model!!.showAdvisoryNotice)
        assertEquals("2 findings · 1 blocking · codex (gpt-5)", model.summaryOverride)

        val built = AnswerBuilder.build(
            ix,
            AnswerAction.Submit,
            AnswerDraft(picks = mapOf(model.questionKey to setOf(model.sendOption.label))),
        )
        assertTrue(built.allowed)
        assertEquals(Resolution(answers = mapOf(fullQuestion to "Send findings")), built.resolution)
    }

    @Test
    fun resolveInteractionReleasesResolvingStateOnFailureSoReviewCardCanRetryOrDismiss() = runBlocking {
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
        val firstAttemptGate = CompletableDeferred<Unit>()
        val attempts = AtomicInteger(0)
        val recordedResolutions = CopyOnWriteArrayList<Resolution>()
        val chatTransport = object : ChatTransport {
            override suspend fun machines(): List<Machine> = emptyList()
            override suspend fun sessions(): List<Session> = emptyList()
            override suspend fun interactions(): List<Interaction> = emptyList()
            override suspend fun items(session: SessionKey, query: ItemsQuery): ItemsResponse = ItemsResponse()
            override suspend fun fullItem(session: SessionKey, itemId: String): Item = Item(itemId, 1)
            override suspend fun image(session: SessionKey, itemId: String): ByteArray = ByteArray(0)
            override suspend fun resolve(id: String, resolution: Resolution) = Unit
            override suspend fun resolveOccurrence(
                interaction: Interaction,
                resolution: Resolution,
                handoffCard: Boolean,
            ): ResolveOutcome {
                recordedResolutions += resolution
                if (attempts.incrementAndGet() == 1) {
                    firstAttemptGate.await()
                    throw HubFailure(
                        HubError.Server,
                        "Failed to deliver findings to session",
                        status = 409,
                        code = "session_review_send_failed",
                    )
                }
                return ResolveOutcome()
            }
        }
        val noopMessages = object : MessageTransport {
            override val readyToSend: StateFlow<Boolean> = MutableStateFlow(true)
            override val supportsClientOps: Boolean = false
            override suspend fun send(request: MessageRequest): MessageTransportResult = MessageTransportResult.Accepted
        }
        val reviewCard = Interaction(
            id = "ix-sp-fail-1",
            kind = "question",
            machineId = "m1",
            sessionId = "s1",
            createdAt = "2026-12-06T12:00:00Z",
            toolName = SESSION_REVIEW_TOOL,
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
        val model = SessionReviewPresentation.cardOf(reviewCard)!!
        try {
            val controller = SpatialAppController(scope)
            controller.installLiveTransportsForTest(
                HubScope("hub-1", "gen-1"),
                noopMessages,
                null,
                chatTransport = chatTransport,
            )

            // 1. Start Send: resolvingInteractionIds tracks model.uid while in flight; duplicate tap is ignored.
            controller.resolveInteraction(
                reviewCard,
                AnswerAction.Submit,
                AnswerDraft(picks = mapOf(model.questionKey to setOf(model.sendOption.label))),
            )
            awaitUntil { model.uid in controller.state.value.resolvingInteractionIds && recordedResolutions.size == 1 }
            controller.resolveInteraction(
                reviewCard,
                AnswerAction.Submit,
                AnswerDraft(picks = mapOf(model.questionKey to setOf(model.sendOption.label))),
            )
            assertEquals(1, recordedResolutions.size)

            // 2. Fail attempt 1: resolvingInteractionIds MUST release model.uid so the card unlocks immediately.
            assertTrue(firstAttemptGate.complete(Unit))
            awaitUntil {
                model.uid !in controller.state.value.resolvingInteractionIds &&
                    controller.state.value.bannerNotice == "Failed to deliver findings to session"
            }

            // 3. Immediate Dismiss (or retry) succeeds cleanly.
            controller.resolveInteraction(
                reviewCard,
                AnswerAction.Submit,
                AnswerDraft(picks = mapOf(model.questionKey to setOf(model.dismissOption.label))),
            )
            awaitUntil { recordedResolutions.size == 2 && controller.state.value.resolvingInteractionIds.isEmpty() }
            assertEquals(
                Resolution(answers = mapOf("Review complete" to "Dismiss")),
                recordedResolutions[1],
            )
        } finally {
            scope.cancel()
        }
    }

    @Test
    fun formatUserFacingErrorPreserves409ReviewRefusalsAcrossLocalesAndMapsHubErrorsForLocalizedNotice() {
        val localized409Cases = listOf(
            Triple("en", "read_only_unsupported", "Reviewer does not support read-only mode."),
            Triple("zh-Hans", "read_only_unsupported", "当前评审器不支持只读模式。"),
            Triple("ja", "read_only_unsupported", "現在のレビュアーは読み取り専用に対応していません。"),
            Triple("zh-Hans", "session_busy", "会话正忙，请稍后重试。"),
            Triple("ja", "review_running", "レビューはすでに実行中です。"),
            Triple("zh-Hans", "no_change", "当前没有可评审的变更。"),
            Triple("zh-Hans", "not_supported", "该会话不支持独立评审。"),
            Triple("zh-Hans", "no_session", "目标会话不存在。"),
            Triple("zh-Hans", "session_review_send_failed", "发送评审意见失败。"),
        )
        for ((lang, code, serverText) in localized409Cases) {
            val err = HubFailure(HubError.Server, serverText, status = 409, code = code, delivered = "none")
            assertEquals(
                "$lang/$code should preserve verbatim server wording",
                serverText,
                SpatialAppController.formatUserFacingError(err, lang),
            )
        }

        // Offline / timeout / 5xx produce canonical hub_err_* codes that MUST map via coreOrHubErrorRes
        // so SpatialSessionReviewPickerBar never displays raw hub_err_* keys to users.
        val canonicalMappings = listOf(
            HubFailure(HubError.NoNetwork, "offline") to "hub_err_no_network",
            HubFailure(HubError.Timeout, "timed out") to "hub_err_timeout",
            HubFailure(HubError.Server, "raw 502 diagnostic", status = 502) to "hub_err_server",
        )
        for ((failure, expectedCode) in canonicalMappings) {
            for (lang in listOf("en", "zh-Hans", "ja")) {
                val formatted = SpatialAppController.formatUserFacingError(failure, lang)
                assertEquals(expectedCode, formatted)
                assertNotNull("Expected localized string resource for $formatted", coreOrHubErrorRes(formatted))
            }
        }
    }

    @Test
    fun staleReviewStartCannotClearReplacementGenerationGuardForTheSameSessionKey() = runTest {
        checkReplacementReviewGuard { it.complete(SessionReviewStartResponse(running = true)) }
    }

    @Test
    fun cancelledReviewStartCannotClearReplacementGenerationGuardForTheSameSessionKey() = runTest {
        checkReplacementReviewGuard { it.cancel(CancellationException("Old review cancelled")) }
    }

    @OptIn(ExperimentalCoroutinesApi::class)
    private fun TestScope.checkReplacementReviewGuard(finishOld: (CompletableDeferred<SessionReviewStartResponse>) -> Unit) {
        val oldStart = CompletableDeferred<SessionReviewStartResponse>()
        val newStart = CompletableDeferred<SessionReviewStartResponse>()
        val api = FakeSpaceProReviewApi(
            onGet = { _, _ -> SessionReviewStateResponse(hasChanges = true) },
            onStart = { _, _, request ->
                if (request.launcher == "old") oldStart.await() else newStart.await()
            },
        )
        val messages = object : MessageTransport {
            override val readyToSend: StateFlow<Boolean> = MutableStateFlow(true)
            override val supportsClientOps: Boolean = false
            override suspend fun send(request: MessageRequest): MessageTransportResult = MessageTransportResult.Accepted
        }
        val key = SessionKey("m1", "reused-session")
        val controller = SpatialAppController(backgroundScope)
        controller.reviewApiOverride = api
        controller.installLiveTransportsForTest(HubScope("hub-1", "scope-old"), messages, null)
        controller.startSessionReview(key, SessionReviewRequest(launcher = "old"))
        runCurrent()
        assertEquals(listOf("old"), api.started.map { it.third.launcher })

        controller.exitDemo()
        controller.installLiveTransportsForTest(HubScope("hub-1", "scope-new"), messages, null)
        controller.startSessionReview(key, SessionReviewRequest(launcher = "new"))
        runCurrent()
        assertEquals(listOf("old", "new"), api.started.map { it.third.launcher })

        // Drain the old callback before trying another start while the replacement POST is suspended.
        finishOld(oldStart)
        runCurrent()
        assertTrue(controller.state.value.sessionReviews.getValue(key).starting)
        controller.startSessionReview(key, SessionReviewRequest(launcher = "duplicate"))
        runCurrent()
        assertEquals(listOf("old", "new"), api.started.map { it.third.launcher })

        newStart.complete(SessionReviewStartResponse(running = true))
        runCurrent()
        val review = controller.state.value.sessionReviews.getValue(key)
        assertFalse(review.starting)
        assertTrue(review.status?.running == true)
    }

    @Test
    fun startSessionReviewInvalidatesInFlightRefreshSoStaleFalseReplyNeverClobbersRunning() = runBlocking {
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
        val earlyGetGate = CompletableDeferred<SessionReviewStateResponse>()
        val midPostGetGate = CompletableDeferred<SessionReviewStateResponse>()
        val startGate = CompletableDeferred<SessionReviewStartResponse>()
        val getCalls = AtomicInteger(0)

        val api = FakeSpaceProReviewApi(
            onGet = { _, _ ->
                if (getCalls.incrementAndGet() == 1) earlyGetGate.await() else midPostGetGate.await()
            },
            onStart = { _, _, _ -> startGate.await() },
        )
        val key = SessionKey("m1", "s-race")
        try {
            val controller = SpatialAppController(scope)
            controller.reviewApiOverride = api

            // 1. Refresh #1 in flight before startSessionReview.
            controller.refreshSessionReview(key)
            awaitUntil { getCalls.get() == 1 && controller.state.value.sessionReviews[key]?.loading == true }

            // 2. Start review invalidates refresh #1 and clears loading while POST is in flight.
            controller.startSessionReview(key, SessionReviewRequest(launcher = "codex"))
            awaitUntil {
                val st = controller.state.value.sessionReviews[key]
                st != null && st.starting && !st.loading
            }

            // 3. Refresh #2 launches while POST is still in flight.
            controller.refreshSessionReview(key)
            awaitUntil { getCalls.get() == 2 && controller.state.value.sessionReviews[key]?.loading == true }

            // 4. POST succeeds -> running = true and refresh #2 is invalidated too.
            assertTrue(startGate.complete(SessionReviewStartResponse(running = true, reviewerSessionId = "rev-1")))
            awaitUntil {
                val st = controller.state.value.sessionReviews[key]
                st != null && !st.starting && !st.loading && st.status?.running == true
            }

            // 5. Completing both stale GETs with running = false MUST NOT clobber running = true.
            assertTrue(earlyGetGate.complete(SessionReviewStateResponse(running = false, hasChanges = true)))
            assertTrue(midPostGetGate.complete(SessionReviewStateResponse(running = false, hasChanges = true)))
            delay(50)
            val finalState = controller.state.value.sessionReviews[key]!!
            assertTrue(finalState.status?.running == true)
            assertFalse(finalState.loading)
        } finally {
            scope.cancel()
        }
    }
}
