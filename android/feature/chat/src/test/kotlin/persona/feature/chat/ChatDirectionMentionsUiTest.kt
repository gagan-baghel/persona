package persona.feature.chat

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.mutableStateOf
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.platform.UriHandler
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.text.TextRange
import androidx.compose.ui.text.input.TextFieldValue
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.io.File
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.Direction
import persona.core.contracts.DirectionTree
import persona.core.contracts.ExternalDirection
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AssistantSnapshot
import persona.core.contracts.api.DraftUploadState
import persona.core.designsystem.MessageContextGroup
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w360dp-h740dp-xhdpi")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class ChatDirectionMentionsUiTest {
    @get:Rule
    val rule = createComposeRule()

    private val mainKey = SessionKey("example-hub", "main")
    private val releaseSession = Session(
        machineId = "example-hub",
        sessionId = "release-direction",
        title = "Release planning",
        assistant = true,
        lastText = "The preview is ready for final review.",
    )
    private val designSession = Session(
        machineId = "example-hub",
        sessionId = "design-direction",
        title = "Design review",
        assistant = true,
        lastText = "Spacing tokens updated across all views.",
    )
    private val agentSession = Session(
        machineId = "example-hub",
        sessionId = "weather-agent",
        title = "Weather app",
        cwd = "/w/weather",
        agent = "claude",
        assistant = false,
        updatedAt = "2026-12-10T10:00:00Z",
        lastText = "All unit tests pass.",
    )

    private fun fixtureSnapshot(chinese: Boolean = false): AssistantSnapshot {
        val releaseName = if (chinese) "发版评审" else "Release Review" // i18n-ignore: synthetic test fixture
        val designName = if (chinese) "设计评审" else "Design Systems" // i18n-ignore: synthetic test fixture
        val externalName = if (chinese) "外部协作" else "External Review" // i18n-ignore: synthetic test fixture
        val release = if (chinese) releaseSession.copy(
            title = "发版规划", // i18n-ignore: synthetic test fixture
            lastText = "预览版本已就绪，可以开始终审。", // i18n-ignore: synthetic test fixture
        ) else releaseSession
        val design = if (chinese) designSession.copy(
            title = "界面评审", // i18n-ignore: synthetic test fixture
            lastText = "已完成所有页面间距调整。", // i18n-ignore: synthetic test fixture
        ) else designSession
        return AssistantSnapshot(
            mainSession = mainKey,
            conversations = listOf(
                Session(machineId = mainKey.machineId, sessionId = mainKey.sessionId, title = "Assistant", assistant = true),
                release,
                design,
            ),
            leaders = listOf(release.sessionId, design.sessionId, "external-direction"),
            directionNames = mapOf(
                release.sessionId to releaseName,
                design.sessionId to designName,
                "external-direction" to externalName,
            ),
            directionTree = DirectionTree(
                directions = listOf(
                    Direction(id = release.sessionId, name = releaseName),
                    Direction(id = design.sessionId, name = designName),
                    Direction(
                        id = "external-direction",
                        name = externalName,
                        external = ExternalDirection(machineId = agentSession.machineId, sessionId = agentSession.sessionId),
                    ),
                ),
            ),
        )
    }

    @Composable
    private fun ComposerHost(
        composer: ChatComposerState,
        contexts: List<ChatLinkContext>,
        onContextsChange: (List<ChatLinkContext>) -> Unit,
        directions: List<DirectionMention>,
        dark: Boolean = false,
        onSend: () -> Unit = {},
    ) {
        PersonaTheme(darkTheme = dark, reduceMotion = true) {
            Box(
                Modifier
                    .fillMaxSize()
                    .background(PersonaTheme.palette.background)
                    .padding(Tokens.Space.s)
                    .testTag("direction-mention-page"),
                contentAlignment = Alignment.BottomCenter,
            ) {
                ChatComposer(
                    session = mainKey,
                    state = composer,
                    working = false,
                    sending = false,
                    canClear = false,
                    service = null,
                    onSend = onSend,
                    onCommand = {},
                    onNotice = {},
                    extraContent = contexts.isNotEmpty(),
                    assistantChat = true,
                    mentions = ComposerMentions(
                        files = emptyList(),
                        cwd = "",
                        sessions = listOf(agentSession),
                        except = mainKey,
                        directions = directions,
                    ),
                    onMention = { ref -> onContextsChange(withMention(contexts, ref)) },
                    accessory = if (contexts.isEmpty()) null else ({
                        ComposerContextCards(contexts) { removed ->
                            onContextsChange(contexts - removed.toSet())
                        }
                    }),
                )
            }
        }
    }

    private fun type(composer: ChatComposerState, text: String, caret: Int = text.length) {
        rule.runOnUiThread { composer.value = TextFieldValue(text, TextRange(caret)) }
        rule.waitForIdle()
    }

    @Test
    fun atPanelAndPlusMenuOfferDirectionsInsertCardsAndCoexistWithAgentQuote() {
        val composer = ChatComposerState()
        val contexts = mutableStateOf<List<ChatLinkContext>>(emptyList())
        val directions = fixtureSnapshot().directionMentions(liveSessions = listOf(agentSession), current = mainKey)
        var sentCount = 0

        rule.setContent {
            ComposerHost(
                composer = composer,
                contexts = contexts.value,
                onContextsChange = { contexts.value = it },
                directions = directions,
                onSend = { sentCount++ },
            )
        }

        // @ panel shows Directions group separately from Agent sessions and filters by query.
        type(composer, "@")
        rule.onNodeWithText("Directions").assertIsDisplayed()
        rule.onNodeWithText("Release Review").assertIsDisplayed()
        rule.onNodeWithText("External Review").assertIsDisplayed()
        rule.onNodeWithText("Weather app").assertIsDisplayed()

        type(composer, "@ext")
        rule.onNodeWithText("External Review").assertIsDisplayed()
        assertEquals(0, rule.onAllNodesWithText("Release Review").fetchSemanticsNodes().size)

        // Pick external direction; it inserts a removable quote card and clears @ext.
        rule.onNodeWithText("External Review").performClick()
        rule.waitForIdle()
        assertEquals("", composer.value.text)
        rule.onNodeWithTag("direction-context-card-external-direction").assertIsDisplayed()
        rule.onNodeWithText("Quoting direction External Review").assertIsDisplayed()

        // Pick underlying Agent session via the + menu; both coexist without overwriting each other.
        rule.onNodeWithContentDescription("Add attachments and quick messages").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Mention a file or session").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Directions").assertIsDisplayed()
        rule.onNodeWithText("Weather app").performClick()
        rule.waitForIdle()

        assertEquals(2, contexts.value.size)
        rule.onNodeWithText("Quoting direction External Review").assertIsDisplayed()
        rule.onNodeWithText("Quoting session Weather app").assertIsDisplayed()

        // Removing the direction card leaves the Agent session quote intact.
        rule.onAllNodesWithText("Remove")[0].performClick()
        rule.waitForIdle()
        assertEquals(1, contexts.value.size)
        assertEquals(null, contexts.value.single().directionId)

        // Re-pick Release Review from + menu and send with attached photo; recipient stays current Assistant chat.
        rule.onNodeWithContentDescription("Add attachments and quick messages").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Mention a file or session").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Release Review").performClick()
        rule.waitForIdle()
        rule.runOnUiThread {
            composer.value = TextFieldValue("Please check this screenshot", TextRange(28))
            composer.attachments = listOf(
                ComposerAttachment(
                    id = "shot-1",
                    name = "screen.png",
                    uri = "content://example/screen.png",
                    image = true,
                    path = "/tmp/screen.png",
                    uploadState = DraftUploadState.Uploaded,
                ),
            )
        }
        rule.waitForIdle()
        rule.onNodeWithContentDescription("Send").performClick()
        rule.waitForIdle()
        assertEquals(1, sentCount)
    }

    @Test
    fun agentChatDoesNotRenderDirectionsSection() {
        val composer = ChatComposerState()
        rule.setContent {
            ComposerHost(
                composer = composer,
                contexts = emptyList(),
                onContextsChange = {},
                directions = emptyList(),
            )
        }
        type(composer, "@")
        rule.onNodeWithText("Weather app").assertIsDisplayed()
        assertEquals(0, rule.onAllNodesWithText("Directions").fetchSemanticsNodes().size)
    }

    @Test
    fun tappingSentDirectionContextOpensLinkedConversationUrl() {
        val opened = mutableListOf<String>()
        val uriHandler = object : UriHandler {
            override fun openUri(uri: String) {
                opened += uri
            }
        }
        val directions = fixtureSnapshot().directionMentions(liveSessions = listOf(agentSession), current = mainKey)
        val wire = linkMessage(
            "Check this update",
            listOf(directionQuote(directions.first(), androidx.test.core.app.ApplicationProvider.getApplicationContext<android.content.Context>().resources)),
            androidx.test.core.app.ApplicationProvider.getApplicationContext<android.content.Context>().resources,
        )
        val parsed = messageModel(wire, user = true)

        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true) {
                CompositionLocalProvider(LocalUriHandler provides uriHandler) {
                    Column(Modifier.fillMaxWidth().background(PersonaTheme.palette.background)) {
                        MessageContextGroup(parsed.contexts, "msg-1/contexts", uriHandler::openUri)
                    }
                }
            }
        }
        rule.onNodeWithText("Context · Release Review").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Open").performClick()
        rule.waitForIdle()
        assertEquals(listOf("persona://session/example-hub/release-direction"), opened)
        assertTrue(ChatLinks.appLink(opened.single()) == ChatAppLink.Session("example-hub", "release-direction"))
    }

    private fun maybeSaveShot(fileName: String) {
        val dir = (System.getenv("PERSONA_DIRECTION_SHOTS") ?: System.getProperty("persona.shots"))
            ?.takeIf(String::isNotBlank)?.let(::File) ?: return
        dir.mkdirs()
        File(dir, fileName).outputStream().use { out ->
            rule.onNodeWithTag("direction-mention-page")
                .captureToImage()
                .asAndroidBitmap()
                .compress(Bitmap.CompressFormat.PNG, 100, out)
        }
    }

    @Test
    @Config(sdk = [35], qualifiers = "en-w360dp-h740dp-xhdpi")
    fun shotEnLightMentionMenu() {
        val composer = ChatComposerState()
        val directions = fixtureSnapshot(chinese = false).directionMentions(liveSessions = listOf(agentSession), current = mainKey)
        rule.setContent {
            ComposerHost(composer, emptyList(), {}, directions, dark = false)
        }
        type(composer, "Compare with @")
        rule.onNodeWithText("Directions").assertIsDisplayed()
        rule.onNodeWithText("Release Review").assertIsDisplayed()
        maybeSaveShot("en-light-mention-menu.png")
    }

    @Test
    @Config(sdk = [35], qualifiers = "en-w360dp-h740dp-xhdpi")
    fun shotEnLightQuotedComposer() {
        val composer = ChatComposerState()
        val contexts = mutableStateOf<List<ChatLinkContext>>(emptyList())
        val directions = fixtureSnapshot(chinese = false).directionMentions(liveSessions = listOf(agentSession), current = mainKey)
        rule.setContent {
            ComposerHost(composer, contexts.value, { contexts.value = it }, directions, dark = false)
        }
        type(composer, "@release")
        rule.onNodeWithText("Release Review").performClick()
        rule.waitForIdle()
        type(composer, "@weather")
        rule.onNodeWithText("Weather app").performClick()
        rule.waitForIdle()
        type(composer, "Compare the latest status with this screenshot.")
        rule.onNodeWithText("Quoting direction Release Review").assertIsDisplayed()
        rule.onNodeWithText("Quoting session Weather app").assertIsDisplayed()
        maybeSaveShot("en-light-quoted-composer.png")
    }

    @Test
    @Config(sdk = [35], qualifiers = "zh-rCN-w360dp-h740dp-xhdpi")
    fun shotZhDarkMentionMenu() {
        val composer = ChatComposerState()
        val directions = fixtureSnapshot(chinese = true).directionMentions(liveSessions = listOf(agentSession), current = mainKey)
        rule.setContent {
            ComposerHost(composer, emptyList(), {}, directions, dark = true)
        }
        type(composer, "结合 @")
        rule.onNodeWithText("方向").assertIsDisplayed()
        rule.onNodeWithText("发版评审").assertIsDisplayed()
        maybeSaveShot("zh-dark-mention-menu.png")
    }

    @Test
    @Config(sdk = [35], qualifiers = "zh-rCN-w360dp-h740dp-xhdpi")
    fun shotZhDarkQuotedComposer() {
        val composer = ChatComposerState()
        val contexts = mutableStateOf<List<ChatLinkContext>>(emptyList())
        val directions = fixtureSnapshot(chinese = true).directionMentions(liveSessions = listOf(agentSession), current = mainKey)
        rule.setContent {
            ComposerHost(composer, contexts.value, { contexts.value = it }, directions, dark = true)
        }
        type(composer, "@发版")
        rule.onNodeWithText("发版评审").performClick()
        rule.waitForIdle()
        type(composer, "@weather")
        rule.onNodeWithText("Weather app").performClick()
        rule.waitForIdle()
        type(composer, "请结合这个方向的最新进展核对一下截图。")
        rule.onNodeWithText("引用方向 发版评审").assertIsDisplayed()
        rule.onNodeWithText("引用会话 Weather app").assertIsDisplayed()
        maybeSaveShot("zh-dark-quoted-composer.png")
    }
}
