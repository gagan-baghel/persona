package persona.feature.assistant

import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.navigation3.runtime.NavKey
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.ModelPick
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AssistantConversations
import persona.core.contracts.api.AssistantManagerChoice
import persona.core.contracts.api.AssistantSnapshot
import persona.core.contracts.api.MessageSendReceipt
import persona.core.contracts.api.MessageSender
import persona.core.contracts.api.OutboxMessage
import persona.core.designsystem.JButton
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.icons.PersonaIcons
import persona.core.hub.HubError
import persona.core.hub.HubFailure
import persona.core.moduleapi.ComposerStarterAction
import persona.core.moduleapi.ComposerStarterContribution
import persona.core.moduleapi.LocalStarterComposerSlot
import persona.core.moduleapi.StarterComposerSlot
import persona.core.navigation.AppTab
import persona.core.navigation.Navigator

/**
 * Tests for the new-chat page starter call slot and empty-conversation creation (#31272, docs/assistant/voice.md §6.14):
 * launcher/model/effort/service_tier forwarding, `main: true` when no main chat exists, cancel suppression,
 * failure reporting, and visibility under online/offline/sending states.
 */
@OptIn(ExperimentalCoroutinesApi::class)
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class AssistantStarterCallTest {
    @get:Rule val rule = createComposeRule()

    private val resources get() = ApplicationProvider.getApplicationContext<android.content.Context>().resources

    @Test fun openStarterEmptyConversationCarriesLauncherModelEffortAndServiceTier() = runTest {
        val capturedPicks = mutableListOf<Pair<ModelPick, String?>>()
        val opened = mutableListOf<SessionKey>()
        var cleared = false
        var refreshed = false
        var reportedError: String? = "stale"
        val created = SessionKey("mac-work", "side-42")

        val result = openStarterEmptyConversation(
            startsMain = false,
            launcher = "codex",
            model = "gpt-5.4",
            effort = "high",
            serviceTier = "fast",
            fresh = NewChatStart(from = SessionKey("mac-work", "main-1")),
            shownManager = "assistant",
            snapshot = AssistantSnapshot(mainSession = SessionKey("mac-work", "main-1")),
            submittedChoice = AssistantManagerChoice.current.value,
            conversations = null,
            startConversation = { error("should use pick + serviceTier") },
            startConversationWith = { error("should use pick + serviceTier") },
            startConversationPicked = { error("should use pick + serviceTier") },
            startConversationWithServiceTier = { pick, tier ->
                capturedPicks += pick to tier
                created
            },
            onClearStarterPicks = { cleared = true },
            onOpenConversation = { opened += it },
            onFailure = { it.message.orEmpty() },
            onError = { reportedError = it },
            onRefreshAsync = { refreshed = true },
            wanted = { true },
        )

        assertEquals(created, result)
        assertEquals(listOf(ModelPick("codex", "gpt-5.4", "high") to "fast"), capturedPicks)
        assertEquals(listOf(created), opened)
        assertTrue(cleared)
        assertTrue(refreshed)
        assertNull(reportedError)
    }

    @Test fun openStarterEmptyConversationCreatesMainWhenNoMainConversationExists() = runTest {
        val mainCalls = mutableListOf<String>()
        val createdMain = SessionKey("mac-main", "main-new")
        val conversations = FakeStarterConversations { manager ->
            mainCalls += manager
            createdMain
        }
        val opened = mutableListOf<SessionKey>()

        val result = openStarterEmptyConversation(
            startsMain = true,
            launcher = null,
            model = null,
            effort = null,
            serviceTier = null,
            fresh = null,
            shownManager = "assistant",
            snapshot = AssistantSnapshot(mainSession = null),
            submittedChoice = AssistantManagerChoice.current.value,
            conversations = conversations,
            startConversation = { error("should create main through mainConversationOf") },
            startConversationWith = null,
            startConversationPicked = null,
            startConversationWithServiceTier = null,
            onClearStarterPicks = {},
            onOpenConversation = { opened += it },
            onFailure = { it.message.orEmpty() },
            onError = {},
            onRefreshAsync = {},
            wanted = { true },
        )

        assertEquals(createdMain, result)
        assertEquals(listOf("assistant"), mainCalls)
        assertEquals(listOf(createdMain), opened)
    }

    @Test fun openStarterEmptyConversationDoesNotSwitchOrErrorWhenCancelledBeforeResponse() = runTest {
        var stillWanted = true
        val opened = mutableListOf<SessionKey>()
        var reportedError: String? = null

        val result = openStarterEmptyConversation(
            startsMain = false,
            launcher = null,
            model = null,
            effort = null,
            serviceTier = null,
            fresh = NewChatStart(from = null),
            shownManager = "assistant",
            snapshot = AssistantSnapshot(),
            submittedChoice = AssistantManagerChoice.current.value,
            conversations = null,
            startConversation = {
                stillWanted = false
                SessionKey("mac-1", "side-late")
            },
            startConversationWith = null,
            startConversationPicked = null,
            startConversationWithServiceTier = null,
            onClearStarterPicks = {},
            onOpenConversation = { opened += it },
            onFailure = { "unexpected" },
            onError = { reportedError = it },
            onRefreshAsync = {},
            wanted = { stillWanted },
        )

        assertNull("Cancelled open must return null", result)
        assertTrue("Cancelled open must not switch page", opened.isEmpty())
        assertNull("Cancelled open must not display an error", reportedError)
    }

    @Test fun openStarterEmptyConversationReportsClearFailureAndLeavesNothingHanging() = runTest {
        var reportedError: String? = null
        val opened = mutableListOf<SessionKey>()

        val result = openStarterEmptyConversation(
            startsMain = false,
            launcher = null,
            model = null,
            effort = null,
            serviceTier = null,
            fresh = NewChatStart(from = null),
            shownManager = "assistant",
            snapshot = AssistantSnapshot(),
            submittedChoice = AssistantManagerChoice.current.value,
            conversations = null,
            startConversation = { throw HubFailure(HubError.Server, "Assistant machine is offline", 503) },
            startConversationWith = null,
            startConversationPicked = null,
            startConversationWithServiceTier = null,
            onClearStarterPicks = {},
            onOpenConversation = { opened += it },
            onFailure = { error ->
                assistantStarterCallRefused(
                    error = error,
                    readinessOn = false,
                    readiness = MainReadiness { error("unused") },
                    resources = resources,
                )
            },
            onError = { reportedError = it },
            onRefreshAsync = {},
            wanted = { true },
        )

        assertNull(result)
        assertTrue(opened.isEmpty())
        assertTrue("Expected clear error message, got: $reportedError", !reportedError.isNullOrBlank())
    }

    @Test fun newChatPageShowsStarterCallOnlyWhenAvailableAndDisplaysFailureInline() {
        val repo = FakeStarterConversations { SessionKey("mac-1", "main-1") }
        val sender = NoopSender()
        val navigator = object : Navigator {
            override fun navigate(key: NavKey) = Unit
            override fun back() = Unit
            override fun selectTab(tab: AppTab) = Unit
        }
        var hubOnline by mutableStateOf(true)
        var hasExtension by mutableStateOf(false)
        var dialing by mutableStateOf(false)
        var lastStartsMain: Boolean? = null
        var pendingOpen: CompletableDeferred<SessionKey?>? = null
        var openFn: (suspend (wanted: () -> Boolean) -> SessionKey?)? = null

        val slot = object : StarterComposerSlot {
            @Composable
            override fun contributions(
                canStart: Boolean,
                assistantName: String,
                startsMain: Boolean,
                openConversation: suspend (wanted: () -> Boolean) -> SessionKey?,
            ): List<ComposerStarterContribution> {
                lastStartsMain = startsMain
                openFn = openConversation
                if (!hasExtension) return emptyList()
                if (dialing) {
                    return listOf(
                        ComposerStarterContribution(
                            action = null,
                            banner = {
                                Row(Modifier.fillMaxWidth().testTag("test-dialing-banner")) {
                                    Text("Calling…")
                                    JButton("Cancel", { dialing = false }, modifier = Modifier.testTag("test-dialing-cancel"))
                                }
                            },
                            holdComposer = true,
                        ),
                    )
                }
                if (!canStart) return emptyList()
                return listOf(
                    ComposerStarterContribution(
                        action = ComposerStarterAction(
                            id = "voice.starter.call",
                            label = "Call Persona",
                            icon = PersonaIcons.voiceChannel,
                            onClick = { dialing = true },
                            testTag = "composer-voice-call",
                            primary = true,
                        ),
                    ),
                )
            }
        }

        rule.setContent {
            CompositionLocalProvider(LocalStarterComposerSlot provides slot) {
                PersonaTheme {
                    AssistantScreen(
                        navigator = navigator,
                        repository = repo,
                        messageSender = sender,
                        startConversation = { pendingOpen?.await() ?: error("Assistant computer unreachable") },
                        hubOnline = hubOnline,
                    )
                }
            }
        }
        rule.waitForIdle()
        // Without a voice extension, the page has no call button (unchanged).
        assertEquals(true, lastStartsMain)
        rule.onNodeWithTag("composer-voice-call").assertDoesNotExist()

        // With a usable voice extension while online, the call button appears.
        hasExtension = true
        rule.waitForIdle()
        rule.onNodeWithTag("composer-voice-call").assertIsDisplayed()

        // Going offline hides the call button.
        hubOnline = false
        rule.waitForIdle()
        rule.onNodeWithTag("composer-voice-call").assertDoesNotExist()

        // Back online: tapping Call shows Calling… banner and Cancel immediately returns to idle.
        hubOnline = true
        rule.waitForIdle()
        rule.onNodeWithTag("composer-voice-call").assertIsDisplayed().performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("test-dialing-banner").assertIsDisplayed()
        rule.onNodeWithText("Calling…").assertIsDisplayed()
        rule.onNodeWithTag("test-dialing-cancel").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("test-dialing-banner").assertDoesNotExist()
        rule.onNodeWithTag("composer-voice-call").assertIsDisplayed()

        // Failure while opening surfaces an inline error notice on the page, and Close dismisses it.
        repo.mainError = HubFailure(HubError.Server, "Assistant refused start", 503)
        rule.runOnIdle {
            kotlinx.coroutines.runBlocking {
                openFn?.invoke { true }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithTag("starter-call-error").assertIsDisplayed()
        rule.onNodeWithText(resources.getString(R.string.assistant_close)).performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("starter-call-error").assertDoesNotExist()
    }
}

private class FakeStarterConversations(
    private val createMain: suspend (String) -> SessionKey,
) : AssistantConversations {
    var mainError: Exception? = null
    override val assistant: StateFlow<AssistantSnapshot> = MutableStateFlow(AssistantSnapshot())
    override val pinned: StateFlow<Set<SessionKey>> = MutableStateFlow(emptySet())
    override suspend fun refresh() = Unit
    override suspend fun startConversation(): SessionKey = SessionKey("mac-1", "side-1")
    override suspend fun mainConversationOf(manager: String): SessionKey {
        mainError?.let { throw it }
        return createMain(manager)
    }
}

private class NoopSender : MessageSender {
    override val outbox: StateFlow<List<OutboxMessage>> = MutableStateFlow(emptyList())
    override val sendReceipts: StateFlow<List<MessageSendReceipt>> = MutableStateFlow(emptyList())
    override suspend fun send(session: SessionKey, text: String, clientMessageId: String, clearDraft: String?) = Unit
}
