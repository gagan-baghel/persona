package persona.feature.chat

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.runtime.Composable
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.hasContentDescription
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.text.TextRange
import androidx.compose.ui.text.input.TextFieldValue
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ChatSnapshot
import persona.core.contracts.api.SkillCatalogApi
import persona.core.contracts.api.SkillCatalogEntry
import persona.core.contracts.api.SkillCatalogResponse
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import persona.core.domain.skillContext
import persona.core.domain.skillDraft
import java.io.File
import java.nio.file.Files

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class ChatSkillAutocompleteShotsTest {
    @get:Rule val rule = createComposeRule()

    private companion object {
        val output by lazy {
            val base = (System.getProperty("persona.shots") ?: System.getenv("PERSONA_SHOTS"))
                ?.takeIf(String::isNotBlank)?.let(::File)
            if (base == null) Files.createTempDirectory("persona-chat-skill-autocomplete-shots-").toFile()
            else base.also { it.mkdirs() }
        }
    }

    private val sessionKey = SessionKey("mac-studio", "sess-1")
    private val otherSession = Session(
        sessionId = "sess-other",
        machineId = "mac-studio",
        title = "Release checklist",
        cwd = "/workspace/app",
        agent = "claude",
    )
    private val sampleSkills = listOf(
        SkillCatalogEntry("sk-review", "review", "Inspect security boundaries and diff risks", "project · ."),
        SkillCatalogEntry("sk-compact", "compact-notes", "Summarize long design threads cleanly", "user"),
        SkillCatalogEntry("sk-release", "release-check", "Verify build, changelog, and tags", "project · ."),
    )

    private val composer = ChatComposerState()

    @Composable
    private fun ComposerHost(
        skills: MentionSkills?,
        dark: Boolean = false,
        assistantChat: Boolean = false,
    ) {
        PersonaTheme(style = AppStyle.Glass, darkTheme = dark, reduceMotion = true) {
            Box(
                Modifier
                    .fillMaxSize()
                    .background(PersonaTheme.palette.background)
                    .testTag("skill-composer-page"),
                contentAlignment = Alignment.BottomCenter,
            ) {
                ChatComposer(
                    session = sessionKey,
                    state = composer,
                    working = false,
                    sending = false,
                    canClear = true,
                    service = null,
                    onSend = {},
                    onCommand = {},
                    onNotice = {},
                    assistantChat = assistantChat,
                    mentions = ComposerMentions(
                        files = listOf("/workspace/app/Main.kt"),
                        cwd = "/workspace/app",
                        sessions = listOf(otherSession),
                        except = sessionKey,
                        skills = skills,
                    ),
                )
            }
        }
    }

    private fun type(text: String, caret: Int = text.length) {
        rule.runOnUiThread { composer.value = TextFieldValue(text, TextRange(caret)) }
        rule.waitForIdle()
    }

    private fun saveShot(name: String) {
        File(output, "$name.png").outputStream().use { out ->
            rule.onNodeWithTag("skill-composer-page")
                .captureToImage()
                .asAndroidBitmap()
                .compress(Bitmap.CompressFormat.PNG, 100, out)
        }
    }

    @Test fun slashBareDoesNotFetchAndKeywordListsCommandsThenRankedSkillsAndAddsChip() {
        var reads = 0
        val source = MentionSkills("env-slash") {
            reads++
            SkillCatalogResponse(1, sampleSkills, complete = true)
        }
        rule.setContent { ComposerHost(source) }

        // Bare "/" stays command-only and triggers zero skill catalog requests.
        type("/")
        rule.onNodeWithText("/compact").assertIsDisplayed()
        assertEquals(0, reads)

        // Keyword after "/" fetches once across successive keystrokes, listing built-in commands + ranked skills.
        type("/co")
        rule.onNodeWithText("/compact").assertIsDisplayed()
        rule.onNodeWithText("compact-notes").assertIsDisplayed()
        type("/comp")
        rule.onNodeWithText("/compact").assertIsDisplayed()
        rule.onNodeWithText("compact-notes").assertIsDisplayed()
        assertEquals(1, reads)

        // Picking a skill clears "/comp" and attaches a removable skill chip serialized as <persona-context kind="skill">.
        rule.onNodeWithText("compact-notes").performClick()
        rule.waitForIdle()
        assertEquals("", composer.value.text)
        assertEquals(listOf("skill:sk-compact"), composer.skills.map { it.id })
        rule.onNodeWithTag("chat-skill-chip-sk-compact").assertIsDisplayed()
        assertTrue(composer.message().contains("""<persona-context kind="skill" title="compact-notes" url="" ref="sk-compact">"""))
    }

    @Test fun mentionListsSkillsFiltersDeduplicatesRemovesAndEditMessageRestoresChips() {
        var reads = 0
        val source = MentionSkills("env-mention") {
            reads++
            SkillCatalogResponse(1, sampleSkills, complete = true)
        }
        rule.setContent { ComposerHost(source) }

        type("Please @")
        rule.onNodeWithText("Skills").assertIsDisplayed()
        rule.onNodeWithText("review").assertIsDisplayed()
        rule.onNodeWithText("Main.kt").assertIsDisplayed()
        assertEquals(1, reads)

        // Filtering by description matches "review" without issuing another catalog fetch.
        type("Please @security")
        rule.onNodeWithText("review").assertIsDisplayed()
        rule.onNodeWithText("release-check").assertDoesNotExist()
        assertEquals(1, reads)

        rule.onNodeWithText("review").performClick()
        rule.waitForIdle()
        assertEquals("Please ", composer.value.text)
        assertEquals(listOf("skill:sk-review"), composer.skills.map { it.id })

        // Picking the same skill id again deduplicates to one chip.
        type("Please @rev")
        rule.onNode(hasContentDescription("Inspect security boundaries", substring = true)).performClick()
        rule.waitForIdle()
        assertEquals(1, composer.skills.size)

        // Tapping the chip removes it.
        rule.onNodeWithTag("chat-skill-chip-sk-review").performClick()
        rule.waitForIdle()
        assertTrue(composer.skills.isEmpty())

        // Editing a historical message containing a skill context + non-skill context restores only the skill chip.
        val nonSkill = "<persona-context kind=\"context\" title=\"Notes\" url=\"\">\nKeep verbatim\n</persona-context>"
        val encoded = "$nonSkill\n" + skillDraft(listOf(skillContext(sampleSkills[0])), "Check @review prose")
        rule.runOnUiThread { composer.editMessage(encoded) }
        rule.waitForIdle()
        assertEquals(listOf("skill:sk-review"), composer.skills.map { it.id })
        assertEquals("$nonSkill\n\nCheck @review prose", composer.value.text)
        rule.onNodeWithTag("chat-skill-chip-sk-review").assertIsDisplayed()
    }

    @Test fun catalogStatesLoadingPartialErrorUnsupportedVersionAndEnvSwitchDiscardLateResponses() {
        val pendingA = CompletableDeferred<SkillCatalogResponse?>()
        val pendingB = CompletableDeferred<SkillCatalogResponse?>()
        val activeSource = mutableStateOf(
            MentionSkills("env-a") { pendingA.await() },
        )
        rule.setContent { ComposerHost(activeSource.value) }

        // Loading state stays quiet while keeping built-in commands visible.
        type("/co")
        rule.onNodeWithText("/compact").assertIsDisplayed()
        rule.onNodeWithTag("chat-skill-catalog-status").assertIsDisplayed()

        // Switching environment before env-a completes discards env-a's late answer.
        rule.runOnUiThread {
            activeSource.value = MentionSkills("env-b") { pendingB.await() }
        }
        rule.waitForIdle()
        pendingB.complete(
            SkillCatalogResponse(
                catalogVersion = 1,
                skills = listOf(SkillCatalogEntry("sk-b", "compact-from-b", "From B", "user")),
                complete = false,
            ),
        )
        rule.waitForIdle()
        rule.onNodeWithText("compact-from-b").assertIsDisplayed()
        rule.onNodeWithText("Verified local skills only. This runtime may have additional skills.").assertIsDisplayed()

        pendingA.complete(
            SkillCatalogResponse(
                catalogVersion = 1,
                skills = listOf(SkillCatalogEntry("sk-a", "compact-from-a", "Stale A", "user")),
                complete = true,
            ),
        )
        rule.waitForIdle()
        rule.onNodeWithText("compact-from-b").assertIsDisplayed()
        rule.onNodeWithText("compact-from-a").assertDoesNotExist()

        // Unsupported catalog_version != 1 degrades to quiet error without crashing or hiding commands.
        rule.runOnUiThread {
            activeSource.value = MentionSkills("env-v2") {
                SkillCatalogResponse(2, sampleSkills, complete = true)
            }
        }
        rule.waitForIdle()
        rule.onNodeWithText("/compact").assertIsDisplayed()
        rule.onNodeWithText("Skills unavailable here. Ordinary chat and other references still work.").assertIsDisplayed()
        rule.onNodeWithText("compact-notes").assertDoesNotExist()
    }

    @Test fun olderHubNullCatalogDegradesSilentlyWithoutDisruptingSlashOrMention() {
        val legacySource = MentionSkills("env-legacy-404") { null }
        rule.setContent { ComposerHost(legacySource) }

        type("/co")
        rule.onNodeWithText("/compact").assertIsDisplayed()
        rule.onNodeWithTag("chat-skill-catalog-status").assertDoesNotExist()

        type("Check @Main")
        rule.onNodeWithText("Main.kt").assertIsDisplayed()
        rule.onNodeWithTag("chat-skill-catalog-status").assertDoesNotExist()
    }

    @Test fun loadRestoresSkillChipsWithoutLeakingXmlWhenHasPickedSavedPromptIsTrue() {
        val original = ChatComposerState()
        val pickedSkill = skillContext(sampleSkills[0])
        original.addSkill(pickedSkill)
        original.fillSavedPrompt("Summarize this sprint cleanly")
        assertTrue(original.hasPickedSavedPrompt)

        // ChatDraftEditor persists skill chips ahead of draft.text via skillDraft(...).
        val persistedText = skillDraft(original.draft.skills, original.draft.text)
        val reloaded = ChatComposerState()
        reloaded.load(
            ChatComposerDraft(
                text = persistedText,
                hasPickedSavedPrompt = true,
            ),
        )

        assertEquals("Summarize this sprint cleanly", reloaded.value.text)
        assertEquals(listOf(pickedSkill), reloaded.skills)
        assertTrue(reloaded.hasPickedSavedPrompt)

        // Also deduplicates when draft.skills already carries the same skill id.
        val dedupReloaded = ChatComposerState()
        dedupReloaded.load(
            ChatComposerDraft(
                text = persistedText,
                hasPickedSavedPrompt = true,
                skills = listOf(pickedSkill),
            ),
        )
        assertEquals("Summarize this sprint cleanly", dedupReloaded.value.text)
        assertEquals(listOf(pickedSkill), dedupReloaded.skills)
    }

    @Test fun reopeningPickerAfterErrorTransitionsToLoadingBeforeRecovering() {
        var reads = 0
        val retryResponse = CompletableDeferred<SkillCatalogResponse?>()
        val source = MentionSkills("env-retry") {
            reads++
            if (reads == 1) throw IllegalStateException("temporary hub error")
            retryResponse.await()
        }
        rule.setContent { ComposerHost(source) }

        // First open fails and displays the quiet error line.
        type("/co")
        rule.onNodeWithText("Skills unavailable here. Ordinary chat and other references still work.").assertIsDisplayed()
        assertEquals(1, reads)

        // Close picker, then reopen: retry must immediately show Loading (never stale Error).
        type("plain text")
        type("/co")
        rule.onNodeWithText("Loading skills for this environment…").assertIsDisplayed()
        rule.onNodeWithText("Skills unavailable here. Ordinary chat and other references still work.").assertDoesNotExist()
        assertEquals(2, reads)

        // Once retry succeeds, skills appear and the status line clears.
        retryResponse.complete(SkillCatalogResponse(1, sampleSkills, complete = true))
        rule.waitForIdle()
        rule.onNodeWithText("compact-notes").assertIsDisplayed()
        rule.onNodeWithTag("chat-skill-catalog-status").assertDoesNotExist()
        assertEquals(2, reads)
    }

    @Test fun conversationLauncherOverridesSessionLauncherAndUpdatesSkillEnvKey() {
        assertEquals("codex", resolveSkillLauncher("codex", "claude"))
        assertEquals("claude", resolveSkillLauncher("  ", "claude"))
        assertEquals("claude", resolveSkillLauncher(null, "claude"))
        assertNull(resolveSkillLauncher(null, ""))

        val claudeKey = skillCatalogEnvironmentKey("hub-1", "mac", "/app", "assistant", "s1", "claude", "claude", true)
        val codexKey = skillCatalogEnvironmentKey("hub-1", "mac", "/app", "assistant", "s1", "codex", "claude", true)
        assertNotEquals(claudeKey, codexKey)

        val seenLaunchers = mutableListOf<String?>()
        val fakeApi = object : SkillCatalogApi {
            override suspend fun assistantSkills(
                machineId: String,
                sessionId: String?,
                launcher: String?,
                manager: String?,
            ): SkillCatalogResponse {
                seenLaunchers += launcher
                return SkillCatalogResponse(1, sampleSkills, complete = true)
            }
        }
        val assistantSession = Session(
            sessionId = "main",
            machineId = "mac-studio",
            title = "Persona",
            cwd = "/workspace/app",
            assistant = true,
            launcher = "claude",
            manager = "assistant",
        )
        val overrideLauncher = mutableStateOf<String?>(null)
        var capturedSkills: MentionSkills? = null
        rule.setContent {
            val scope = rememberCoroutineScope()
            val links = rememberChatPageLinks(
                key = assistantSession.key,
                chrome = ChatChromeBindings(skillCatalog = fakeApi, hubScope = "hub-1"),
                renderStyle = ChatRenderStyle.Assistant,
                scope = scope,
                snapshot = ChatSnapshot(),
                sessionList = listOf(assistantSession),
                machines = emptyList(),
                readOnly = false,
                session = assistantSession,
                canSend = true,
                machine = null,
                tasks = null,
                taskTodos = emptyList(),
                taskAgentSessions = emptyMap(),
                glass = true,
                taskHost = null,
                conversationLauncher = overrideLauncher.value,
            )
            capturedSkills = links.mentions?.skills
        }
        rule.waitForIdle()

        val initialSkills = requireNotNull(capturedSkills)
        runBlocking { initialSkills.load() }
        assertEquals(listOf<String?>("claude"), seenLaunchers)

        rule.runOnUiThread { overrideLauncher.value = "codex" }
        rule.waitForIdle()
        val switchedSkills = requireNotNull(capturedSkills)
        assertNotEquals(initialSkills.environmentKey, switchedSkills.environmentKey)
        runBlocking { switchedSkills.load() }
        assertEquals(listOf<String?>("claude", "codex"), seenLaunchers)
    }

    @Test fun shotSlashSkillsLight360dp() {
        val source = MentionSkills("shot-slash-light") {
            SkillCatalogResponse(1, sampleSkills, complete = false)
        }
        rule.setContent { ComposerHost(source, dark = false) }
        type("/co")
        rule.onNodeWithText("compact-notes").assertIsDisplayed()
        saveShot("slash-skills-light-360dp")
    }

    @Test fun shotSlashSkillsDark360dp() {
        val source = MentionSkills("shot-slash-dark") {
            SkillCatalogResponse(1, sampleSkills, complete = false)
        }
        rule.setContent { ComposerHost(source, dark = true) }
        type("/co")
        rule.onNodeWithText("compact-notes").assertIsDisplayed()
        saveShot("slash-skills-dark-360dp")
    }

    @Test fun shotMentionSkillsAndChipLight360dp() {
        val source = MentionSkills("shot-mention-light") {
            SkillCatalogResponse(1, sampleSkills, complete = true)
        }
        rule.setContent { ComposerHost(source, dark = false) }
        rule.runOnUiThread {
            composer.addSkill(skillContext(sampleSkills[0]))
            composer.value = TextFieldValue("Check @", TextRange(7))
        }
        rule.waitForIdle()
        rule.onNodeWithTag("chat-skill-chip-sk-review").assertIsDisplayed()
        rule.onNodeWithText("release-check").assertIsDisplayed()
        saveShot("mention-skills-chip-light-360dp")
    }

    @Test
    @Config(sdk = [35], qualifiers = "zh-rCN-w360dp-h780dp-xhdpi")
    fun shotSlashAndChipZhCn360dp() {
        val zhSkills = listOf(
            SkillCatalogEntry("sk-review", "review", "检查安全边界与改动风险", "项目 · ."),
            SkillCatalogEntry("sk-compact", "compact-notes", "压缩长讨论并整理要点", "个人"),
        )
        val source = MentionSkills("shot-zh") {
            SkillCatalogResponse(1, zhSkills, complete = false)
        }
        rule.setContent { ComposerHost(source, dark = false) }
        rule.runOnUiThread {
            composer.addSkill(skillContext(zhSkills[0]))
            composer.value = TextFieldValue("/co", TextRange(3))
        }
        rule.waitForIdle()
        rule.onNodeWithTag("chat-skill-chip-sk-review").assertIsDisplayed()
        rule.onNodeWithText("compact-notes").assertIsDisplayed()
        saveShot("slash-skills-chip-zh-360dp")
    }
}
