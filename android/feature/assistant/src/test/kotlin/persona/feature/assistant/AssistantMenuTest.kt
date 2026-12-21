package persona.feature.assistant

import android.content.ClipboardManager
import androidx.activity.ComponentActivity
import androidx.compose.material3.Text
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.navigation3.runtime.NavKey
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.flow.MutableStateFlow
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertSame
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.Machine
import persona.core.contracts.ModelPick
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.*
import persona.core.designsystem.*
import persona.core.designsystem.icons.PersonaIcons
import persona.core.navigation.AppTab
import persona.core.navigation.Navigator
import persona.feature.assistant.AssistantMenuItem.*
import java.io.File

/**
 * The title menu's items in iOS's order (#4339 C18, iOS `AssistantTopBar.menuItems`): Connection details while the hub is
 * out of reach, Knowledge, Details, Back to main chat, the copies, the main conversation's actions, Session info and Interrupt;
 * and what Copy directory and Copy info put on the clipboard (iOS `AssistantCopyText`).
 */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h900dp-xhdpi")
class AssistantMenuTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()
    private val main = SessionKey("mac", "main")
    private val side = SessionKey("mac", "side")
    private val navigator = object : Navigator {
        override fun navigate(key: NavKey) = Unit
        override fun back() = Unit
        override fun selectTab(tab: AppTab) = Unit
    }

    @Before fun setup() = AssistantManagerChoice.choose("hub", null, "assistant")
    @After fun cleanup() = AssistantManagerChoice.reset()

    // A module's action (Modules.kt), as the voice module offers "Voice chat" while the hub runs a voice extension.
    private val moduleAction = persona.core.moduleapi.ModuleMenuAction("example.chat", "Voice chat", PersonaIcons.voiceChannel) {}

    @Test fun theItemsComeInIosOrderAndSections() {
        // Share comes first when available; developer-only items fold into one Developer submenu.
        assertEquals(
            listOf(
                listOf(Share, ConnectionDetails, Knowledge, Details, ModuleItem(moduleAction), BackToMain),
                listOf(Interrupt),
                listOf(Developer),
            ),
            assistantMenu(
                offline = true, modules = listOf(moduleAction), main = main, active = side,
                compact = false, newMain = false, working = true, share = true,
            ),
        )
        // The main conversation: no way back to it, its own actions, nothing to interrupt while it rests.
        assertEquals(
            listOf(listOf(Knowledge, Details), listOf(NewMain), listOf(Developer)),
            assistantMenu(offline = false, modules = emptyList(), main = main, active = main, compact = true, newMain = true, working = false),
        )
        // Clear context (#5100) precedes New main chat; Compact context lives in Developer.
        assertEquals(
            listOf(ClearContext, NewMain),
            assistantMenu(offline = false, modules = emptyList(), main = main, active = main, compact = true, newMain = true, working = false, clear = true)[1],
        )
        assertEquals(
            listOf(ClearContext),
            assistantMenu(offline = false, modules = emptyList(), main = main, active = main, compact = false, newMain = false, working = false, clear = true)[1],
        )
        // Developer submenu holds Session info, Compact context, Copy directory, Copy info, Copy session ID, Copy diagnostics.
        assertEquals(
            listOf(SessionInfo, Compact, CopyDirectory, CopyInfo, CopySessionId, CopyDiagnostics),
            assistantDeveloperMenu(active = main, compact = true, sessionInfo = true),
        )
        // A blank page has no Share or session-only items in Developer.
        assertEquals(
            listOf(listOf(Knowledge, Details, BackToMain), listOf(Developer)),
            assistantMenu(offline = false, modules = emptyList(), main = main, active = null, compact = false, newMain = false, working = true, delete = true, share = true),
        )
        assertEquals(listOf(CopyDirectory, CopyInfo), assistantDeveloperMenu(active = null, compact = false))
        // Permanent delete appears only in its own final section for an eligible non-main conversation, never on main.
        assertEquals(
            listOf(Delete),
            assistantMenu(offline = false, modules = emptyList(), main = main, active = side, compact = false, newMain = false, working = false, delete = true).last(),
        )
        assertEquals(
            listOf(Developer),
            assistantMenu(offline = false, modules = emptyList(), main = main, active = main, compact = false, newMain = false, working = false, delete = true).last(),
        )
        // Conversation project appears right after Back to main on eligible non-main conversations, never on main or blank.
        assertEquals(
            listOf(Knowledge, Details, BackToMain, Project),
            assistantMenu(offline = false, modules = emptyList(), main = main, active = side, compact = false, newMain = false, working = false, project = true).first(),
        )
        assertEquals(
            listOf(Knowledge, Details),
            assistantMenu(offline = false, modules = emptyList(), main = main, active = main, compact = false, newMain = false, working = false, project = true).first(),
        )
        assertEquals(
            listOf(Knowledge, Details, BackToMain),
            assistantMenu(offline = false, modules = emptyList(), main = main, active = null, compact = false, newMain = false, working = false, project = true).first(),
        )
    }

    @Test fun copyInfoSaysWhichConversationWhereAndHowToGoOn() {
        val res = ApplicationProvider.getApplicationContext<android.content.Context>().resources
        assertEquals("""
            Persona assistant chat Main chat “Trip plan”
            Session ID: s1
            Machine: MacBook (mac)
            Working directory: ~/work
            Launcher: claude · Model: opus
            To continue on that machine: cd ~/work && claude --resume s1
        """.trimIndent(), assistantCopyInfo(res, "Trip plan", main = true, sessionId = "s1", machine = "MacBook", machineId = "mac",
            cwd = "~/work", launcher = "claude", model = "opus"))
        assertEquals("""
            Persona assistant (Claude on the hub)
            Machine: mac
            Working directory: ~/.persona/assistant
            Launcher: claude
        """.trimIndent(), assistantCopyInfo(res, null, main = false, sessionId = null, machine = "mac", machineId = "mac",
            cwd = AssistantDefaultCwd, launcher = "claude", model = null))
        // A side conversation keeps its own launcher, the main one follows the settings; a provider path shows its model.
        val config = AssistantConfig(machineId = "mac", launcher = "glm", cwd = "~/assistant")
        val session = Session(machineId = "mac", sessionId = "side", title = "Claude Code", cwd = "", launcher = "claude", model = "anthropic/opus")
        val copy = AssistantCopyText(session, side, main = false, config = config, assistantMachine = "", machines = emptyList())
        assertEquals("~/assistant", copy.cwd)
        assertEquals("claude", copy.launcher)
        assertEquals("glm", AssistantCopyText(session, main, main = true, config = config, assistantMachine = "", machines = emptyList()).launcher)
        assertEquals("""
            Persona assistant chat
            Session ID: side
            Machine: mac
            Working directory: ~/assistant
            Launcher: claude · Model: opus
            To continue on that machine: cd ~/assistant && claude --resume side
        """.trimIndent(), copy.info(res))
    }

    @Test fun theHeadingNamesTheConversationAndWhatItRunsOn() {
        val res = ApplicationProvider.getApplicationContext<android.content.Context>().resources
        val config = AssistantConfig(machineId = "mac", launcher = "glm", cwd = "~/assistant")
        fun title(session: Session?, key: SessionKey?, main: Boolean, group: String? = null) =
            AssistantCopyText(session, key, main, config, assistantMachine = "", machines = emptyList()).menuTitle(res, "Persona", group)
        // The main conversation follows the settings' launcher and shows the model it runs by its short name (the pill's and the
        // Agents rows'), never the id: iOS's `Fmt.model` shows "claude-opus-4-5", Android says "Opus 4.5".
        val mainRow = Session(machineId = "mac", sessionId = "main", title = "Whatever", launcher = "claude", model = "anthropic/claude-opus-4-5")
        assertEquals("Main chat · glm · Opus 4.5", title(mainRow, main, main = true))
        // A stored pick (#5055) names the launcher and the model its next message runs on, before either.
        val picked = mainRow.copy(modelPick = ModelPick("work", "work/deepseek-v4-flash", "high"))
        assertEquals("Main chat · work · DeepSeek V4 Flash", title(picked, main, main = true))
        // A pick of the launcher's default model keeps the model it runs now.
        assertEquals("Main chat · work · Opus 4.5", title(mainRow.copy(modelPick = ModelPick("work")), main, main = true))
        // The short names as the rows say them: a dated Claude id, a GPT id, an id with nothing to shorten.
        assertEquals("Main chat · glm · Haiku 4.5", title(mainRow.copy(model = "claude-haiku-4-5-20251001"), main, main = true))
        assertEquals("Main chat · glm · GPT-5.4 Mini", title(mainRow.copy(model = "gpt-5.4-mini"), main, main = true))
        // No model to name (not picked, not running yet): the heading ends with the launcher.
        assertEquals("Main chat · glm", title(mainRow.copy(model = null), main, main = true))
        assertEquals("Main chat · glm", title(mainRow.copy(model = "  "), main, main = true))
        // Another conversation is named by its title and keeps its own launcher; with no title of its own it takes the persona's name.
        val side = Session(machineId = "mac", sessionId = "side", title = "Trip plan", launcher = "claude")
        assertEquals("Trip plan · claude", title(side, this.side, main = false))
        assertEquals("Trip plan · claude · Opus 4.5", title(side.copy(model = "claude-opus-4-5"), this.side, main = false))
        assertEquals("Persona · claude", title(side.copy(title = "Claude Code"), this.side, main = false))
        assertEquals("Persona · claude", title(side.copy(title = ""), this.side, main = false))
        // The blank page: a conversation that would start on the settings' launcher.
        assertEquals("New chat · glm", title(null, null, main = false))
        // With several hub groups the selected one's name ends it.
        assertEquals("Main chat · glm · Opus 4.5 · Office", title(mainRow, main, main = true, group = "Office"))
        assertEquals("New chat · glm · Office", title(null, null, main = false, group = "Office"))
        // Copy info is text for a terminal or another agent: it keeps the model's id (its provider path cut, as iOS does).
        val info = AssistantCopyText(mainRow, main, main = true, config = config, assistantMachine = "", machines = emptyList()).info(res)
        assertEquals(true, info.lines().contains("Launcher: glm · Model: claude-opus-4-5"))
    }

    @Test fun theHeadingIsTranslated() {
        val base = ApplicationProvider.getApplicationContext<android.content.Context>()
        for ((tag, words) in mapOf("zh" to ("主对话" to "新对话"), "ja" to ("メインチャット" to "新しいチャット"))) {
            val localized = android.content.res.Configuration(base.resources.configuration).apply { setLocale(java.util.Locale.forLanguageTag(tag)) }
            val res = base.createConfigurationContext(localized).resources
            val session = Session(machineId = "mac", sessionId = "main", launcher = "claude", model = "claude-opus-4-5")
            assertEquals("${words.first} · claude · Opus 4.5", AssistantCopyText(session, main, main = true, config = null, assistantMachine = "", machines = emptyList()).menuTitle(res, "Persona"))
            assertEquals("${words.second} · claude", AssistantCopyText(null, null, main = false, config = null, assistantMachine = "", machines = emptyList()).menuTitle(res, "Persona"))
        }
    }

    @Test fun everyItemHasIosIconForItsMeaning() {
        // iOS `AssistantTopBar.menuItems`: Theme.Icon.offline / knowledge / person / home / folder / copy / id / diagnostics /
        // compactContext / newConversation / info / interrupt. A module's action brings its own icon.
        val expected = mapOf(
            Share to PersonaIcons.share,
            ConnectionDetails to PersonaIcons.offline, Knowledge to PersonaIcons.knowledge, Details to PersonaIcons.person,
            BackToMain to PersonaIcons.home, Project to PersonaIcons.folder, CopyDirectory to PersonaIcons.folder,
            CopyInfo to PersonaIcons.copy, CopySessionId to PersonaIcons.id, CopyDiagnostics to PersonaIcons.diagnostics,
            Compact to PersonaIcons.compactContext, NewMain to PersonaIcons.newConversation, SessionInfo to PersonaIcons.info,
            // Clear context: the web's mark for it; the icon set has no meaning of iOS's eraser (only its pane /clear has one).
            ClearContext to PersonaIcons.retry,
            Interrupt to PersonaIcons.interrupt,
            Developer to PersonaIcons.agents,
            Delete to PersonaIcons.delete,
        )
        assertEquals(AssistantMenuItem.entries.toSet(), expected.keys)
        for ((item, icon) in expected) assertSame(item.toString(), icon, item.icon)
        // One meaning, one glyph within each menu surface (Project sits in the title menu, CopyDirectory inside Developer).
        val developerItems = assistantDeveloperMenu(active = main, compact = true, sessionInfo = true).toSet()
        val primaryItems = expected.keys - developerItems
        assertEquals(primaryItems.size, primaryItems.map { expected.getValue(it).name }.toSet().size)
        assertEquals(developerItems.size, developerItems.map { expected.getValue(it).name }.toSet().size)
    }

    private inner class Hub : AssistantRepository, MessageSender, MainConversationSender {
        override val assistant = MutableStateFlow(AssistantSnapshot(mainSession = main, conversations = listOf(
            Session(machineId = "mac", sessionId = "main", title = "Main", assistant = true),
            Session(machineId = "mac", sessionId = "side", title = "Trip plan", assistant = true, status = "working", cwd = "~/trips"),
        )))
        override val outbox = MutableStateFlow(emptyList<OutboxMessage>())
        override suspend fun refresh() = Unit
        override suspend fun sendToMain(text: String, clientMessageId: String, draft: DraftSnapshot?) = Unit
        override suspend fun send(session: SessionKey, text: String, clientMessageId: String, clearDraft: String?) = Unit
        suspend fun start() = SessionKey("mac", "new")
    }

    private class Composer : ChatComposerService {
        val interrupted = mutableListOf<SessionKey>()
        override val deliveries = MutableStateFlow(emptyMap<String, ComposerDelivery>())
        override suspend fun upload(session: SessionKey, name: String, file: File) = error("not used")
        override suspend fun interrupt(session: SessionKey) { interrupted += session }
        override suspend fun retryRefused(clientMessageId: String, clearDraft: Boolean) = error("not used")
    }

    @Test fun theMenuCopiesInterruptsAndSaysTheLinkIsDown() {
        val hub = Hub()
        val composer = Composer()
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                CompositionLocalProvider(LocalManagerRoster provides ManagerRoster(listOf(
                    HubManager("assistant", "Helper", online = true, isDefault = true),
                ), "assistant")) {
                    AssistantScreen(navigator, hub, hub, hub::start, composerService = composer, mainConversationSender = hub,
                        requestedSession = side, connection = ConnectionState.WaitingForNetwork,
                        machines = listOf(Machine("mac", name = "MacBook", online = true)),
                        chatContent = { Text("chat:${it.sessionId}") })
                }
            }
        }
        rule.waitForIdle()
        fun menu() { rule.onNodeWithText("Persona").performClick(); rule.waitForIdle() }
        menu()
        // iOS's heading: the conversation's title and the launcher it runs on
        rule.onNodeWithText("Trip plan · claude").assertExists()
        for (item in listOf("Connection details", "Knowledge", "Details", "Back to main chat", "Interrupt", "Developer")) {
            rule.onNodeWithText(item).assertExists()
        }
        rule.onAllNodesWithText("Assistant settings").assertCountEquals(0)
        // Developer items live inside the single Developer submenu.
        rule.onNodeWithText("Copy directory").assertDoesNotExist()
        rule.onNodeWithText("Developer").performClick()
        rule.waitForIdle()
        for (item in listOf("Session info", "Copy directory", "Copy info", "Copy session ID", "Copy diagnostics")) {
            rule.onNodeWithText(item).assertExists()
        }
        rule.onNodeWithText("Copy directory").performClick()
        rule.waitForIdle()
        val clipboard = rule.activity.getSystemService(ClipboardManager::class.java)
        assertEquals("~/trips", clipboard.primaryClip?.getItemAt(0)?.text?.toString())
        menu()
        rule.onNodeWithText("Developer").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Copy info").performClick()
        rule.waitForIdle()
        val info = clipboard.primaryClip?.getItemAt(0)?.text?.toString().orEmpty()
        assertEquals("Persona assistant chat “Trip plan”", info.lines().first())
        assertEquals("To continue on that machine: cd ~/trips && claude --resume side", info.lines().last())
        menu()
        rule.onNodeWithText("Interrupt").performClick()
        rule.waitUntil(5_000) { composer.interrupted.isNotEmpty() }
        assertEquals(listOf(side), composer.interrupted)
        menu()
        rule.onNodeWithText("Connection details").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("connection-details").assertExists()
    }

    private class FakeAssistantShares : AgentShares {
        override val targetKind: ShareTargetKind = ShareTargetKind.Assistant
        override val connectedHubUrl: String = "https://persona.example.com"
        override fun requireCurrent() = Unit
        override suspend fun site() = SharingSite(
            origin = "https://persona.example.com",
            defaultOrigin = "https://persona.example.com",
            source = SharingSite.SOURCE_DEFAULT,
            ready = true,
            http = false,
            canEdit = true,
        )
        override suspend fun setSite(origin: String) = site()
        override suspend fun claimConfirm() = ShareOwnershipClaim()
        override suspend fun catalog(snapshotId: String?, cursor: String?) = ShareCatalog(
            canShare = true,
            snapshotId = "snap-asst",
            snapshotVersion = "v1",
            expiresAt = "2099-01-01T00:00:00Z",
            complete = true,
            totalMessages = 2,
            canIncludeFuture = true,
            messages = listOf(
                ShareCatalogMessage("m1", "user", "Plan the trip in ~/dir", true),
                ShareCatalogMessage("m2", "assistant", "Checked `render_markdown`.", true),
            ),
        )
        override suspend fun preview(request: SharePreviewRequest) = error("unused")
        override suspend fun previewPage(previewId: String, cursor: String) = error("unused")
        override suspend fun create(request: ShareCreateRequest) = error("unused")
        override suspend fun list() = ShareList(emptyList())
        override suspend fun get(shareId: String) = error("unused")
        override suspend fun issueLink(shareId: String) = error("unused")
        override suspend fun messages(shareId: String, cursor: String?) = error("unused")
        override suspend fun update(shareId: String, request: ShareUpdateRequest) = error("unused")
        override suspend fun revoke(shareId: String, expectedRevision: Long) = error("unused")
    }

    @Test fun titleMenuShowsShareFirstAndOpensAgentShareSheetWithoutStandaloneTopBarButton() {
        val hub = Hub()
        val openedCalls = mutableListOf<Triple<SessionKey, String, ShareTargetKind>>()
        val sharesProvider = object : AgentSharesProvider {
            override fun forSession(session: SessionKey, manager: String): AgentShares =
                forSession(session, manager, ShareTargetKind.Agent)

            override fun forSession(session: SessionKey, manager: String, kind: ShareTargetKind): AgentShares {
                openedCalls += Triple(session, manager, kind)
                return FakeAssistantShares()
            }
        }
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                CompositionLocalProvider(LocalManagerRoster provides ManagerRoster(listOf(
                    HubManager("assistant", "Helper", online = true, isDefault = true),
                ), "assistant")) {
                    AssistantScreen(
                        navigator, hub, hub, hub::start,
                        mainConversationSender = hub,
                        requestedSession = side,
                        connection = ConnectionState.Online,
                        machines = listOf(Machine("mac", name = "MacBook", online = true)),
                        agentShares = sharesProvider,
                        chatContent = { Text("chat:${it.sessionId}") },
                    )
                }
            }
        }
        rule.waitForIdle()
        // Core UI Governance (#31232): no standalone Share button in the Persona top bar.
        rule.onNodeWithContentDescription("Share conversation").assertDoesNotExist()
        rule.onNodeWithContentDescription("Share").assertDoesNotExist()

        // Persona title menu lists Share conversation first, above Details, and tapping it opens AgentShareSheet.
        rule.onNodeWithText("Persona").performClick()
        rule.waitForIdle()
        val shareTop = rule.onNodeWithText("Share conversation").assertExists().assertIsEnabled().getUnclippedBoundsInRoot().top
        val detailsTop = rule.onNodeWithText("Details").assertExists().getUnclippedBoundsInRoot().top
        assertTrue("Share conversation ($shareTop) must appear above Details ($detailsTop)", shareTop < detailsTop)

        rule.onNodeWithText("Share conversation").performClick()
        rule.waitForIdle()
        assertEquals(listOf(Triple(side, "assistant", ShareTargetKind.Assistant)), openedCalls)
        rule.onNodeWithTag("agent-share-sheet").assertExists()
        rule.onNodeWithTag("agent-share-form").assertExists()
        rule.onNodeWithText("Include work details").assertExists()
    }

    @Test fun titleMenuShareDisablesWhenOfflineAndHandlesAuthorityFailure() {
        val hub = Hub()
        val failingProvider = object : AgentSharesProvider {
            override fun forSession(session: SessionKey, manager: String): AgentShares =
                forSession(session, manager, ShareTargetKind.Agent)

            override fun forSession(session: SessionKey, manager: String, kind: ShareTargetKind): AgentShares =
                throw AgentShareFailure("authority_changed")
        }
        val online = androidx.compose.runtime.mutableStateOf(false)
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                CompositionLocalProvider(LocalManagerRoster provides ManagerRoster(listOf(
                    HubManager("assistant", "Helper", online = true, isDefault = true),
                ), "assistant")) {
                    AssistantScreen(
                        navigator, hub, hub, hub::start,
                        hubOnline = online.value,
                        mainConversationSender = hub,
                        requestedSession = side,
                        connection = if (online.value) ConnectionState.Online else ConnectionState.WaitingForNetwork,
                        machines = listOf(Machine("mac", name = "MacBook", online = true)),
                        agentShares = failingProvider,
                        chatContent = { Text("chat:${it.sessionId}") },
                    )
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithText("Persona").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Share conversation").assertExists().assertIsNotEnabled()

        online.value = true
        rule.waitForIdle()
        rule.onNodeWithText("Share conversation").assertIsEnabled().performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("agent-share-sheet").assertDoesNotExist()
    }
}
