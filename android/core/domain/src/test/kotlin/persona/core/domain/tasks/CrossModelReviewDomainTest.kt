package persona.core.domain.tasks

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.AutoReview
import persona.core.contracts.AutoReviewOutcome
import persona.core.contracts.Interaction
import persona.core.contracts.Question
import persona.core.contracts.QuestionOption
import persona.core.contracts.Resolution
import persona.core.contracts.ReviewKind
import persona.core.contracts.SESSION_REVIEW_TOOL
import persona.core.contracts.SecondOpinionQuota
import persona.core.contracts.Session
import persona.core.contracts.SessionReviewOption
import persona.core.contracts.SessionReviewStateResponse
import persona.core.contracts.Supervision
import persona.core.contracts.api.SecondOpinionApiException
import java.io.IOException

class CrossModelReviewDomainTest {

    @Test
    fun autoReviewProjectionCoversRunningAndAllTenTerminalOutcomes() {
        val runningOnly = Supervision(supervisor = "main", autoReviewRunning = true).autoReviewProjection()
        assertNotNull(runningOnly)
        assertEquals(AutoReviewStatusKind.Running, runningOnly!!.kind)
        assertTrue(runningOnly.isRunning)

        val cases = listOf(
            AutoReviewOutcome.Clean to AutoReviewStatusKind.Clean,
            AutoReviewOutcome.Blocking to AutoReviewStatusKind.Blocking,
            AutoReviewOutcome.ReworkCapReached to AutoReviewStatusKind.ReworkCapReached,
            AutoReviewOutcome.TimedOut to AutoReviewStatusKind.TimedOut,
            AutoReviewOutcome.BudgetExceeded to AutoReviewStatusKind.BudgetExceeded,
            AutoReviewOutcome.PermissionBlocked to AutoReviewStatusKind.PermissionBlocked,
            AutoReviewOutcome.Unavailable to AutoReviewStatusKind.Unavailable,
            AutoReviewOutcome.Skipped to AutoReviewStatusKind.Skipped,
            AutoReviewOutcome.Failed to AutoReviewStatusKind.Failed,
            AutoReviewOutcome.Cancelled to AutoReviewStatusKind.Cancelled,
            AutoReviewOutcome.Unknown to AutoReviewStatusKind.Unknown,
        )
        for ((outcome, expectedKind) in cases) {
            val projection = AutoReview(
                id = "ar-${outcome.wire}",
                state = "done",
                outcome = outcome,
                launcher = "codex",
                model = "gpt-5",
                count = 2,
                blocking = 1,
                reworkRound = 1,
                turns = 5,
                toolCalls = 9,
                dedupJoined = true,
                findings = "### Report",
            ).toProjection()
            assertEquals(expectedKind, projection.kind)
            assertFalse(projection.isRunning)
            assertEquals("codex (gpt-5)", projection.reviewerLabel)
            assertEquals(1, projection.reworkRound)
            assertEquals(5, projection.turns)
            assertEquals(9, projection.toolCalls)
            assertTrue(projection.dedupJoined)
            assertTrue(projection.hasExpandableContent)
        }
    }

    @Test
    fun showReviewerPickerMatchesSingleNonDefaultAndMultipleReviewers() {
        assertFalse(SessionReviewPresentation.showReviewerPicker(null))
        assertFalse(
            SessionReviewPresentation.showReviewerPicker(
                SessionReviewStateResponse(defaultLauncher = "codex", reviewers = emptyList()),
            ),
        )
        assertFalse(
            SessionReviewPresentation.showReviewerPicker(
                SessionReviewStateResponse(
                    defaultLauncher = "codex",
                    reviewers = listOf(SessionReviewOption(launcher = "codex", label = "Codex")),
                ),
            ),
        )
        assertTrue(
            SessionReviewPresentation.showReviewerPicker(
                SessionReviewStateResponse(
                    defaultLauncher = "codex",
                    reviewers = listOf(SessionReviewOption(launcher = "claude", label = "Claude")),
                ),
            ),
        )
        assertTrue(
            SessionReviewPresentation.showReviewerPicker(
                SessionReviewStateResponse(
                    defaultLauncher = "codex",
                    reviewers = listOf(
                        SessionReviewOption(launcher = "codex", label = "Codex"),
                        SessionReviewOption(launcher = "claude", label = "Claude"),
                    ),
                ),
            ),
        )
    }

    @Test
    fun sessionReviewCardPrioritizesSummaryKeysFullQuestionAndFlagsAdvisoryForPlanAndDecision() {
        val fullQuestion = "Review complete\nApply these findings?"
        val ix = Interaction(
            id = "ix-1",
            kind = "question",
            machineId = "m1",
            sessionId = "s1",
            toolName = SESSION_REVIEW_TOOL,
            summary = "Custom summary override",
            reviewReport = "Short report",
            reviewCount = 3,
            blockingCount = 1,
            reviewerLauncher = "codex",
            reviewerModel = "gpt-5",
            reviewKind = ReviewKind.Plan,
            questions = listOf(
                Question(
                    question = fullQuestion,
                    header = "Independent Review",
                    options = listOf(
                        QuestionOption(label = "Send findings"),
                        QuestionOption(label = "Dismiss", action = "defer"),
                    ),
                ),
            ),
        )
        val model = SessionReviewPresentation.cardOf(ix)
        assertNotNull(model)
        assertEquals("Custom summary override", model!!.summaryOverride)
        assertEquals("Review complete", model.title)
        assertEquals(fullQuestion, model.questionKey)
        assertEquals("codex (gpt-5)", model.reviewerLabel)
        assertFalse(model.isLongReport)
        assertTrue(model.showAdvisoryNotice)
        assertEquals("Send findings", model.sendOption.label)
        assertEquals("Dismiss", model.dismissOption.label)
        assertEquals(
            Resolution(answers = mapOf(fullQuestion to "Send findings")),
            model.resolutionFor("Send findings"),
        )

        val codeModel = SessionReviewPresentation.cardOf(ix.copy(reviewKind = ReviewKind.Code))!!
        assertFalse(codeModel.showAdvisoryNotice)

        val threeOptions = ix.copy(
            questions = listOf(
                Question(
                    question = fullQuestion,
                    options = listOf(
                        QuestionOption("A"),
                        QuestionOption("B"),
                        QuestionOption("C"),
                    ),
                ),
            ),
        )
        assertNull(SessionReviewPresentation.cardOf(threeOptions))
    }

    @Test
    fun isSourceBusyIgnoresPendingSessionReviewCardsButBlocksOnOtherPendingOrWorking() {
        val idleSession = Session(machineId = "m1", sessionId = "s1", status = "idle")
        val reviewCard = Interaction(
            id = "ix-rev",
            kind = "question",
            machineId = "m1",
            sessionId = "s1",
            toolName = SESSION_REVIEW_TOOL,
        )
        val permCard = Interaction(
            id = "ix-perm",
            kind = "permission",
            machineId = "m1",
            sessionId = "s1",
        )
        assertFalse(SessionReviewPresentation.isSourceBusy(idleSession, listOf(reviewCard)))
        assertTrue(SessionReviewPresentation.isSourceBusy(idleSession.copy(pendingInteractions = 2), listOf(reviewCard)))
        assertTrue(SessionReviewPresentation.isSourceBusy(idleSession, listOf(permCard)))
        assertTrue(SessionReviewPresentation.isSourceBusy(idleSession.copy(status = "working"), emptyList()))
        assertTrue(SessionReviewPresentation.isSourceBusy(idleSession, emptyList(), starting = true))
    }

    @Test
    fun classifySecondOpinionErrorMapsKnownCodesAndPreservesFallbackForUnknown() {
        assertEquals(
            SecondOpinionErrorKind.NotConfigured,
            classifySecondOpinionError(
                SecondOpinionApiException(code = "not_configured", serverMessage = "missing", httpStatus = 503),
                fallbackMessage = "localized fallback",
            ),
        )
        assertEquals(
            SecondOpinionErrorKind.QuotaExceeded(used = 8, limit = 10),
            classifySecondOpinionError(
                SecondOpinionApiException(
                    code = "quota_exceeded",
                    serverMessage = "limit",
                    httpStatus = 429,
                    quota = SecondOpinionQuota(used = 8, limit = 10),
                ),
                fallbackMessage = "localized fallback",
            ),
        )
        assertEquals(
            SecondOpinionErrorKind.TargetNotFound,
            classifySecondOpinionError(
                SecondOpinionApiException(code = "target_not_found", serverMessage = "gone", httpStatus = 404),
                fallbackMessage = "localized fallback",
            ),
        )
        assertEquals(
            SecondOpinionErrorKind.ReviewerUnavailable,
            classifySecondOpinionError(
                SecondOpinionApiException(code = "reviewer_unavailable", serverMessage = "down", httpStatus = 503),
                fallbackMessage = "localized fallback",
            ),
        )

        val unknownBlank = classifySecondOpinionError(
            IOException(""),
            fallbackMessage = "localized fallback",
        ) as SecondOpinionErrorKind.Unknown
        assertEquals("localized fallback", unknownBlank.fallbackMessage)
        assertEquals("localized fallback", unknownBlank.displayMessage)

        val unknownWithDetail = classifySecondOpinionError(
            IOException("socket reset"),
            fallbackMessage = "localized fallback",
        ) as SecondOpinionErrorKind.Unknown
        assertEquals("localized fallback", unknownWithDetail.fallbackMessage)
        assertEquals("socket reset", unknownWithDetail.displayMessage)
    }
}
