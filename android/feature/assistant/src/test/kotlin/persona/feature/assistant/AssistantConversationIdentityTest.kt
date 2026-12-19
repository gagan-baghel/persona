package persona.feature.assistant

import androidx.activity.ComponentActivity
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.material3.Text
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.hasClickAction
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.getUnclippedBoundsInRoot
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.dp
import androidx.navigation3.runtime.NavKey
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.flow.MutableStateFlow
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AssistantManagement
import persona.core.contracts.api.AssistantNotes
import persona.core.contracts.api.AssistantRepository
import persona.core.contracts.api.AssistantSnapshot
import persona.core.contracts.api.AssistantSpace
import persona.core.contracts.api.DraftSnapshot
import persona.core.contracts.api.HubManager
import persona.core.contracts.api.MainConversationSender
import persona.core.contracts.api.ManagerRoster
import persona.core.contracts.api.MemoryFile
import persona.core.contracts.api.MessageSender
import persona.core.contracts.api.OutboxMessage
import persona.core.contracts.api.Run
import persona.core.contracts.api.ScheduledTask
import persona.core.designsystem.AppStyle
import persona.core.designsystem.HomeChrome
import persona.core.designsystem.LocalChromeInsets
import persona.core.designsystem.LocalHomeChrome
import persona.core.designsystem.LocalHubFeatures
import persona.core.designsystem.LocalManagerRoster
import persona.core.designsystem.NavItem
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.icons.PersonaIcons
import persona.core.navigation.AppTab
import persona.core.navigation.Navigator
import persona.feature.chat.LocalAssistantChatPlaceholder

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h900dp-xhdpi")
class AssistantConversationIdentityTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private val words = ConversationWords(
        untitled = "Chat",
        handoff = "Hand to Persona",
        handoffNamed = "Hand to Persona: %1\$s",
        background = "Background supervisor",
    )
    private val mainKey = SessionKey("mac", "main")
    private val leaderKey = SessionKey("mac", "lead-1")
    private val unnamedLeaderKey = SessionKey("mac", "lead-2")
    private val sideKey = SessionKey("mac", "side-1")
    private val bgKey = SessionKey("mac", "bg-1")
    private val healthKey = SessionKey("mac", "health-1")
    private val spaceKey = SessionKey("mac", "space-1")

    private val navigator = object : Navigator {
        override fun navigate(key: NavKey) = Unit
        override fun back() = Unit
        override fun selectTab(tab: AppTab) = Unit
    }

    @Test
    fun pureIdentityResolutionCoversThreeTiersFallbacksAndExclusions() {
        val main = Session(machineId = "mac", sessionId = "main", title = "Main", assistant = true)
        val leaderNamed = Session(machineId = "mac", sessionId = "lead-1", title = "Session title", assistant = true)
        val leaderTitleFallback = Session(machineId = "mac", sessionId = "lead-2", title = "Release Ops", assistant = true)
        val leaderUntitled = Session(machineId = "mac", sessionId = "lead-3", title = "Claude Code", lastText = null, assistant = true)
        val leaderArchived = Session(machineId = "mac", sessionId = "lead-archived", title = "Old Lead", archived = true, assistant = true)
        val side = Session(machineId = "mac", sessionId = "side-1", title = "Trip plan", assistant = true)
        val bg = Session(machineId = "mac", sessionId = "bg-1", title = "BG raw", assistant = true)
        val health = Session(machineId = "mac", sessionId = "health-1", title = "Checkup", space = AssistantSpace.HEALTH, assistant = true)
        val space = Session(machineId = "mac", sessionId = "space-1", title = "Budget", space = "family", assistant = true)

        val snapshot = AssistantSnapshot(
            mainSession = mainKey,
            conversations = listOf(main, leaderNamed, leaderTitleFallback, leaderUntitled, leaderArchived, side, bg, health, space),
            leaders = listOf("main", "lead-1", "lead-2", "lead-3", "lead-archived", "bg-1"),
            directionNames = mapOf("lead-1" to "  Growth  ", "lead-2" to "   "),
            backgroundSupervisor = "bg-1",
        )

        // Tier 1: Main always wins even if listed in leaders.
        assertEquals(AssistantConversationIdentity.Main, resolveAssistantConversationIdentity(mainKey, snapshot, words))

        // Tier 2: Pinned leader prioritizes directionNames, falls back to session title, then untitled.
        assertEquals(
            AssistantConversationIdentity.PinnedLeader("Growth"),
            resolveAssistantConversationIdentity(leaderKey, snapshot, words),
        )
        assertEquals(
            AssistantConversationIdentity.PinnedLeader("Release Ops"),
            resolveAssistantConversationIdentity(unnamedLeaderKey, snapshot, words),
        )
        assertEquals(
            AssistantConversationIdentity.PinnedLeader("Chat"),
            resolveAssistantConversationIdentity(SessionKey("mac", "lead-3"), snapshot, words),
        )
        // Archived leaders are not active pinned directions.
        assertEquals(
            AssistantConversationIdentity.SideChat("Old Lead"),
            resolveAssistantConversationIdentity(SessionKey("mac", "lead-archived"), snapshot, words),
        )

        // Tier 3: Ordinary side chat (including ordinary pinned conversations — never promoted to PinnedLeader).
        val pinnedSnapshot = snapshot.copy(
            conversationPins = listOf(persona.core.contracts.api.ConversationPin("side-1", "mac")),
            conversationPinsSupported = true,
        )
        assertEquals(
            AssistantConversationIdentity.SideChat("Trip plan"),
            resolveAssistantConversationIdentity(sideKey, pinnedSnapshot, words),
        )
        assertEquals(
            AssistantConversationIdentity.SideChat("Trip plan"),
            resolveAssistantConversationIdentity(sideKey, snapshot, words),
        )
        assertEquals(
            AssistantConversationIdentity.SideChat("Chat"),
            resolveAssistantConversationIdentity(SessionKey("mac", "unknown"), snapshot, words),
        )

        // Exclusions: null, demo, background supervisor, health, space.
        assertEquals(AssistantConversationIdentity.None, resolveAssistantConversationIdentity(null, snapshot, words))
        assertEquals(AssistantConversationIdentity.None, resolveAssistantConversationIdentity(leaderKey, snapshot, words, demo = true))
        assertEquals(AssistantConversationIdentity.None, resolveAssistantConversationIdentity(bgKey, snapshot, words))
        assertEquals(AssistantConversationIdentity.None, resolveAssistantConversationIdentity(healthKey, snapshot, words))
        assertEquals(AssistantConversationIdentity.None, resolveAssistantConversationIdentity(sideKey, snapshot, words, onHealthChat = true))
        assertEquals(AssistantConversationIdentity.None, resolveAssistantConversationIdentity(spaceKey, snapshot, words))
        assertEquals(AssistantConversationIdentity.None, resolveAssistantConversationIdentity(sideKey, snapshot, words, onSpaceChat = "family"))

        // Back-to-main eligibility & top-bar title helper.
        assertTrue(canReturnToMainConversation(leaderKey, mainKey))
        assertFalse(canReturnToMainConversation(mainKey, mainKey))
        assertFalse(canReturnToMainConversation(leaderKey, null, hasPendingMainMessages = false))
        assertTrue(canReturnToMainConversation(leaderKey, null, hasPendingMainMessages = true))
        assertEquals("Growth", assistantTopBarTitle(AssistantConversationIdentity.PinnedLeader("Growth"), "Persona"))
        assertEquals("Persona", assistantTopBarTitle(AssistantConversationIdentity.Main, "Persona"))
        assertEquals("Persona", assistantTopBarTitle(AssistantConversationIdentity.SideChat("Trip plan"), "Persona"))

        // Share titles match the shown name and omit untitled placeholders (#27823).
        assertEquals("Persona", assistantShareTitle(mainKey, onMain = true, snapshot = snapshot, words = words, mainTitle = "Persona"))
        assertEquals("Growth", assistantShareTitle(leaderKey, onMain = false, snapshot = snapshot, words = words, mainTitle = "Persona"))
        assertEquals("Trip plan", assistantShareTitle(sideKey, onMain = false, snapshot = snapshot, words = words, mainTitle = "Persona"))
        assertEquals("", assistantShareTitle(SessionKey("mac", "lead-3"), onMain = false, snapshot = snapshot, words = words, mainTitle = "Persona"))
        assertEquals("", assistantShareTitle(SessionKey("mac", "unknown"), onMain = false, snapshot = snapshot, words = words, mainTitle = "Persona"))
    }

    private inner class Hub(
        initial: AssistantSnapshot,
        private val onCompact: suspend () -> Unit = {},
    ) : AssistantRepository, MessageSender, MainConversationSender, AssistantManagement {
        override val assistant = MutableStateFlow(initial)
        override val outbox = MutableStateFlow(emptyList<OutboxMessage>())
        override suspend fun refresh() = Unit
        override suspend fun sendToMain(text: String, clientMessageId: String, draft: DraftSnapshot?) = Unit
        override suspend fun send(session: SessionKey, text: String, clientMessageId: String, clearDraft: String?) = Unit
        suspend fun start() = SessionKey("mac", "new")
        override suspend fun compactConversation(session: SessionKey) = onCompact()
        override suspend fun endConversation(session: SessionKey) = Unit
        override suspend fun warm() = Unit
        override suspend fun tasks(): List<ScheduledTask> = emptyList()
        override suspend fun saveTask(task: ScheduledTask) = error("unused")
        override suspend fun deleteTask(id: String) = error("unused")
        override suspend fun runTask(id: String): SessionKey = error("unused")
        override suspend fun freshTask(id: String): ScheduledTask = error("unused")
        override suspend fun runs(): List<Run> = emptyList()
        override suspend fun notes() = AssistantNotes()
        override suspend fun setNotes(text: String) = error("unused")
        override suspend fun memory(): List<MemoryFile> = emptyList()
        override suspend fun saveMemory(name: String, content: String) = error("unused")
        override suspend fun deleteMemory(name: String) = error("unused")
    }

    private fun sampleSnapshot(includeMain: Boolean = true): AssistantSnapshot = AssistantSnapshot(
        mainSession = if (includeMain) mainKey else null,
        conversations = listOf(
            Session(machineId = "mac", sessionId = "main", title = "Main", assistant = true),
            Session(machineId = "mac", sessionId = "lead-1", title = "Raw lead title", assistant = true),
            Session(machineId = "mac", sessionId = "lead-2", title = "Release Ops", assistant = true),
            Session(machineId = "mac", sessionId = "side-1", title = "Trip plan", assistant = true),
            Session(machineId = "mac", sessionId = "bg-1", title = "BG", assistant = true),
            Session(machineId = "mac", sessionId = "health-1", title = "Annual checkup", space = AssistantSpace.HEALTH, assistant = true),
            Session(machineId = "mac", sessionId = "space-1", title = "Family budget", space = "family", assistant = true),
        ),
        leaders = listOf("lead-1", "lead-2", "bg-1"),
        directionNames = mapOf("lead-1" to "Growth"),
        backgroundSupervisor = "bg-1",
    )

    private fun homeChrome(showSwitch: Boolean) = HomeChrome(
        items = listOf(
            NavItem("Persona", "Assistant", PersonaIcons.ai),
            NavItem("Agents", "Agents", PersonaIcons.terminal),
        ),
        selected = "Persona",
        onSelect = {},
        leading = {},
        showSwitch = showSwitch,
    )

    @Test
    fun mainChatShowsNoIdentityBannerAndKeepsDefaultPlaceholder() {
        val hub = Hub(sampleSnapshot())
        var capturedPlaceholder: String? = "unset"
        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, reduceMotion = true) {
                CompositionLocalProvider(LocalHomeChrome provides homeChrome(showSwitch = true)) {
                    AssistantScreen(
                        navigator, hub, hub, hub::start,
                        composerService = null, mainConversationSender = hub,
                        requestedSession = mainKey,
                        chatContent = { key ->
                            capturedPlaceholder = LocalAssistantChatPlaceholder.current
                            Text("chat:${key.sessionId}")
                        },
                    )
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithText("chat:main").assertExists()
        rule.onAllNodesWithTag("assistant-conversation-identity-bar").assertCountEquals(0)
        assertNull(capturedPlaceholder)
    }

    @Test
    fun pinnedLeaderShowsBannerCustomPlaceholderAndReturnsToMainOnNarrowPhone() {
        val hub = Hub(sampleSnapshot())
        var capturedPlaceholder: String? = null
        var capturedTopInset = (-1).dp
        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, reduceMotion = true) {
                CompositionLocalProvider(LocalHomeChrome provides homeChrome(showSwitch = true)) {
                    AssistantScreen(
                        navigator, hub, hub, hub::start,
                        composerService = null, mainConversationSender = hub,
                        requestedSession = leaderKey,
                        chatContent = { key ->
                            capturedPlaceholder = LocalAssistantChatPlaceholder.current
                            capturedTopInset = LocalChromeInsets.current.top
                            Text("chat:${key.sessionId}")
                        },
                    )
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithTag("assistant-conversation-identity-bar").assertExists()
        rule.onNodeWithTag("assistant-identity-pinned-badge").assertExists()
        rule.onNodeWithText("Direction").assertExists()
        rule.onNodeWithText("Growth").assertExists()
        assertEquals("Message Growth…", capturedPlaceholder)
        assertEquals(0.dp, capturedTopInset)

        // One-tap return to main conversation removes the banner and clears custom placeholder.
        rule.onNodeWithTag("assistant-identity-back-main").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("chat:main").assertExists()
        rule.onAllNodesWithTag("assistant-conversation-identity-bar").assertCountEquals(0)
        assertNull(capturedPlaceholder)
    }

    @Test
    fun pinnedLeaderHidesBackButtonWhenMainIsUnavailableAndFallsBackToSessionTitle() {
        val hub = Hub(sampleSnapshot(includeMain = false))
        var capturedPlaceholder: String? = null
        rule.setContent {
            PersonaTheme(style = AppStyle.Brief, reduceMotion = true) {
                CompositionLocalProvider(LocalHomeChrome provides homeChrome(showSwitch = true)) {
                    AssistantScreen(
                        navigator, hub, hub, hub::start,
                        composerService = null, mainConversationSender = hub,
                        requestedSession = unnamedLeaderKey,
                        chatContent = { key ->
                            capturedPlaceholder = LocalAssistantChatPlaceholder.current
                            Text("chat:${key.sessionId}")
                        },
                    )
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithTag("assistant-identity-pinned-badge").assertExists()
        rule.onNodeWithText("Release Ops").assertExists()
        rule.onAllNodesWithTag("assistant-identity-back-main").assertCountEquals(0)
        assertEquals("Message Release Ops…", capturedPlaceholder)
    }

    @Test
    fun wideTopBarShowsPinnedLeaderNameAndPreservesMenuAndConnectionSubtitle() {
        val hub = Hub(sampleSnapshot())
        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, reduceMotion = true) {
                CompositionLocalProvider(LocalHomeChrome provides homeChrome(showSwitch = false)) {
                    AssistantScreen(
                        navigator, hub, hub, hub::start,
                        connectionLabel = "Reconnecting…",
                        composerService = null, mainConversationSender = hub,
                        requestedSession = leaderKey,
                        chatContent = { Text("chat:${it.sessionId}") },
                    )
                }
            }
        }
        rule.waitForIdle()
        // Both top bar title and identity bar show "Growth"; top bar subtitle stays visible.
        rule.onAllNodesWithText("Growth").assertCountEquals(2)
        rule.onNodeWithText("Reconnecting…").assertExists()
        // Tapping the top bar title (first "Growth") still opens the AssistantTitleMenu.
        rule.onNode(hasText("Growth") and hasClickAction()).performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Details").assertExists()
        rule.onNodeWithText("Back to main chat").assertExists()
    }

    @Test
    fun ordinarySideChatShowsQuieterBannerWithoutPinnedBadgeOrCustomPlaceholder() {
        val hub = Hub(sampleSnapshot())
        var capturedPlaceholder: String? = "unset"
        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, reduceMotion = true) {
                CompositionLocalProvider(LocalHomeChrome provides homeChrome(showSwitch = false)) {
                    AssistantScreen(
                        navigator, hub, hub, hub::start,
                        composerService = null, mainConversationSender = hub,
                        requestedSession = sideKey,
                        chatContent = { key ->
                            capturedPlaceholder = LocalAssistantChatPlaceholder.current
                            Text("chat:${key.sessionId}")
                        },
                    )
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithTag("assistant-conversation-identity-bar").assertExists()
        rule.onNodeWithTag("assistant-identity-side-icon").assertExists()
        rule.onAllNodesWithTag("assistant-identity-pinned-badge").assertCountEquals(0)
        rule.onNodeWithText("Trip plan").assertExists()
        rule.onNodeWithText("Persona").assertExists()
        assertNull(capturedPlaceholder)

        rule.onNodeWithTag("assistant-identity-back-main").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("chat:main").assertExists()
        rule.onAllNodesWithTag("assistant-conversation-identity-bar").assertCountEquals(0)
    }

    @Test
    fun backgroundHealthSpaceAndDemoSuppressIdentityBanner() {
        val hub = Hub(sampleSnapshot())
        var target by mutableStateOf(bgKey)
        var isDemo by mutableStateOf(false)
        var capturedPlaceholder: String? = "unset"
        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, reduceMotion = true) {
                CompositionLocalProvider(LocalHomeChrome provides homeChrome(showSwitch = true)) {
                    AssistantScreen(
                        navigator, hub, hub, hub::start,
                        demo = isDemo,
                        composerService = null, mainConversationSender = hub,
                        requestedSession = target,
                        chatContent = { key ->
                            capturedPlaceholder = LocalAssistantChatPlaceholder.current
                            Text("chat:${key.sessionId}")
                        },
                    )
                }
            }
        }
        for (session in listOf(bgKey, healthKey, spaceKey)) {
            rule.runOnIdle { target = session; isDemo = false }
            rule.waitForIdle()
            rule.onNodeWithText("chat:${session.sessionId}").assertExists()
            rule.onAllNodesWithTag("assistant-conversation-identity-bar").assertCountEquals(0)
            assertNull(capturedPlaceholder)
        }
        // Demo mode keeps AssistantDemoNotice alone without stacking a second identity bar.
        rule.runOnIdle { target = leaderKey; isDemo = true }
        rule.waitForIdle()
        rule.onNodeWithText("Demo mode").assertExists()
        rule.onAllNodesWithTag("assistant-conversation-identity-bar").assertCountEquals(0)
        assertNull(capturedPlaceholder)
    }

    @Test
    fun offlineModeKeepsIdentityBarAndBackToMainWorking() {
        val hub = Hub(sampleSnapshot())
        var readOnlyNote: String? = null
        val offlineRoster = ManagerRoster(
            managers = listOf(
                HubManager("assistant", "Home", online = false, isDefault = true),
                HubManager("work", "Work", online = true, isDefault = false),
            ),
            defaultId = "assistant",
        )
        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, reduceMotion = true) {
                CompositionLocalProvider(
                    LocalHomeChrome provides homeChrome(showSwitch = true),
                    LocalManagerRoster provides offlineRoster,
                ) {
                    AssistantScreen(
                        navigator, hub, hub, hub::start,
                        hubOnline = false,
                        composerService = null, mainConversationSender = hub,
                        requestedSession = leaderKey,
                        assistantChatContent = { key, options ->
                            readOnlyNote = options.readOnlyNote
                            Text("chat:${key.sessionId}")
                        },
                    )
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithTag("assistant-conversation-identity-bar").assertExists()
        assertFalse(readOnlyNote.isNullOrBlank())
        rule.onNodeWithTag("assistant-identity-back-main").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("chat:main").assertExists()
    }

    @Test
    fun compactionStatusLineSitsBelowIdentityBarWithoutOverlap() {
        val hub = Hub(sampleSnapshot())
        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, reduceMotion = true) {
                CompositionLocalProvider(
                    LocalHubFeatures provides setOf(CompactFeature),
                    LocalHomeChrome provides homeChrome(showSwitch = false),
                ) {
                    AssistantScreen(
                        navigator, hub, hub, hub::start,
                        management = hub,
                        composerService = null, mainConversationSender = hub,
                        requestedSession = leaderKey,
                        chatContent = { Box(Modifier.fillMaxSize().testTag("chat-pane")) { Text("chat:${it.sessionId}") } },
                    )
                }
            }
        }
        rule.waitForIdle()
        // Open title menu via top bar title ("Growth") and trigger Compact context -> CompactionStatusLine renders.
        rule.onNode(hasText("Growth") and hasClickAction()).performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Developer").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Compact context").performClick()
        rule.waitUntil(5_000) {
            rule.onAllNodesWithText("Compacting context…").fetchSemanticsNodes().isNotEmpty()
        }
        val identityBounds = rule.onNodeWithTag("assistant-conversation-identity-bar").getUnclippedBoundsInRoot()
        val compactionBounds = rule.onNodeWithText("Compacting context…").getUnclippedBoundsInRoot()
        assertTrue(
            "CompactionStatusLine (${compactionBounds.top}) must sit below identity bar (${identityBounds.bottom})",
            compactionBounds.top >= identityBounds.bottom - 1.dp,
        )
    }

    @Test
    fun identityBarRendersAcrossAllAppStylesAndThemes() {
        var style by mutableStateOf(AppStyle.Glass)
        var dark by mutableStateOf(false)
        var banner by mutableStateOf<AssistantConversationIdentity.Banner>(
            AssistantConversationIdentity.PinnedLeader("Growth"),
        )
        rule.setContent {
            PersonaTheme(darkTheme = dark, style = style, reduceMotion = true) {
                AssistantConversationIdentityBar(identity = banner, onBackToMain = {})
            }
        }
        for (s in AppStyle.entries) for (d in listOf(false, true)) {
            rule.runOnIdle {
                style = s
                dark = d
                banner = AssistantConversationIdentity.PinnedLeader("Growth")
            }
            rule.waitForIdle()
            rule.onNodeWithTag("assistant-identity-pinned-badge").assertExists()
            rule.onNodeWithText("Growth").assertExists()
            rule.onNodeWithTag("assistant-identity-back-main").assertExists()

            rule.runOnIdle { banner = AssistantConversationIdentity.SideChat("Trip plan") }
            rule.waitForIdle()
            rule.onAllNodesWithTag("assistant-identity-pinned-badge").assertCountEquals(0)
            rule.onNodeWithTag("assistant-identity-side-icon").assertExists()
            rule.onNodeWithText("Trip plan").assertExists()
        }
    }
}
