package persona.feature.agents.taskskernel

import android.graphics.Bitmap
import androidx.activity.ComponentActivity
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertTextContains
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onRoot
import androidx.compose.ui.test.performClick
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.io.File
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.serialization.json.JsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.Hello
import persona.core.contracts.ServerEvent
import persona.core.contracts.Todo
import persona.core.contracts.TodoAsk
import persona.core.contracts.TodoSendStateEvent
import persona.core.contracts.api.ConditionalTaskRead
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.CoreTaskAccept
import persona.core.contracts.api.CoreTaskAcceptance
import persona.core.contracts.api.CoreTaskBlocker
import persona.core.contracts.api.CoreTaskContent
import persona.core.contracts.api.CoreTaskCreate
import persona.core.contracts.api.CoreTaskDetail
import persona.core.contracts.api.CoreTaskDetailRow
import persona.core.contracts.api.CoreTaskDoneCheck
import persona.core.contracts.api.CoreTaskGate
import persona.core.contracts.api.CoreTaskPatch
import persona.core.contracts.api.CoreTaskQuery
import persona.core.contracts.api.CoreTaskRetry
import persona.core.contracts.api.CoreTaskTimeline
import persona.core.contracts.api.CoreTaskValidators
import persona.core.contracts.api.CoreTaskWrite
import persona.core.contracts.api.CoreTasksApi
import persona.core.contracts.api.HubCodedFailure
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.SocketHello
import persona.core.contracts.api.TaskAddress
import persona.core.contracts.api.TaskRevision
import persona.core.contracts.api.TodoAnswerDeliveryStatus
import persona.core.contracts.generated.CoreTaskPhase
import persona.core.contracts.generated.TaskID
import persona.core.contracts.generated.TaskList
import persona.core.contracts.generated.TaskListCounts
import persona.core.contracts.generated.TaskManagerID
import persona.core.contracts.generated.TaskPageCursor
import persona.core.contracts.generated.TaskSummary
import persona.core.contracts.generated.TaskTitle
import persona.core.contracts.generated.TodoAskAnswer
import persona.core.contracts.generated.TodoAskAnswered
import persona.core.contracts.generated.TodoAskOutcome
import persona.core.contracts.generated.TodoBlockerID
import persona.core.contracts.generated.TodoDecisionOption
import persona.core.designsystem.JCard
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.RecordedAnswerDeliveryBanner
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens

/**
 * Robolectric Compose UI verification and 360dp visual regression shots for #25446:
 * - `delivered: "pending"` shows neutral recorded-delivering state (never delivered or failed).
 * - `todo_send_state` settles `unknown -> delivered` and `unknown -> failed` (recorded + Send again).
 * - `423`/`409` `recorded: true` shows recorded-not-reached with readable reason and **Send again** retry.
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h800dp-xhdpi")
class RecordedAnswerDeliveryUiTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private class CodedRefusal(
        override val message: String,
        override val status: Int,
        override val code: String,
        override val delivered: String = "none",
        override val recorded: Boolean = true,
        override val dialog: String? = null,
    ) : Exception(message), HubCodedFailure

    @Test fun pendingAnswerSettlesOnTodoSendStateToDeliveredAndRefusedWithSendAgain() {
        val manager = TaskManagerID("assistant")
        val taskId = TaskID("todo-kyoto")
        val address = TaskAddress(manager, taskId)
        val askedAt = "2026-12-10T09:00:00Z"
        val ask = TodoAsk(
            outcome = "decide",
            verdict = "Which ryokan should we book?",
            question = "Which ryokan should we book?",
            askedAt = askedAt,
            recommend = "Ryokan Hanami",
            options = listOf(TodoDecisionOption(label = "Ryokan Hanami"), TodoDecisionOption(label = "Kaede")),
        )
        val events = MutableSharedFlow<ServerEvent>(extraBufferCapacity = 16)
        val hello = MutableStateFlow<SocketHello?>(SocketHello(1L, Hello(hubId = "hub", todoSendState = 1)))
        val connection = object : HubConnection {
            override val state = MutableStateFlow<ConnectionState>(ConnectionState.Online)
            override val currentHello = hello
            override val events = events
            override fun reconnect() = Unit
            override fun send(message: JsonObject) = true
        }
        val sentOpIds = mutableListOf<String>()
        var callCount = 0
        val api = FakeCoreApi(
            address = address,
            askProvider = { ask },
            onAnswerAsk = { _, askId, _, opId ->
                sentOpIds += opId
                callCount++
                TodoAskAnswered(
                    ask = askId,
                    outcome = TodoAskOutcome.ANSWERED,
                    delivered = if (callCount == 1) "pending" else "pending",
                    deliveryRef = "ref-$callCount",
                )
            },
        )
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)
        val controller = CoreTasksController(
            manager = manager,
            api = api,
            canWrite = true,
            connection = connection,
            scope = scope,
        )
        val overlays = CoreTaskDetailOverlayState()
        var actionError by mutableStateOf<String?>(null)

        try {
            rule.setContent {
                PersonaTheme(darkTheme = false, reduceMotion = true) {
                    CoreTaskAskCardHost(
                        address = address,
                        controller = controller,
                        ask = ask,
                        agents = emptyList(),
                        reviewAt = askedAt,
                        isDecisionAsk = true,
                        canWrite = true,
                        busy = false,
                        overlays = overlays,
                        acceptedToast = "Accepted",
                        fallbackError = "Failed",
                        onActionError = { actionError = it },
                        onAnsweredFeedback = { _, _, _ -> },
                        onDismissDecision = {},
                        onOpenTerminal = null,
                    )
                }
            }
            rule.waitForIdle()

            // Choose Ryokan Hanami -> 200 delivered: "pending" -> shows pending banner, no error.
            rule.onNodeWithTag("core-detail-ask-option-0").assertIsDisplayed().performClick()
            rule.waitUntil(5_000) { sentOpIds.size == 1 }
            rule.waitForIdle()
            assertEquals(null, actionError)
            rule.onNodeWithTag("core-detail-ask-delivery-pending").assertIsDisplayed()
            rule.onNodeWithTag("core-detail-ask-delivery-status-text")
                .assertTextContains("Ryokan Hanami", substring = true)

            // todo_send_state unknown keeps Pending.
            rule.runOnIdle {
                events.tryEmit(
                    TodoSendStateEvent(
                        todoId = taskId.raw,
                        clientOpId = sentOpIds.first().lowercase(),
                        state = "unknown",
                        at = "2026-12-10T09:00:01Z",
                        socketGeneration = 1L,
                    ),
                )
            }
            rule.waitForIdle()
            rule.onNodeWithTag("core-detail-ask-delivery-pending").assertIsDisplayed()

            // todo_send_state failed transitions Pending -> RecordedRefused with Send again button!
            rule.runOnIdle {
                events.tryEmit(
                    TodoSendStateEvent(
                        todoId = taskId.raw,
                        clientOpId = sentOpIds.first().lowercase(),
                        state = "failed",
                        at = "2026-12-10T09:00:03Z",
                        socketGeneration = 1L,
                    ),
                )
            }
            rule.waitForIdle()
            rule.onNodeWithTag("core-detail-ask-blocked-section").assertIsDisplayed()
            rule.onNodeWithTag("core-detail-ask-blocked-send-again").assertIsDisplayed().performClick()
            rule.waitUntil(5_000) { sentOpIds.size == 2 }
            rule.waitForIdle()
            rule.onNodeWithTag("core-detail-ask-delivery-pending").assertIsDisplayed()

            // todo_send_state delivered settles second attempt -> Delivered banner!
            rule.runOnIdle {
                events.tryEmit(
                    TodoSendStateEvent(
                        todoId = taskId.raw,
                        clientOpId = sentOpIds.last().lowercase(),
                        state = "delivered",
                        at = "2026-12-10T09:00:06Z",
                        socketGeneration = 1L,
                    ),
                )
            }
            rule.waitForIdle()
            rule.onNodeWithTag("core-detail-ask-delivery-delivered").assertIsDisplayed()
        } finally {
            scope.cancel()
        }
    }

    @Test fun refusal423RecordedTrueWithInputDraftShowsReasonAndSendAgainWithoutErrorBanner() {
        val manager = TaskManagerID("assistant")
        val taskId = TaskID("todo-kyoto")
        val address = TaskAddress(manager, taskId)
        val askedAt = "2026-12-10T09:00:00Z"
        val ask = TodoAsk(
            outcome = "decide",
            verdict = "Which ryokan should we book?",
            question = "Which ryokan should we book?",
            askedAt = askedAt,
            recommend = "Ryokan Hanami",
            options = listOf(TodoDecisionOption(label = "Ryokan Hanami"), TodoDecisionOption(label = "Kaede")),
        )
        var attempts = 0
        val api = FakeCoreApi(
            address = address,
            askProvider = { ask },
            onAnswerAsk = { _, askId, _, _ ->
                attempts++
                if (attempts == 1) {
                    throw CodedRefusal(
                        message = "Unsent draft in input box",
                        status = 423,
                        code = "input_draft",
                    )
                }
                TodoAskAnswered(ask = askId, outcome = TodoAskOutcome.ANSWERED)
            },
        )
        val controller = CoreTasksController(manager = manager, api = api, canWrite = true)
        val overlays = CoreTaskDetailOverlayState()
        var actionError by mutableStateOf<String?>(null)

        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true) {
                CoreTaskAskCardHost(
                    address = address,
                    controller = controller,
                    ask = ask,
                    agents = emptyList(),
                    reviewAt = askedAt,
                    isDecisionAsk = true,
                    canWrite = true,
                    busy = false,
                    overlays = overlays,
                    acceptedToast = "Accepted",
                    fallbackError = "Failed",
                    onActionError = { actionError = it },
                    onAnsweredFeedback = { _, _, _ -> },
                    onDismissDecision = {},
                    onOpenTerminal = null,
                )
            }
        }
        rule.waitForIdle()

        rule.onNodeWithTag("core-detail-ask-option-0").performClick()
        rule.waitUntil(5_000) { attempts == 1 }
        rule.waitForIdle()
        assertEquals("recorded:true must never surface as generic actionError", null, actionError)
        rule.onNodeWithTag("core-detail-ask-blocked-section").assertIsDisplayed()
        rule.onNodeWithTag("core-detail-ask-blocked-reason").assertTextContains("Unsent draft in input box", substring = true)

        // Tap Send again -> retries same round and settles Delivered.
        rule.onNodeWithTag("core-detail-ask-blocked-send-again").assertIsDisplayed().performClick()
        rule.waitUntil(5_000) { attempts == 2 }
        rule.waitForIdle()
        rule.onNodeWithTag("core-detail-ask-delivery-delivered").assertIsDisplayed()
    }

    @Test fun recordedDeliveryCardResendsExactCustomAskIdAndTextPayloadWithoutHardcoding() {
        val manager = TaskManagerID("assistant")
        val taskId = TaskID("todo-custom-step")
        val address = TaskAddress(manager, taskId)
        val round = "2026-12-10T09:00:00Z"
        val customAskId = "step:deploy@$round"
        val events = MutableSharedFlow<ServerEvent>(extraBufferCapacity = 16)
        val hello = MutableStateFlow<SocketHello?>(SocketHello(1L, Hello(hubId = "hub", todoSendState = 1)))
        val connection = object : HubConnection {
            override val state = MutableStateFlow<ConnectionState>(ConnectionState.Online)
            override val currentHello = hello
            override val events = events
            override fun reconnect() = Unit
            override fun send(message: JsonObject) = true
        }
        val recordedCalls = mutableListOf<Triple<String, TodoAskAnswer, String>>()
        val api = FakeCoreApi(
            address = address,
            askProvider = { null },
            onAnswerAsk = { _, askId, input, opId ->
                recordedCalls += Triple(askId, input, opId)
                TodoAskAnswered(
                    ask = askId,
                    outcome = TodoAskOutcome.ANSWERED,
                    delivered = if (recordedCalls.size == 1) "pending" else "agent",
                    deliveryRef = "ref-${recordedCalls.size}",
                )
            },
        )
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)
        val controller = CoreTasksController(manager, api, canWrite = true, connection = connection, scope = scope)

        try {
            // Submit a free-text answer on a custom non-decision ask id.
            kotlinx.coroutines.runBlocking {
                controller.answerAsk(
                    address = address,
                    askId = customAskId,
                    input = TodoAskAnswer(text = "Ship it now"),
                    round = round,
                ).getOrThrow()
            }
            val firstOpId = recordedCalls.single().third.lowercase()
            // Settle to failed so CoreTaskRecordedDeliveryCard shows Send again.
            events.tryEmit(TodoSendStateEvent(taskId.raw, firstOpId, "failed", "2026-12-10T09:00:02Z", socketGeneration = 1L))
            val record = controller.deliveryFor(taskId, round)!!
            assertEquals(TodoAnswerDeliveryStatus.RecordedRefused, record.status)

            rule.setContent {
                PersonaTheme(darkTheme = false, reduceMotion = true) {
                    CoreTaskRecordedDeliveryCard(
                        address = address,
                        controller = controller,
                        record = record,
                        agents = emptyList(),
                        canWrite = true,
                        busy = false,
                        acceptedToast = "Accepted",
                        fallbackError = "Failed",
                        onActionError = {},
                        onOpenTerminal = null,
                    )
                }
            }
            rule.waitForIdle()

            // Tap Send again -> must resend exact customAskId and TodoAskAnswer(text = "Ship it now")!
            rule.onNodeWithTag("core-detail-delivery-send-again").assertIsDisplayed().performClick()
            rule.waitUntil(5_000) { recordedCalls.size == 2 }
            val resent = recordedCalls.last()
            assertEquals(customAskId, resent.first)
            assertEquals(null, resent.second.option)
            assertEquals("Ship it now", resent.second.text)
            assertTrue(resent.third != recordedCalls.first().third)
        } finally {
            scope.cancel()
        }
    }

    @Test fun effectiveDeliveryForNeverCrossReadsOlderRoundOrEmptyRoundAndUndoDoesNotOverwriteRetry() {
        val manager = TaskManagerID("assistant")
        val taskId = TaskID("todo-rounds")
        val address = TaskAddress(manager, taskId)
        val round1 = "2026-12-10T09:00:00Z"
        val round2 = "2026-12-10T10:00:00Z"
        val recordedCalls = mutableListOf<Pair<String, TodoAskAnswer>>()
        val api = FakeCoreApi(
            address = address,
            askProvider = { null },
            onAnswerAsk = { _, askId, input, _ ->
                recordedCalls += askId to input
                if (askId == "todo:decision@$round1" && recordedCalls.size == 1) {
                    throw CodedRefusal(
                        message = "Dialog open",
                        status = 423,
                        code = "dialog_open",
                        delivered = "none",
                        recorded = true,
                        dialog = "Trust?",
                    )
                }
                TodoAskAnswered(ask = askId, outcome = TodoAskOutcome.ANSWERED, delivered = "agent")
            },
        )
        val controller = CoreTasksController(manager, api, canWrite = true)

        // Round 1 fails with 423 recorded:true -> RecordedRefused stored under round1.
        val firstErr = kotlinx.coroutines.runBlocking {
            controller.answerAsk(address, "todo:decision@$round1", TodoAskAnswer(response = "decide_yourself"), round = round1)
        }.exceptionOrNull()
        assertTrue(firstErr is CodedRefusal)
        assertEquals(TodoAnswerDeliveryStatus.RecordedRefused, controller.deliveryFor(taskId, round1)?.status)

        // Round 2 (not tracked yet) and empty round "" must NEVER read round 1's RecordedRefused!
        assertEquals(null, controller.deliveryFor(taskId, round2))
        assertEquals(null, controller.deliveryFor(taskId, ""))
        assertEquals(
            persona.core.contracts.api.TaskAnswerDelivery.Delivered,
            controller.effectiveDeliveryFor(taskId, round2, persona.core.contracts.api.TaskAnswerDelivery.Delivered),
        )
        assertEquals(
            persona.core.contracts.api.TaskAnswerDelivery.Delivered,
            controller.effectiveDeliveryFor(taskId, "", persona.core.contracts.api.TaskAnswerDelivery.Delivered),
        )
        // Null round explicitly requests latest record for the task.
        assertEquals(TodoAnswerDeliveryStatus.RecordedRefused, controller.deliveryFor(taskId, null)?.status)

        // An UNDO call on round1 must NOT overwrite the stored retry payload ("decide_yourself").
        val resentDelivery = kotlinx.coroutines.runBlocking {
            val _ = controller.answerAsk(
                address,
                "todo:decision@$round1",
                TodoAskAnswer(outcome = persona.core.contracts.generated.TodoAskAnswerOutcome.UNDO, receipt = "r1"),
                round = round1,
            ).getOrThrow()
            controller.resendRecordedDelivery(address, round1)!!.getOrThrow()
        }
        assertEquals(persona.core.contracts.api.TaskAnswerDelivery.Delivered, resentDelivery)
        assertEquals("decide_yourself", recordedCalls.last().second.response)
        assertEquals(null, recordedCalls.last().second.outcome)
    }

    @Test
    @Config(sdk = [35], qualifiers = "en-w360dp-h800dp-xhdpi")
    fun capture360dpLightAndDarkEnShots() = captureLocaleShots("en")

    @Test
    @Config(sdk = [35], qualifiers = "zh-rCN-w360dp-h800dp-xhdpi")
    fun capture360dpLightAndDarkZhShots() = captureLocaleShots("zh")

    @Test
    @Config(sdk = [35], qualifiers = "ja-w360dp-h800dp-xhdpi")
    fun capture360dpLightAndDarkJaShots() = captureLocaleShots("ja")

    private fun captureLocaleShots(lang: String) {
        val shotsDir = System.getProperty("persona.recorded.shots")
            ?: System.getenv("PERSONA_RECORDED_SHOTS")
            ?: return
        val dir = File(shotsDir).also { it.mkdirs() }
        var dark by mutableStateOf(false)
        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true) {
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .background(PersonaTheme.palette.background)
                        .padding(Tokens.Space.m),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
                ) {
                    JCard(status = Status.Working, modifier = Modifier.fillMaxWidth()) {
                        RecordedAnswerDeliveryBanner(
                            status = TodoAnswerDeliveryStatus.Pending,
                            chosen = "Ryokan Hanami",
                            testTagPrefix = "shot-pending",
                        )
                    }
                    JCard(status = Status.NeedsYou, modifier = Modifier.fillMaxWidth()) {
                        RecordedAnswerDeliveryBanner(
                            status = TodoAnswerDeliveryStatus.RecordedRefused,
                            chosen = "Ryokan Hanami",
                            reason = "Unsent draft in input box",
                            onSendAgain = {},
                            onOpenTerminal = {},
                            onDontHandle = {},
                            testTagPrefix = "shot-refused",
                        )
                    }
                    JCard(modifier = Modifier.fillMaxWidth()) {
                        RecordedAnswerDeliveryBanner(
                            status = TodoAnswerDeliveryStatus.Delivered,
                            chosen = "Ryokan Hanami",
                            testTagPrefix = "shot-delivered",
                        )
                    }
                    JCard(modifier = Modifier.fillMaxWidth()) {
                        RecordedAnswerDeliveryBanner(
                            status = TodoAnswerDeliveryStatus.RecordedForSupervisor,
                            testTagPrefix = "shot-supervisor",
                        )
                    }
                }
            }
        }
        for (isDark in listOf(false, true)) {
            rule.runOnIdle { dark = isDark }
            rule.waitForIdle()
            val bmp = rule.onRoot().captureToImage().asAndroidBitmap()
            val file = File(dir, "recorded-answer-360dp-$lang-${if (isDark) "dark" else "light"}.png")
            file.outputStream().use {
                assertTrue(bmp.compress(Bitmap.CompressFormat.PNG, 100, it))
            }
        }
    }

    private class FakeCoreApi(
        private val address: TaskAddress,
        private val askProvider: () -> TodoAsk?,
        private val onAnswerAsk: suspend (TaskAddress, String, TodoAskAnswer, String) -> TodoAskAnswered,
    ) : CoreTasksApi {
        private val summary = TaskSummary(
            id = address.id,
            manager = address.manager,
            title = TaskTitle("Book Kyoto ryokan"),
            phase = CoreTaskPhase.NeedsYou,
            updatedAt = "2026-12-10T09:00:00Z",
        )

        override suspend fun list(
            manager: TaskManagerID,
            query: CoreTaskQuery,
            cursor: TaskPageCursor?,
            ifNoneMatch: String?,
        ) = ConditionalTaskRead.Updated(
            TaskList(tasks = listOf(summary), counts = TaskListCounts(1, 0, 1)),
            CoreTaskValidators(etag = null, revision = TaskRevision("rev-1")),
        )

        override suspend fun revision(manager: TaskManagerID, ifNoneMatch: TaskRevision?) =
            ConditionalTaskRead.Updated(TaskRevision("rev-1"), CoreTaskValidators(null, TaskRevision("rev-1")))

        override suspend fun detail(address: TaskAddress): CoreTaskDetail = CoreTaskDetail(
            task = CoreTaskDetailRow(
                summary = summary,
                content = CoreTaskContent(
                    notes = "",
                    createdAt = "2026-12-10T08:00:00Z",
                    quiet = false,
                    ask = askProvider(),
                ),
            ),
            criteria = emptyList(),
            rounds = emptyList(),
            decisions = emptyList(),
        )

        override suspend fun timeline(address: TaskAddress) = CoreTaskTimeline(
            id = address.id,
            manager = address.manager,
            events = emptyList(),
        )
        override suspend fun image(address: TaskAddress, imageId: String) = ByteArray(0)
        override suspend fun create(manager: TaskManagerID, input: CoreTaskCreate, operationId: String): CoreTaskWrite = error("unused")
        override suspend fun patch(address: TaskAddress, input: CoreTaskPatch): CoreTaskWrite = error("unused")
        override suspend fun delete(address: TaskAddress) = Unit
        override suspend fun setSeen(address: TaskAddress, seen: Boolean): CoreTaskWrite = error("unused")
        override suspend fun setQuiet(address: TaskAddress, quiet: Boolean): CoreTaskWrite = error("unused")
        override suspend fun accept(address: TaskAddress, input: CoreTaskAccept) = CoreTaskAcceptance(ok = true)
        override suspend fun doneCheck(address: TaskAddress, apply: Boolean): CoreTaskDoneCheck = error("unused")
        override suspend fun retry(address: TaskAddress, input: CoreTaskRetry): Todo = error("unused")
        override suspend fun blockers(address: TaskAddress) = emptyList<CoreTaskGate>()
        override suspend fun addBlocker(address: TaskAddress, blocker: CoreTaskBlocker): CoreTaskGate = error("unused")
        override suspend fun satisfyBlocker(address: TaskAddress, blockerId: TodoBlockerID) = Unit
        override suspend fun removeBlocker(address: TaskAddress, blockerId: TodoBlockerID) = Unit
        override suspend fun answerAsk(
            address: TaskAddress,
            askId: String,
            input: TodoAskAnswer,
            operationId: String,
        ): TodoAskAnswered = onAnswerAsk(address, askId, input, operationId)
    }
}
