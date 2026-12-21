package persona.feature.inbox.collab

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveableStateHolder
import androidx.compose.runtime.setValue
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.StateRestorationTester
import androidx.compose.ui.test.junit4.v2.createComposeRule
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.SessionKey
import persona.core.contracts.api.CollabCandidate
import persona.core.contracts.api.CollabCandidates
import persona.core.contracts.api.CollabCreate
import persona.core.contracts.generated.BindingEndpointKind
import persona.core.contracts.generated.GroupMemberRole
import persona.core.contracts.generated.ParticipantKind
import persona.core.designsystem.PersonaTheme

private val laptop = CollabCandidate(SessionKey("one", "same"), "Design notes", "Laptop", persona = false, available = true)
private val desktop = CollabCandidate(SessionKey("two", "same"), "Build", "Desktop", persona = false, available = true)
private val conversation = CollabCandidate(SessionKey("one", "chat"), "Review", "Laptop", persona = true, available = true)
private val offline = CollabCandidate(SessionKey("three", "away"), "Offline session", "Tablet", persona = false, available = false)
private val examples = listOf(laptop, desktop, conversation, offline)

class CollabCreateTest {
    private fun CollabGroupDraft.resolve(rows: List<CollabCandidate> = examples) =
        input(rows.associateBy { it.selectionId }) { _, candidate -> candidate.title }

    @Test fun serializesWebSeatsInOrderWithDistinctComputersAndAPersonaChat() {
        val verifier = desktop.copy(key = SessionKey("two", "check"))
        val request = requireNotNull(CollabGroupDraft("  Launch  ", "  Review the plan  ", mapOf(
            NewGroupSeat.Verifier to verifier.selectionId,
            NewGroupSeat.Implementer to desktop.selectionId,
            NewGroupSeat.Architect to laptop.selectionId,
            NewGroupSeat.Reviewer to conversation.selectionId,
        )).resolve(examples + verifier))
        assertEquals("Launch", request.name)
        assertEquals("Review the plan", request.topic)
        assertEquals(listOf("architect", "implementer", "reviewer", "verifier"), request.members.map { it.participantId.raw })
        assertEquals(listOf(GroupMemberRole.Chair, GroupMemberRole.Member, GroupMemberRole.Reviewer, GroupMemberRole.Reviewer),
            request.members.map { it.role })
        val coding = request.members.take(2)
        assertTrue(coding.all { it.kind == ParticipantKind.CodingAgent && it.binding.endpointKind == BindingEndpointKind.CodingA2a })
        assertEquals(listOf("one", "two"), coding.map { it.binding.agentRef?.machine?.raw })
        assertEquals(listOf("same", "same"), coding.map { it.binding.agentRef?.session?.raw })
        val chat = request.members[2]
        assertEquals(ParticipantKind.PersonaAgent, chat.kind)
        assertEquals(BindingEndpointKind.PersonaConversation, chat.binding.endpointKind)
        assertEquals("chat", chat.binding.conversationId?.raw)
        assertNull(chat.binding.agentRef)
    }

    @Test fun neverDropsOrRebindsMissingOfflineOrDuplicateChoices() {
        val seat = NewGroupSeat.Architect to laptop.selectionId
        val draft = CollabGroupDraft(name = "Review", seats = mapOf(seat))
        assertNull(draft.copy(name = " ").resolve())
        assertNull(draft.copy(seats = emptyMap()).resolve())
        assertNull(draft.copy(seats = mapOf(seat, NewGroupSeat.Verifier to laptop.selectionId)).resolve())
        assertNull(draft.copy(seats = mapOf(seat, NewGroupSeat.Verifier to offline.selectionId)).resolve())
        assertNull(draft.resolve(listOf(desktop, laptop.copy(persona = true))))
        assertNull(draft.resolve(listOf(laptop.copy(available = false))))
        val moved = conversation.copy(key = SessionKey("two", "chat"))
        assertNotEquals(conversation.selectionId, moved.selectionId)
        val saved = draft.copy(seats = mapOf(NewGroupSeat.Architect to conversation.selectionId))
        assertNull(saved.input(mapOf(moved.selectionId to moved)) { _, row -> row.title })
        assertNotEquals(laptop.copy(key = SessionKey("a/b", "c")).selectionId, laptop.copy(key = SessionKey("a", "b/c")).selectionId)
    }

    @Test fun limitsCountUnicodeCodePointsAndSearchCoversTitleAndComputer() {
        val glyph = String(Character.toChars(0x1f4bb))
        val draft = CollabGroupDraft(name = glyph.repeat(200), topic = " ", seats = mapOf(NewGroupSeat.Reviewer to laptop.selectionId))
        val request = requireNotNull(draft.resolve(listOf(laptop.copy(title = glyph.repeat(210)))))
        assertNull(request.topic)
        assertEquals(glyph.repeat(200), request.members.single().displayName)
        assertNull(draft.copy(name = draft.name + "x").resolve())
        assertNull(draft.copy(topic = "x".repeat(2001)).resolve())
        assertEquals(listOf(conversation) to listOf(laptop), collabSeatChoices(examples, "  LAPTOP "))
        assertEquals(listOf(desktop), collabSeatChoices(examples, "build").second)
    }
}

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h1000dp-xhdpi")
class CollabCreateUiTest {
    @get:Rule val rule = createComposeRule()

    private class Candidates(var rows: List<CollabCandidate> = examples) : CollabCandidates {
        var failed = false
        var reads = 0
        override suspend fun list(query: String): List<CollabCandidate> {
            reads++
            check(!failed)
            return rows
        }
    }

    private fun field(name: String) =
        rule.onNode(hasSetTextAction() and hasAnyAncestor(hasTestTag("collab-create-$name")), useUnmergedTree = true)

    private fun submit() = rule.onNodeWithTag("collab-create-submit")

    @Test fun searchAndPickerCancellationPreserveSeatsAndServerFailurePreservesTheForm() {
        val candidates = Candidates()
        val requests = mutableListOf<CollabCreate>()
        var busy by mutableStateOf(false)
        var error by mutableStateOf<String?>(null)
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                NewCollabGroupSheet(candidates, busy, error, onSubmit = { requests.add(it); busy = true }, onDismiss = {})
            }
        }
        submit().assertIsNotEnabled()
        field("name").performTextInput("Release")
        field("topic").performTextInput("Check the plan")
        submit().assertIsNotEnabled()
        rule.onNodeWithText("Architect").performClick()
        rule.onNodeWithText("Offline session").assertIsNotEnabled()
        rule.onNodeWithText("Design notes").performClick()
        rule.onNodeWithText("Implementer").performClick()
        rule.onNodeWithText("Design notes").assertIsNotEnabled()
        rule.onNodeWithContentDescription("Back").performClick()
        submit().assertIsEnabled()
        rule.onNodeWithText("Implementer").performClick()
        field("search").performTextInput("DESKTOP")
        rule.onNodeWithText("Design notes").assertDoesNotExist()
        rule.onNodeWithText("Build").performClick()
        submit().performScrollTo().performClick()
        submit().assertIsNotEnabled()
        assertEquals(listOf("one", "two"), requests.single().members.map { it.binding.agentRef?.machine?.raw })
        assertEquals(2, candidates.reads) // Opening the editor and validating the chosen seats before creating.
        rule.runOnIdle { busy = false; error = "Creation failed" }
        rule.onNodeWithText("Creation failed").assertExists()
        field("name").assertTextEquals("Release")
        field("topic").assertTextEquals("Check the plan")
        submit().assertIsEnabled()
        assertEquals(1, requests.size)
    }

    @Test fun aSessionThatWentAwayAfterSelectionCannotBePosted() {
        val source = Candidates()
        val requests = mutableListOf<CollabCreate>()
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                NewCollabGroupSheet(source, false, null, onSubmit = { requests.add(it) }, onDismiss = {})
            }
        }
        field("name").performTextInput("Release")
        rule.onNodeWithText("Architect").performClick()
        rule.onNodeWithText("Design notes").performClick()
        source.rows = listOf(desktop)
        submit().performScrollTo().performClick()
        submit().assertIsNotEnabled()
        rule.onNodeWithText("Session no longer listed", substring = true).assertExists()
        field("name").assertTextEquals("Release")
        assertEquals(0, requests.size)
        rule.onNodeWithText("Architect").performClick()
        rule.onNodeWithText("Build").performClick()
        submit().performScrollTo().performClick()
        rule.runOnIdle { assertEquals("two", requests.single().members.single().binding.agentRef?.machine?.raw) }
    }

    @Test fun recreationRechecksTheSelectedSessionAndSwitchingManagerResetsTheDraft() {
        var source by mutableStateOf(Candidates())
        val restoration = StateRestorationTester(rule)
        restoration.setContent {
            PersonaTheme(reduceMotion = true) {
                NewCollabGroupSheet(source, false, null, onSubmit = {}, onDismiss = {})
            }
        }
        field("name").performTextInput("Review room")
        rule.onNodeWithText("Reviewer").performClick()
        rule.onNodeWithText("Review").performClick()
        submit().assertIsEnabled()
        source.rows = listOf(desktop)
        restoration.emulateSavedInstanceStateRestore()
        field("name").assertTextEquals("Review room")
        submit().assertIsNotEnabled()
        rule.onNodeWithText("Session no longer listed", substring = true).assertExists()
        rule.onNodeWithText("Reviewer").performClick()
        rule.onNodeWithText("Build").performClick()
        submit().assertIsEnabled()
        rule.runOnIdle { source = Candidates() }
        field("name").assertTextEquals("")
        submit().assertIsNotEnabled()
    }

    @Test fun failedLoadRetriesAndClosingTheEditorPreservesItsScopedDraft() {
        val source = Candidates().apply { failed = true }
        var open by mutableStateOf(true)
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                val holder = rememberSaveableStateHolder()
                if (open) holder.SaveableStateProvider("scope") {
                    NewCollabGroupSheet(source, false, null, onSubmit = {}, onDismiss = { open = false })
                }
            }
        }
        field("name").performTextInput("Review room")
        source.failed = false
        rule.onNodeWithText("Retry").performClick()
        rule.onNodeWithText("Architect").performClick()
        rule.onNodeWithText("Review").performClick()
        rule.onNodeWithText("Cancel").performScrollTo().performClick()
        rule.onNodeWithTag("collab-create-name").assertDoesNotExist()
        rule.runOnIdle { open = true }
        field("name").assertTextEquals("Review room")
        submit().assertIsEnabled()
        rule.onNodeWithText("Architect").performClick()
        rule.onNodeWithText("Leave seat empty").performClick()
        submit().assertIsNotEnabled()
    }
}
