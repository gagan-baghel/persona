package persona.feature.inbox

import androidx.compose.runtime.*
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.StateRestorationTester
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.test.ext.junit.runners.AndroidJUnit4
import android.graphics.Bitmap
import java.io.File
import java.io.IOException
import kotlinx.coroutines.test.runTest
import kotlinx.coroutines.test.runCurrent
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.*
import persona.core.designsystem.PersonaTheme
import persona.core.inbox.*

private class PickerDirectory : HandOffDirectory {
    val titles = listOf("Project planning", "Design notes", "Weekly review", "Release checklist", "Reading list", "Product feedback")
    val chats = titles.mapIndexed { i, name ->
        HandOffRow(HandOffTarget("desk", "c$i", name, "Workstation", HandOffKind.Conversation, "assistant"),
            if (i == 1) HandOffBlock.Archived else null, rank = if (i < 2) i else Int.MAX_VALUE)
    }
    val attempts = mutableListOf<Pair<String, Boolean>>()
    var lookupFailed = false
    override suspend fun list(record: InboxRecord, agents: Boolean) = if (!agents) chats else (1..15).map {
        HandOffRow(HandOffTarget("desk", "a$it", "Workspace $it", "Workstation", manager = "assistant"),
            session = Session("desk", "a$it", title = "Workspace $it", status = "idle"))
    }
    override suspend fun search(record: InboxRecord, query: String) = AssistantSearchAnswer(results = listOf(
        AssistantSearchResult(machineId = "desk", sessionId = "c0", hits = listOf(AssistantSearchHit(snippet = "A milestone from last month"))),
        AssistantSearchResult(machineId = "other", sessionId = "c2", title = "Wrong device"),
        AssistantSearchResult(machineId = "desk", sessionId = "unlisted", title = "Not offered"),
    ))
    override suspend fun resolve(record: InboxRecord, stored: String): HandOffTarget {
        if (lookupFailed) throw IOException()
        return list(record, stored.startsWith("agent:")).single { it.target.stored == stored }.target
    }
    override suspend fun sendChat(record: InboxRecord, target: HandOffTarget, text: String, id: String, checkOnly: Boolean): SessionKey {
        attempts += id to checkOnly
        if (!checkOnly) throw HandOffUnknown()
        return SessionKey(target.machineId, target.sessionId)
    }
}

@OptIn(kotlinx.coroutines.ExperimentalCoroutinesApi::class)
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h900dp-xhdpi")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class HandOffPickerTest {
    @get:Rule val rule = createComposeRule()
    private val directory = PickerDirectory()
    private val repo = HandOffBarTestRepository(handOffDirectory = directory)
    private val resources get() = androidx.test.core.app.ApplicationProvider.getApplicationContext<android.content.Context>().resources

    @Test fun moreOmitsFirstFiveButBothTitleAndHistorySearchIncludeThem() = runTest {
        val all = directory.chats
        assertEquals(all.take(5), handOffRows(all, false, "", null))
        assertEquals(all.drop(5), handOffRows(all, true, " ", null))
        assertEquals(all.take(1), handOffRows(all, true, "PLANNING", null))
        val match = handOffRows(all, true, "milestone", directory.search(repo.record, "milestone")).single()
        assertEquals("c0", match.target.sessionId)
        assertEquals("A milestone from last month", match.snippet)
    }

    @Test fun wholeAgentGroupUsesRealSessionSearchAndIncludesTheFifteenth() = runTest {
        val rows = directory.list(repo.record, true)
        assertEquals(10, handOffRows(rows, true, "", null).size)
        assertEquals("a15", handOffRows(rows, true, "workspace 15", null).single().target.sessionId)
        assertEquals(listOf("a2", "a12"), handOffRows(rows, true, "workspace 2", null).map { it.target.sessionId })
        val disabled = rows.first().copy(blocked = HandOffBlock.Stopped)
        val mixed = listOf(disabled) + rows.drop(1)
        assertEquals(rows.subList(1, 6), handOffRows(mixed, false, "", null))
        assertEquals(rows.drop(6), handOffRows(mixed, true, "", null))
    }

    @Test fun blankListsKeepDisabledPinsButOnlySearchRevealsOtherBlockedRowsInBothGroups() = runTest {
        for (agents in listOf(false, true)) {
            val group = directory.list(repo.record, agents)
            val pins = group.take(6).mapIndexed { i, row ->
                row.copy(rank = i, blocked = if (i == 1) HandOffBlock.Archived else null)
            }
            fun extra(id: String, reason: HandOffBlock?) = group.first().let { row ->
                val title = "Example $id"
                row.copy(target = row.target.copy(sessionId = id, title = title), rank = Int.MAX_VALUE,
                    session = row.session?.copy(sessionId = id, title = title), blocked = reason)
            }
            val blocked = listOf(extra("filed", HandOffBlock.Archived), extra("ended", HandOffBlock.Stopped),
                extra("locked", HandOffBlock.ReadOnly))
            val recent = extra("latest", null)
            val rows = pins + blocked + recent
            assertEquals(pins.take(5), handOffRows(rows, false, "", null))
            assertEquals(listOf(pins.last(), recent), handOffRows(rows, true, "  ", null))
            assertEquals(blocked + recent, handOffRows(rows, true, "Example", null))
            val disabledOverflow = pins.last().copy(blocked = HandOffBlock.ReadOnly)
            assertEquals(listOf(disabledOverflow, recent),
                handOffRows(pins.take(5) + disabledOverflow + blocked + recent, true, "", null))
        }
    }

    @Test fun barKeepsTheDraftAfterChoosingAnExistingChat() {
        val nav = HandOffBarTestNavigator()
        rule.setContent {
            PersonaTheme(reduceMotion = true) { InboxEventScreen(repo, InboxEventRoute(repo.record.item.id), nav) }
        }
        rule.onNodeWithTag("inbox-handoff-field").performTextReplacement("Keep me")
        rule.onNodeWithTag("inbox-handoff-target").performClick()
        rule.onNodeWithText("Project planning").performClick()
        rule.onNodeWithTag("inbox-handoff-field").assertTextEquals("Keep me")
        rule.onNodeWithText("Project planning").assertExists()
        assertTrue(nav.routes.isEmpty() && directory.attempts.isEmpty() && repo.handOffRequests.isEmpty())
    }

    @Test fun rememberedAgentOutsideFirstTwelveAndInvalidationDuringUndo() = runTest {
        val model = InboxHandOffBarModel(repo.record.item.id, repo, backgroundScope, resources, 0)
        model.preselect(saved = "agent:desk/a15")
        assertEquals("a15", model.state.value.target?.sessionId)
        model.updateInput("Keep my draft")
        model.queue("Keep my draft", true)
        directory.lookupFailed = true
        runCurrent()
        assertTrue(model.state.value.phase is HandOffBarPhase.Failed)
        assertTrue(repo.handOffRequests.isEmpty())
        model.selectTarget(directory.chats.last().target)
        assertEquals("Keep my draft", model.state.value.input)
        assertTrue(directory.attempts.isEmpty())
    }

    @Test fun lookupFailureRequiresAChoice() = runTest {
        directory.lookupFailed = true
        val model = InboxHandOffBarModel(repo.record.item.id, repo, backgroundScope, resources, 0)
        model.preselect(saved = "agent:desk/a15")
        model.queue("Ask", false)
        runCurrent()
        assertTrue(model.state.value.lastGone)
        assertTrue(repo.handOffRequests.isEmpty())
        model.selectTarget(null)
        model.queue("Explicit main", false)
        runCurrent()
        assertEquals(1, repo.handOffRequests.size)
    }

    @Test fun ambiguousSendLeavesBusyAndChecksOriginalIdOnly() = runTest {
        val model = InboxHandOffBarModel(repo.record.item.id, repo, backgroundScope, resources, 0)
        model.selectTarget(directory.chats.last().target)
        model.queue("Please check", true)
        runCurrent()
        assertTrue(model.state.value.phase is HandOffBarPhase.Failed)
        assertTrue(repo.handOffMemory.value.isEmpty())
        model.queue("No second start", true)
        model.retry()
        runCurrent()
        assertTrue(model.state.value.phase is HandOffBarPhase.Sent)
        assertEquals(listOf(false, true), directory.attempts.map { it.second })
        assertEquals(1, directory.attempts.map { it.first }.distinct().size)
        assertEquals("conversation:desk/c5", repo.handOffMemory.value.single().target)
    }

    @Test fun sheetKeepsUnknownOperationAcrossRecreationAndReleasesTheButton() {
        val restore = StateRestorationTester(rule)
        var dismissed = false
        restore.setContent {
            PersonaTheme(reduceMotion = true) {
                InboxHandOffSheet(repo, repo.record, navigator = null, onDismiss = { dismissed = true })
            }
        }
        rule.onNode(hasSetTextAction()).performTextInput("Keep the instruction")
        rule.onNodeWithTag("sheet-handoff-target").performClick()
        rule.onNodeWithText("Project planning").performClick()
        rule.onNodeWithText("Keep the instruction").assertExists()
        assertTrue(directory.attempts.isEmpty())
        rule.onNodeWithText("Send").performClick()
        rule.onNodeWithText("Delivery unconfirmed", substring = true).assertExists()
        rule.onNodeWithText("Check status").assertIsEnabled()
        assertFalse(dismissed)
        assertTrue(repo.handOffMemory.value.isEmpty())
        restore.emulateSavedInstanceStateRestore()
        rule.onNodeWithText("Check status").assertIsEnabled().performClick()
        rule.waitForIdle()
        assertTrue(dismissed)
        assertEquals(listOf(false, true), directory.attempts.map { it.second })
        assertEquals(1, directory.attempts.map { it.first }.distinct().size)
    }

    @Config(qualifiers = "zh-w400dp-h900dp-xhdpi")
    @Test fun pickerAndHistoryInLightAndDark() = capturePicker("")

    @Config(qualifiers = "zh-w400dp-h900dp-xhdpi", fontScale = 2f)
    @Test fun pickerAndHistoryAtLargeText() = capturePicker("-large")

    private fun capturePicker(suffix: String) {
        var dark by mutableStateOf(false)
        var selected by mutableStateOf<HandOffTarget?>(directory.chats.last().target)
        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true) {
                InboxHandOffPicker(repo, repo.record, selected, false, { selected = it }, {}, {})
            }
        }
        fun capture(name: String, tag: String) {
            rule.waitForIdle()
            val bitmap = rule.onNodeWithTag(tag).captureToImage().asAndroidBitmap()
            val dir = File("build/inbox-picker").also { it.mkdirs() }
            File(dir, "$name$suffix.png").outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
        }
        for (mode in listOf("light", "dark")) {
            rule.runOnIdle { dark = mode == "dark" }
            rule.onNodeWithText("Design notes").assertIsNotEnabled()
            if (suffix.isEmpty()) rule.onNodeWithText("Reading list").assertExists()
            rule.onNodeWithText("Product feedback").assertDoesNotExist()
            capture("chats-$mode", "handoff-picker")
            rule.onNodeWithTag("handoff-more").performClick()
            rule.onNodeWithText("Product feedback").assertExists()
            rule.onNodeWithTag("handoff-query").onChild().performTextInput("milestone")
            rule.mainClock.advanceTimeBy(500)
            rule.onNodeWithText("Project planning").assertExists()
            rule.onNodeWithText("Weekly review").assertDoesNotExist()
            capture("search-$mode", "handoff-search")
            rule.onNodeWithContentDescription("返回").performClick()
            rule.onNodeWithText("Agent").performClick()
            capture("agents-$mode", "handoff-picker")
            rule.onNodeWithText("对话").performClick()
        }
        assertTrue(directory.attempts.isEmpty())
    }
}
