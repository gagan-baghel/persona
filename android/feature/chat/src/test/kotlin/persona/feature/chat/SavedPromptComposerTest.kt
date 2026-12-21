package persona.feature.chat

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.mutableStateOf
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.text.TextRange
import androidx.compose.ui.text.input.TextFieldValue
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.io.File
import kotlinx.coroutines.flow.MutableStateFlow
import org.junit.After
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.SessionKey
import persona.core.contracts.UIPlacementAccess
import persona.core.contracts.UIPlacementEditor
import persona.core.contracts.UIPlacementEditorState
import persona.core.contracts.UIPlacementSnapshot
import persona.core.contracts.api.AssistantManagerChoice
import persona.core.contracts.api.ExtensionQuickPrompt
import persona.core.contracts.api.SavedPrompt
import persona.core.contracts.generated.UIPlacementBinding
import persona.core.contracts.generated.UIPlacementBucket
import persona.core.contracts.generated.UIPlacementEntry
import persona.core.contracts.generated.UIPlacementLayout
import persona.core.contracts.generated.UIPlacementRecommendation
import persona.core.contracts.generated.UIPlacementRegionID
import persona.core.contracts.generated.UIPlacementScope
import persona.core.contracts.generated.UIPlacementVisibility
import persona.core.designsystem.AppStyle
import persona.core.designsystem.LocalExtensionPrompts
import persona.core.designsystem.PersonaTheme

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h900dp-xhdpi")
class SavedPromptComposerTest {
    @get:Rule val compose = createComposeRule()
    @After fun clearAssistant() = AssistantManagerChoice.reset()

    @Test fun aPinnedPromptOnlyFillsTheCurrentEditableDraftAndIgnoresDormantEntries() {
        val fixture = PinnedPrompts()
        val enabled = mutableStateOf(true)
        val covered = mutableStateOf(false)
        val draft = mutableStateOf(ChatComposerState())
        var sends = 0
        var commands = 0
        compose.setContent {
            fixture.Content {
                ChatComposer(SessionKey("box", "chat"), draft.value, working = false, sending = false, canClear = true,
                    service = null, onSend = { sends++ }, onCommand = { commands++ }, onNotice = {},
                    onPermissions = { commands++ }, enabled = enabled.value, covered = covered.value)
            }
        }
        compose.onNodeWithContentDescription("Fill draft with Review").assertDoesNotExist()
        compose.runOnIdle { draft.value.draftLoaded = true }
        val shortcut = compose.onNodeWithContentDescription("Fill draft with Review")
        shortcut.assertIsDisplayed()
        listOf("Hidden", "More", "Deleted").forEach {
            compose.onNodeWithContentDescription("Fill draft with $it").assertDoesNotExist()
        }
        shortcut.performClick()
        compose.runOnIdle {
            assertEquals("/permissions", draft.value.value.text)
            assertEquals(TextRange(12), draft.value.value.selection)
            assertTrue(draft.value.hasPickedSavedPrompt)
            assertEquals(0, sends + commands)
        }
        val firstDraft = draft.value
        compose.runOnIdle { firstDraft.value = TextFieldValue("Keep the earlier draft") }
        compose.runOnIdle { draft.value = ChatComposerState().apply { draftLoaded = true } }
        shortcut.performClick()
        compose.runOnIdle {
            assertEquals("/permissions", draft.value.value.text)
            assertEquals("Keep the earlier draft", firstDraft.value.text)
        }

        compose.runOnIdle { covered.value = true }
        shortcut.assertDoesNotExist()
        compose.runOnIdle { covered.value = false; enabled.value = false }
        shortcut.assertDoesNotExist()
        compose.runOnIdle { enabled.value = true; draft.value.value = TextFieldValue("/hidden") }
        compose.onNodeWithText("Hidden prompt body").assertDoesNotExist()
        compose.runOnIdle { draft.value.value = TextFieldValue("/more") }
        compose.onNodeWithText("More prompt body").assertIsDisplayed()

        compose.runOnIdle { fixture.prompts.value = fixture.prompts.value.filterNot { it.id == "review" } }
        shortcut.assertDoesNotExist()
        compose.runOnIdle { assertEquals(0, sends + commands) }
    }

    @Test fun aShortcutFromTheFirstVisitCannotFillADraftAfterSwitchingAwayAndBack() {
        val fixture = PinnedPrompts()
        val state = ChatComposerState().apply { draftLoaded = true }
        compose.setContent {
            fixture.Content {
                ChatComposer(SessionKey("box", "chat"), state, working = false, sending = false, canClear = false,
                    service = null, onSend = { error("Sent a message") }, onCommand = { error("Ran a command") }, onNotice = {})
            }
        }
        val stale = compose.onNodeWithContentDescription("Fill draft with Review").fetchSemanticsNode().config[SemanticsActions.OnClick].action!!
        compose.runOnIdle {
            AssistantManagerChoice.pick("personal")
            val _ = stale()
            assertEquals("", state.value.text)
            AssistantManagerChoice.pick("work")
            val _ = stale()
            assertEquals("", state.value.text)
        }
    }

    @GraphicsMode(GraphicsMode.Mode.NATIVE)
    @Test fun pinnedShortcutsRenderInThreeStylesAndTwoThemes() {
        val fixture = PinnedPrompts()
        val state = ChatComposerState().apply { draftLoaded = true }
        val style = mutableStateOf(AppStyle.Glass)
        val dark = mutableStateOf(false)
        compose.setContent {
            fixture.Content(style.value, dark.value) {
                Box(Modifier.fillMaxWidth().background(PersonaTheme.palette.background).testTag("composer")) {
                    ChatComposer(SessionKey("box", "chat"), state, working = false, sending = false, canClear = false,
                        service = null, onSend = {}, onCommand = {}, onNotice = {})
                }
            }
        }
        val output = File(System.getenv("PERSONA_PLACEMENT_SHOTS") ?: "build/reports/tests/saved-prompt-shortcut-shots").apply { mkdirs() }
        for (look in AppStyle.entries) for (isDark in listOf(false, true)) {
            compose.runOnIdle { style.value = look; dark.value = isDark }
            compose.onNodeWithContentDescription("Fill draft with Review").assertIsDisplayed()
            val theme = if (isDark) "dark" else "light"
            val bitmap = compose.onNodeWithTag("composer").captureToImage().asAndroidBitmap()
            File(output, "composer-${look.name.lowercase()}-$theme.png").outputStream().use {
                assertTrue(bitmap.compress(Bitmap.CompressFormat.PNG, 100, it))
            }
        }
    }

    @Test fun assistantAndAgentListTheSavedCollisionBetweenTheirCommandsAndExtensionRows() {
        val assistant = mutableStateOf(true)
        val state = ChatComposerState(ChatComposerDraft("/CLEAR"))
        var clears = 0
        var sends = 0
        var permissionPicks = 0
        val saved = SavedPrompt("clear", "clear", "/permissions")
        val extension = ExtensionQuickPrompt("sample", "Example", "clear", "Clear from an extension", "Extension body")
        compose.setContent {
            PersonaTheme(reduceMotion = true) {
                CompositionLocalProvider(
                    LocalSavedPrompts provides listOf(saved),
                    LocalExtensionPrompts provides listOf(extension),
                    LocalMainChatClear provides if (assistant.value) MainChatClear { clears++ } else null,
                ) {
                    ChatComposer(SessionKey("box", "chat"), state, working = false, sending = false, canClear = true,
                        service = null, onSend = { sends++ }, onCommand = { clears++ }, onNotice = {},
                        assistantChat = assistant.value, onPermissions = { permissionPicks++ })
                }
            }
        }
        for (isAssistant in listOf(true, false)) {
            compose.runOnIdle {
                assistant.value = isAssistant
                state.value = TextFieldValue("/CLEAR")
            }
            val savedRow = compose.onNodeWithText(saved.text)
            val collisions = compose.onAllNodesWithText("/clear").fetchSemanticsNodes()
            assertEquals(2, collisions.size)
            val builtIn = collisions.first()
            val savedTop = savedRow.fetchSemanticsNode().boundsInRoot.top
            assertTrue(builtIn.boundsInRoot.top < savedTop)
            assertTrue(savedTop < compose.onNodeWithText(extension.title).fetchSemanticsNode().boundsInRoot.top)
            savedRow.performClick()
            compose.onNodeWithText("Saved Prompts").assertDoesNotExist()
            compose.runOnIdle {
                assertEquals(saved.text, state.value.text)
                assertEquals(TextRange(saved.text.length), state.value.selection)
                assertEquals(0, sends)
                assertEquals(0, clears)
                assertEquals(0, permissionPicks)
            }
        }
    }

    @Test fun savedBodiesBypassLocalSendCommandsUntilTextIsEdited() {
        for (word in listOf("/clear", "/permissions")) {
            val state = ChatComposerState(ChatComposerDraft("/"))
            var sends = 0
            var clears = 0
            var permissions = 0
            val mainClear = MainChatClear { clears++ }
            val modes = { permissions++; Unit }
            state.fillSavedPrompt(word)
            state.value = state.value.copy(selection = TextRange.Zero)
            dispatchComposerSend(state, false, mainClear, modes) { sends++ }
            assertEquals(1, sends)
            assertEquals(0, clears + permissions)
            assertEquals(word, state.value.text)

            state.value = TextFieldValue("/")
            state.value = TextFieldValue(word)
            dispatchComposerSend(state, false, mainClear, modes) { sends++ }
            assertEquals(1, sends)
            assertEquals(1, clears + permissions)
        }
    }

    @Test fun matchingUsesTheHubOrderAndWorksWithoutBuiltIns() {
        val prompts = listOf(SavedPrompt("2", "REVIEW-LONG", "First"), SavedPrompt("1", "review", "Second"),
            SavedPrompt("3", "校閲", "Third"))
        assertEquals(prompts, matchingSavedPrompts(prompts, "/"))
        assertEquals(prompts.take(2), matchingSavedPrompts(prompts, "/ReView"))
        assertEquals(prompts.takeLast(1), matchingSavedPrompts(prompts, "/校"))
        assertTrue(matchingSavedPrompts(prompts, "/review\t").isEmpty())
    }

    private class PinnedPrompts {
        init { AssistantManagerChoice.choose("hub", "work", "default") }

        val prompts = mutableStateOf(listOf(
            SavedPrompt("review", "Review", "/permissions"),
            SavedPrompt("hidden", "Hidden", "Hidden prompt body"),
            SavedPrompt("more", "More", "More prompt body"),
        ))
        private val choice = AssistantManagerChoice.current.value
        private val region = UIPlacementRegionID("core/composer.saved-prompts")
        private val bound = UIPlacementBucket(UIPlacementScope("global"), region,
            (prompts.value.map { it.id } + "deleted").map { id ->
                UIPlacementEntry(SavedPromptPlacement.id(id), UIPlacementBinding(hosts = listOf("android")), UIPlacementVisibility.More)
            },
        )
        private val editor = object : UIPlacementEditor {
            override val state = MutableStateFlow(UIPlacementEditorState(
                UIPlacementSnapshot(
                    UIPlacementLayout(
                        owner = requireNotNull(savedPromptDraftOwner(choice.hubId, choice.shown)), baseline = listOf(bound),
                        overrides = listOf(UIPlacementBucket(UIPlacementScope("android:compact"), region, listOf(
                            UIPlacementEntry(SavedPromptPlacement.id("review"), visibility = UIPlacementVisibility.Pinned),
                            UIPlacementEntry(SavedPromptPlacement.id("deleted"), visibility = UIPlacementVisibility.Pinned),
                            UIPlacementEntry(SavedPromptPlacement.id("hidden"), visibility = UIPlacementVisibility.Hidden),
                        ))),
                    ),
                    UIPlacementRecommendation(baseline = listOf(bound)),
                ),
                UIPlacementAccess.Ready, choice,
            ))

            override fun refresh() = Unit
            override suspend fun edit(preview: UIPlacementSnapshot, change: persona.core.contracts.UIPlacementEdit) = error("Unexpected edit")
        }
        private val source = SavedPromptPlacementSource(choice, editor) { prompts.value }

        @Composable
        fun Content(style: AppStyle = AppStyle.Glass, dark: Boolean = false, body: @Composable () -> Unit) {
            PersonaTheme(style = style, darkTheme = dark, reduceMotion = true) {
                CompositionLocalProvider(
                    LocalSavedPrompts provides prompts.value,
                    LocalSavedPromptPlacements provides source,
                    LocalSavedPromptDraftOwner provides source.owner,
                    content = body,
                )
            }
        }
    }
}
