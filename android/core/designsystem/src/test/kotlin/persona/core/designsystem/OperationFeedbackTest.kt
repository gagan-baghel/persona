package persona.core.designsystem

import persona.core.contracts.api.ConnectionState
import persona.core.domain.FailureAction
import persona.core.hub.HubError
import persona.core.hub.HubFailure
import kotlinx.coroutines.*
import kotlinx.coroutines.flow.*
import kotlinx.coroutines.test.*
import org.junit.Assert.*
import org.junit.Test

@OptIn(ExperimentalCoroutinesApi::class)
class OperationFeedbackTest {
    @Test fun knowledgeCodesOverrideServerWordingAndKeepDiagnosticsOutOfFeedback() {
        for ((code, resource, action) in listOf(
            Triple("kb_disabled", R.string.designsystem_knowledge_disabled, FailureAction.None),
            Triple("kb_unavailable", R.string.designsystem_knowledge_unavailable, FailureAction.Retry),
            Triple("kb_read_only", R.string.designsystem_knowledge_read_only, FailureAction.None),
        )) {
            val error = HubFailure(HubError.Server, "Request failed: private diagnostic", status = 503, code = code,
                retryable = true, requestId = "request-1")
            val feedback = operationFeedback(error)
            assertEquals(UiText.Res(resource), feedback.text)
            assertEquals(feedback.text, failureReasonText(error))
            assertEquals(action, feedback.action)
            assertFalse(feedback.offline)
            assertNull(feedback.hubWords)
            assertTrue(failureDetail(error).contains("Request: request-1"))
        }
        val internal = HubFailure(HubError.Server, "private internal exception", status = 503, code = "internal", requestId = "request-1")
        assertEquals(operationFeedback(internal).text, failureReasonText(internal))
        assertFalse(failureDetail(internal).contains("private internal exception"))
        assertTrue(failureDetail(internal).contains("HTTP 503"))
    }

    @Test fun launcherRetryCapabilityLossUsesWebWordingWithoutLeakingTheInternalError() {
        val error = persona.core.contracts.api.LauncherRetryUnsupportedException()
        val feedback = operationFeedback(error)

        assertEquals(UiText.Res(R.string.designsystem_retry_launcher_unsupported), feedback.text)
        assertEquals(FailureAction.None, feedback.action)
        assertEquals(feedback.text, failureReasonText(error))
    }

    @Test fun codeOverridesWordingAndOfflineNoticesAreLimitedPerKind() = runTest {
        val input = HubFailure(HubError.Server, "超时失败", code = "input_draft", delivered = "none", retryable = true)
        val changed = HubFailure(HubError.Server, "完全不同的文字", code = "input_draft", delivered = "none", retryable = true)
        assertEquals(operationFeedback(input), operationFeedback(changed))
        assertEquals(FailureAction.OpenTerminal, operationFeedback(input).action)
        assertEquals(FailureAction.None, operationFeedback(HubFailure(HubError.Server, retryable = false)).action)
        var now = 0L
        val gate = FeedbackGate({ ConnectionState.WaitingForNetwork }, { now }, localize = { it.toString() })
        val observed = mutableListOf<String>()
        backgroundScope.launch(UnconfinedTestDispatcher(testScheduler)) { gate.messages.toList(observed) }
        val offline = HubFailure(HubError.NoNetwork)
        gate.failure(offline, true)
        runCurrent()
        gate.failure(input, true)
        runCurrent()
        gate.failure(offline, true)
        gate.failure(changed, true)
        runCurrent()
        assertEquals(2, observed.size)
        now = 4_000
        gate.failure(offline, true)
        runCurrent()
        assertEquals(3, observed.size)
        gate.failure(CancellationException(), true)
        gate.failure(input, false)
        runCurrent()
        assertEquals(3, observed.size)
    }

    /** A 502 node_unreachable is the computer, not the hub (docs/assistant/onboarding.md 4.4); the hub's own words are kept. */
    @Test fun codedRefusalsNameTheStep() {
        // The hub does not word node_unreachable: its error is transport detail, never shown.
        val offline = HubFailure(HubError.Server, "rpc: connection closed", status = 502, code = "node_unreachable", retryable = true)
        val feedback = operationFeedback(offline)
        assertEquals(FailureAction.WakeComputer, feedback.action)
        assertEquals(UiText.Res(R.string.designsystem_feedback_computer_offline), feedback.text)
        assertNull(feedback.hubWords)
        val restarting = operationFeedback(HubFailure(HubError.Server, "assistant offline", status = 503, code = "assistant_offline", retryable = true))
        assertEquals(UiText.Res(R.string.designsystem_feedback_assistant_restarting), restarting.text)
        assertNull(restarting.hubWords)
        // The ones it words (apierr.codeActions) keep its sentence, in the request's language.
        val missing = operationFeedback(HubFailure(HubError.Server, "Claude Code is not installed on Laptop.", status = 409, code = "claude_missing", retryable = false))
        assertEquals("Claude Code is not installed on Laptop.", missing.hubWords)
        assertEquals(UiText.Res(R.string.designsystem_feedback_claude_missing), missing.text)
        assertEquals(ReadinessActionId.WakeComputer, feedback.action.readinessAction())
        val noMachine = operationFeedback(HubFailure(HubError.Server, "HTTP 409", status = 409, code = "no_machine", retryable = false))
        assertEquals(FailureAction.AddComputer, noMachine.action)
        assertEquals(R.string.designsystem_readiness_action_add_computer, noMachine.actionLabelRes)
        assertEquals(UiText.Res(R.string.designsystem_feedback_no_machine), noMachine.text)
        assertNull(noMachine.hubWords)
    }

    /** A provider outside the computer's scope: the hub's own sentence names the provider and the computer, so it is shown. */
    @Test fun aProviderOutOfScopeShowsTheHubsWords() {
        val words = "“jv_gw” is not set to run on Laptop."
        val feedback = operationFeedback(HubFailure(HubError.Server, words, status = 409, code = "launcher_out_of_scope", retryable = false))
        assertEquals(UiText.Plain(words), feedback.text)
        assertEquals(FailureAction.EditProvider, feedback.action)
        // Without words (an older hub, a bare status) the app says it.
        val bare = operationFeedback(HubFailure(HubError.Server, "HTTP 409", status = 409, code = "launcher_own_service", retryable = false))
        assertEquals(UiText.Res(R.string.designsystem_feedback_provider_out_of_scope), bare.text)
    }

    @Test fun hubUserMessageOverridesGeneric5xxAndKeepsStatusAndRequestIdAsDetails() {
        val um = "Studio couldn’t complete this request. Check the Agent or terminal on Studio, then try again."
        val withReq = HubFailure(
            HubError.Server, "Request failed", status = 502, code = "internal", retryable = true,
            requestId = "84907326", userMessage = um, machineName = "Studio",
        )
        val feedback = operationFeedback(withReq)
        assertEquals(UiText.Plain("$um (HTTP 502, 84907326)"), feedback.text)
        assertEquals(UiText.Plain("$um (HTTP 502, 84907326)"), failureReasonText(withReq))
        assertEquals(FailureAction.Retry, feedback.action)
        assertTrue(failureDetail(withReq).contains(um))
        assertTrue(failureDetail(withReq).contains("HTTP 502"))
        assertTrue(failureDetail(withReq).contains("Request: 84907326"))

        val noReq = HubFailure(
            HubError.Server, "rpc: closed", status = 503, code = "node_unreachable", retryable = true,
            delivered = "none", userMessage = "Studio is offline.", machineName = "Studio",
        )
        val offlineFeedback = operationFeedback(noReq)
        assertEquals(UiText.Plain("Studio is offline. (HTTP 503)"), offlineFeedback.text)
        assertEquals(FailureAction.WakeComputer, offlineFeedback.action)

        val reconnectingMsg = "The connection to Studio just dropped and is reconnecting, so this request wasn’t sent. Wait a few seconds and try again."
        val reconnecting = HubFailure(
            HubError.Server, "reconnecting", status = 503, code = "node_reconnecting", retryable = true,
            delivered = "none", requestId = "84907326", userMessage = reconnectingMsg, machineName = "Studio",
        )
        val reconnectingFeedback = operationFeedback(reconnecting)
        assertEquals(UiText.Plain("$reconnectingMsg (HTTP 503, 84907326)"), reconnectingFeedback.text)
        assertEquals(FailureAction.Retry, reconnectingFeedback.action)

        val mode409 = HubFailure(
            HubError.Server, "This agent isn’t running.", status = 409, code = "modes_not_running",
            retryable = false, delivered = "none",
            userMessage = "This Agent on Studio has exited. Resume it first, then switch its permission mode.",
            machineName = "Studio",
        )
        assertEquals(
            UiText.Plain("This Agent on Studio has exited. Resume it first, then switch its permission mode."),
            operationFeedback(mode409).text,
        )
    }

    @Test fun planOverlapKeepsLocalizedHubWords() {
        val words = "This work is already covered by “Fix parser edge cases”."
        val failure = HubFailure(
            HubError.Server,
            words,
            status = 409,
            code = "plan_overlap",
            retryable = false,
            todoId = "todo_existing_1",
            todoTitle = "Fix parser edge cases",
            todoUrl = "https://hub.example.com/todos/todo_existing_1",
        )
        val feedback = operationFeedback(failure)
        assertEquals(UiText.Plain(words), feedback.text)
        assertEquals(FailureAction.None, feedback.action)

        // userMessage still wins over plan_overlap and ProviderScopeCodes.
        val overlapWithUserMsg = HubFailure(
            HubError.Server, words, status = 409, code = "plan_overlap", retryable = false,
            userMessage = "Handled by an existing task.",
        )
        assertEquals(UiText.Plain("Handled by an existing task."), operationFeedback(overlapWithUserMsg).text)

        val scopeWithUserMsg = HubFailure(
            HubError.Server, "raw scope message", status = 409, code = "launcher_out_of_scope", retryable = false,
            userMessage = "Switch provider on Studio.",
        )
        assertEquals(UiText.Plain("Switch provider on Studio."), operationFeedback(scopeWithUserMsg).text)
    }

    @Test fun non5xxServerWordedRefusalCodesSurfaceLocalizedServerMessageWithSafeFallbacks() {
        val wordedCases = listOf(
            Triple("busy", "This conversation is busy. Try again in a moment.", true),
            Triple("conversation_busy", "目标对话正忙，请稍后重试。", true),
            Triple("compacting", "Conversation is compacting. Try again shortly.", true),
            Triple("handoff_target_unavailable", "目标会话已不可用，未转交。", false),
        )
        for ((code, message, retryable) in wordedCases) {
            val failure = HubFailure(HubError.Server, message, status = 409, code = code, retryable = retryable, delivered = "none")
            val feedback = operationFeedback(failure)
            assertEquals(code, UiText.Plain(message), feedback.text)
            assertEquals(code, if (retryable) FailureAction.Retry else FailureAction.None, feedback.action)

            // userMessage always has highest priority over failure.message.
            val withUserMessage = HubFailure(
                HubError.Server, message, status = 409, code = code, retryable = retryable, delivered = "none",
                userMessage = "Studio is busy handling another turn.",
            )
            assertEquals(UiText.Plain("Studio is busy handling another turn."), operationFeedback(withUserMessage).text)

            // Blank or generic HTTP status message falls back cleanly to generic localized copy.
            val blank = HubFailure(HubError.Server, "   ", status = 409, code = code, retryable = retryable, delivered = "none")
            val expectedFallback = if (retryable) R.string.designsystem_feedback_failed_retry else R.string.designsystem_feedback_failed
            assertEquals(UiText.Res(expectedFallback), operationFeedback(blank).text)

            val httpFallback = HubFailure(HubError.Server, "HTTP 409", status = 409, code = code, retryable = retryable, delivered = "none")
            assertEquals(UiText.Res(expectedFallback), operationFeedback(httpFallback).text)

            // 5xx status must NEVER leak raw server message even if carrying one of these codes.
            val server5xx = HubFailure(HubError.Server, "raw 5xx diagnostic", status = 502, code = code, retryable = retryable, delivered = "none")
            assertEquals(UiText.Res(expectedFallback), operationFeedback(server5xx).text)
        }

        // Delivery evidence (delivered == "unknown") takes precedence over server-worded busy refusal.
        val busyUnknown = HubFailure(
            HubError.Server, "Agent is busy right now.", status = 409, code = "busy",
            retryable = true, delivered = "unknown",
        )
        val busyUnknownFeedback = operationFeedback(busyUnknown)
        assertEquals(UiText.Res(R.string.designsystem_feedback_unknown), busyUnknownFeedback.text)
        assertEquals(FailureAction.Verify, busyUnknownFeedback.action)

        // Auth/pairing failures (401 PairingExpired) take precedence even if code is "busy".
        val authBusy = HubFailure(
            HubError.PairingExpired, "Busy while token expired", status = 401, code = "busy",
            retryable = false, delivered = "none",
        )
        val authBusyFeedback = operationFeedback(authBusy)
        assertEquals(UiText.Res(R.string.designsystem_feedback_pairing_expired), authBusyFeedback.text)
        assertEquals(FailureAction.PairAgain, authBusyFeedback.action)
    }

    @Test fun nodeReconnectingAndAssistantInDoubtUseLocalizedCopyWithoutLeakingRaw5xxErrors() {
        val reconnecting = HubFailure(
            HubError.Server, "rpc: transport closed while reconnecting", status = 503, code = "node_reconnecting",
            retryable = true, delivered = "none",
        )
        val reconnectingFeedback = operationFeedback(reconnecting)
        assertEquals(UiText.Res(R.string.designsystem_feedback_computer_reconnecting), reconnectingFeedback.text)
        assertEquals(FailureAction.Retry, reconnectingFeedback.action)

        val inDoubt = HubFailure(
            HubError.Server, "rpc: deadline exceeded after write", status = 502, code = "assistant_in_doubt",
            retryable = false, delivered = "unknown",
        )
        val inDoubtFeedback = operationFeedback(inDoubt)
        assertEquals(UiText.Res(R.string.designsystem_feedback_unknown), inDoubtFeedback.text)
        assertEquals(FailureAction.Verify, inDoubtFeedback.action)

        val inDoubtNoDelivered = HubFailure(
            HubError.Server, "rpc: unknown outcome", status = 502, code = "assistant_in_doubt",
            retryable = true, delivered = null,
        )
        assertEquals(UiText.Res(R.string.designsystem_feedback_unknown), operationFeedback(inDoubtNoDelivered).text)
        assertEquals(FailureAction.Verify, operationFeedback(inDoubtNoDelivered).action)

        val inDoubtWithUserMessage = HubFailure(
            HubError.Server, "rpc: unknown outcome", status = 502, code = "assistant_in_doubt",
            retryable = false, delivered = "unknown", requestId = "req-9",
            userMessage = "Studio may have already started this handoff. Check the conversation first.",
        )
        assertEquals(
            UiText.Plain("Studio may have already started this handoff. Check the conversation first. (HTTP 502, req-9)"),
            operationFeedback(inDoubtWithUserMessage).text,
        )
        assertEquals(FailureAction.Verify, operationFeedback(inDoubtWithUserMessage).action)
    }

    @Test fun sessionReviewRefusalCodesSurfaceServerMessageAcrossLocalesWhile5xxFallsBackSafely() {
        val reviewRefusals = listOf(
            "read_only_unsupported" to "Current reviewer does not support read-only mode.",
            "read_only_unsupported" to "当前评审器不支持只读模式。",
            "read_only_unsupported" to "現在のレビュアーは読み取り専用モードに対応していません。",
            "session_busy" to "会话正忙，请等待当前轮次结束。",
            "review_running" to "独立评审正在运行中。",
            "no_change" to "当前没有新的变更可评审。",
            "not_supported" to "This session does not support independent review.",
            "no_session" to "未找到目标会话。",
            "session_review_send_failed" to "发送评审结果失败，请稍后重试。",
        )
        for ((code, message) in reviewRefusals) {
            val failure = HubFailure(
                HubError.Server,
                message,
                status = 409,
                code = code,
                retryable = false,
                delivered = "none",
            )
            assertEquals(code, UiText.Plain(message), operationFeedback(failure).text)

            val server5xx = HubFailure(
                HubError.Server,
                "internal stack trace",
                status = 502,
                code = code,
                retryable = true,
                delivered = "none",
            )
            assertEquals(
                UiText.Res(R.string.designsystem_feedback_failed_retry),
                operationFeedback(server5xx).text,
            )
        }
    }
}
