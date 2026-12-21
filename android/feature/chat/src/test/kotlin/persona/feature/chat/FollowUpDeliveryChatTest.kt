package persona.feature.chat

import android.content.Context
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.performClick
import androidx.compose.ui.text.input.TextFieldValue
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.flow.MutableStateFlow
import org.junit.Assert.assertEquals
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.ImagePayload
import persona.core.contracts.Interaction
import persona.core.contracts.PendingSwitch
import persona.core.contracts.Resolution
import persona.core.contracts.Session
import persona.core.contracts.SessionCompaction
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AssistantConfig
import persona.core.contracts.api.AssistantConfigUpdate
import persona.core.contracts.api.AssistantManagement
import persona.core.contracts.api.AssistantNotes
import persona.core.contracts.api.ChatComposerService
import persona.core.contracts.api.ChatRepository
import persona.core.contracts.api.ChatSnapshot
import persona.core.contracts.api.ComposerDelivery
import persona.core.contracts.api.InteractionCenter
import persona.core.contracts.api.MemoryFile
import persona.core.contracts.api.MessageSender
import persona.core.contracts.api.OutboxMessage
import persona.core.contracts.api.Run
import persona.core.contracts.api.ScheduledTask
import persona.core.contracts.api.SessionsRepository
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import java.io.File

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h900dp-xhdpi")
class FollowUpDeliveryChatTest {
    @get:Rule val rule = createComposeRule()

    private val context: Context get() = ApplicationProvider.getApplicationContext()

    @Before fun clearCache() {
        FollowUpPreferenceCache.clear()
    }

    private class FakeManagement(
        var config: AssistantConfig,
    ) : AssistantManagement {
        override suspend fun warm() = Unit
        override suspend fun endConversation(session: SessionKey) = Unit
        override suspend fun tasks(): List<ScheduledTask> = emptyList()
        override suspend fun saveTask(task: ScheduledTask): ScheduledTask = task
        override suspend fun deleteTask(id: String) = Unit
        override suspend fun runTask(id: String): SessionKey = error("unused")
        override suspend fun freshTask(id: String): ScheduledTask = error("unused")
        override suspend fun runs(): List<Run> = emptyList()
        override suspend fun notes(): AssistantNotes = AssistantNotes()
        override suspend fun setNotes(text: String) = Unit
        override suspend fun memory(): List<MemoryFile> = emptyList()
        override suspend fun saveMemory(name: String, content: String) = Unit
        override suspend fun deleteMemory(name: String) = Unit
        override suspend fun config(): AssistantConfig = config
        override suspend fun updateConfig(update: AssistantConfigUpdate): AssistantConfig = config
    }

    private class RecordingSender : MessageSender {
        override val outbox = MutableStateFlow<List<OutboxMessage>>(emptyList())
        val sends = mutableListOf<Pair<String, Boolean?>>()

        override suspend fun send(session: SessionKey, text: String, clientMessageId: String, clearDraft: String?) {
            sends += text to null
        }

        override suspend fun send(
            session: SessionKey, text: String, clientMessageId: String, clearDraft: String?,
            launcher: String?, model: String?, via: String?, images: List<ImagePayload>, steer: Boolean?,
        ) {
            sends += text to steer
        }
    }

    private class RecordingComposerService : ChatComposerService {
        override val deliveries = MutableStateFlow<Map<String, ComposerDelivery>>(emptyMap())
        var interrupts = 0
        override suspend fun upload(session: SessionKey, name: String, file: File) = name
        override suspend fun interrupt(session: SessionKey) { interrupts++ }
        override suspend fun retryRefused(clientMessageId: String, clearDraft: Boolean): ComposerDelivery = error("unused")
    }

    private fun simpleRepo(key: SessionKey) = object : ChatRepository {
        private val flow = MutableStateFlow(ChatSnapshot(loading = false, verified = true))
        override fun observe(session: SessionKey) = flow
        override suspend fun loadOlder(session: SessionKey) = Unit
        override suspend fun expandFold(session: SessionKey, fromSeq: Int, toSeq: Int): List<persona.core.contracts.Item> = emptyList()
    }

    private fun simpleSessions(session: MutableStateFlow<List<Session>>) = object : SessionsRepository {
        override val sessions = session
        override val machines = MutableStateFlow(emptyList<persona.core.contracts.Machine>())
        override suspend fun refresh() = Unit
    }

    private fun simpleInteractions(pending: MutableStateFlow<List<Interaction>> = MutableStateFlow(emptyList())) =
        object : InteractionCenter {
            override val pending = pending
            override suspend fun resolve(id: String, resolution: Resolution) = Unit
            override suspend fun refresh() = Unit
        }

    @Test fun busyAgentRespectsQueueSettingWithExplicitSteerFalseAndQueueHint() {
        val key = SessionKey("box", "s1")
        val sessionsFlow = MutableStateFlow(listOf(
            Session(
                machineId = "box",
                sessionId = "s1",
                title = "Claude work",
                status = "working",
                state = "working",
                agent = "claude",
                paneId = "herdr:1",
            ),
        ))
        val management = FakeManagement(AssistantConfig(manager = "assistant", interjectBackground = false))
        val sender = RecordingSender()
        val composerService = RecordingComposerService()
        val composer = ChatComposerState()

        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                ChatScreen(
                    sessionKey = key,
                    repository = simpleRepo(key),
                    sessions = simpleSessions(sessionsFlow),
                    sender = sender,
                    interactions = simpleInteractions(),
                    onBack = {},
                    composerService = composerService,
                    composerState = composer,
                    renderStyle = ChatRenderStyle.Agent,
                    chrome = ChatChromeBindings(assistantManagement = management),
                )
            }
        }
        rule.waitForIdle()

        rule.runOnIdle { composer.value = TextFieldValue("queue this") }
        rule.onNodeWithContentDescription("Send").performClick()
        rule.waitForIdle()
        assertEquals(listOf("queue this" to false), sender.sends)
        assertEquals(0, composerService.interrupts)
    }

    @Test fun busyAgentRespectsSteerSettingWithExplicitSteerTrueWithoutClientInterrupt() {
        val key = SessionKey("box", "s2")
        val sessionsFlow = MutableStateFlow(listOf(
            Session(
                machineId = "box",
                sessionId = "s2",
                title = "Claude steer",
                status = "working",
                state = "working",
                agent = "claude",
                paneId = "herdr:1",
            ),
        ))
        val management = FakeManagement(AssistantConfig(manager = "assistant", interjectBackground = true))
        val sender = RecordingSender()
        val composerService = RecordingComposerService()
        val composer = ChatComposerState()

        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                ChatScreen(
                    sessionKey = key,
                    repository = simpleRepo(key),
                    sessions = simpleSessions(sessionsFlow),
                    sender = sender,
                    interactions = simpleInteractions(),
                    onBack = {},
                    composerService = composerService,
                    composerState = composer,
                    renderStyle = ChatRenderStyle.Agent,
                    chrome = ChatChromeBindings(assistantManagement = management),
                )
            }
        }
        rule.waitForIdle()

        val queueHint = context.getString(R.string.chat_composer_will_queue)
        rule.runOnIdle { composer.value = TextFieldValue("steer now") }
        rule.onAllNodesWithText(queueHint).assertCountEquals(0)
        rule.onNodeWithContentDescription("Send").performClick()
        rule.waitForIdle()
        assertEquals(listOf("steer now" to true), sender.sends)
        assertEquals(0, composerService.interrupts)
    }

    @Test fun safetyGuardsNeverSendSteerTrueEvenWhenSettingEnabled() {
        val key = SessionKey("box", "s3")
        val busy = Session(
            machineId = "box",
            sessionId = "s3",
            title = "Guarded chat",
            status = "working",
            state = "working",
            agent = "claude",
            paneId = "herdr:1",
        )
        val sessionsFlow = MutableStateFlow(listOf(busy))
        val management = FakeManagement(AssistantConfig(manager = "assistant", interjectBackground = true))
        val sender = RecordingSender()
        val composerService = RecordingComposerService()
        val composer = ChatComposerState()

        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                ChatScreen(
                    sessionKey = key,
                    repository = simpleRepo(key),
                    sessions = simpleSessions(sessionsFlow),
                    sender = sender,
                    interactions = simpleInteractions(),
                    onBack = {},
                    composerService = composerService,
                    composerState = composer,
                    renderStyle = ChatRenderStyle.Agent,
                    chrome = ChatChromeBindings(assistantManagement = management),
                )
            }
        }
        rule.waitForIdle()

        val guardedStates = listOf(
            "needs_you" to busy.copy(status = "blocked", state = "needs_you"),
            "compacting" to busy.copy(compaction = SessionCompaction(state = "running")),
            "pending_switch" to busy.copy(pendingSwitch = PendingSwitch(launcher = "codex")),
            "bypass_pending" to busy.copy(bypassPending = true),
            "pending_interaction" to busy.copy(pendingInteractions = 1),
        )
        for ((label, guarded) in guardedStates) {
            sessionsFlow.value = listOf(guarded)
            rule.waitForIdle()
            rule.runOnIdle { composer.value = TextFieldValue(label) }
            rule.onNodeWithContentDescription("Send").performClick()
            rule.waitForIdle()
        }

        assertEquals(guardedStates.size, sender.sends.size)
        for ((label, steer) in sender.sends) {
            assertEquals("Expected non-steer for $label", false, steer == true)
        }
        assertEquals(0, composerService.interrupts)
    }

    @Test fun olderHubOmittingInterjectBackgroundOmitsSteerField() {
        val key = SessionKey("box", "s4")
        val sessionsFlow = MutableStateFlow(listOf(
            Session(
                machineId = "box",
                sessionId = "s4",
                title = "Older hub",
                status = "working",
                state = "working",
                agent = "claude",
                assistant = true,
            ),
        ))
        val olderHubManagement = FakeManagement(AssistantConfig(manager = "assistant", interjectBackground = null))
        val sender = RecordingSender()
        val composer = ChatComposerState()

        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                ChatScreen(
                    sessionKey = key,
                    repository = simpleRepo(key),
                    sessions = simpleSessions(sessionsFlow),
                    sender = sender,
                    interactions = simpleInteractions(),
                    onBack = {},
                    composerService = RecordingComposerService(),
                    composerState = composer,
                    renderStyle = ChatRenderStyle.Assistant,
                    chrome = ChatChromeBindings(assistantManagement = olderHubManagement),
                )
            }
        }
        rule.waitForIdle()
        rule.runOnIdle { composer.value = TextFieldValue("hello older hub") }
        rule.onNodeWithContentDescription("Send").performClick()
        rule.waitForIdle()
        assertEquals(listOf("hello older hub" to null), sender.sends)
    }
}
