package persona.feature.inbox.collab

import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.material3.Text
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.platform.LocalWindowInfo
import androidx.compose.ui.platform.WindowInfo
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.hasScrollToIndexAction
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.junit4.v2.createComposeRule
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollToIndex
import androidx.compose.ui.test.performTextInput
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.compose.rememberLifecycleOwner
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.flow.MutableStateFlow
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.UIPlacementAccess
import persona.core.contracts.UIPlacementEditorState
import persona.core.contracts.UIPlacementSnapshot
import persona.core.contracts.api.CollabDetail
import persona.core.contracts.generated.CollabGroup
import persona.core.contracts.generated.GroupID
import persona.core.contracts.generated.GroupMember
import persona.core.contracts.generated.GroupMessage
import persona.core.contracts.generated.GroupMessageID
import persona.core.contracts.generated.GroupMessageKind
import persona.core.contracts.generated.ParticipantID
import persona.core.contracts.generated.ParticipantKind
import persona.core.contracts.generated.UIPlacementBinding
import persona.core.contracts.generated.UIPlacementBucket
import persona.core.contracts.generated.UIPlacementEntry
import persona.core.contracts.generated.UIPlacementLayout
import persona.core.contracts.generated.UIPlacementRecommendation
import persona.core.contracts.generated.UIPlacementScope
import persona.core.contracts.generated.UIPlacementVisibility
import persona.core.designsystem.PersonaTheme
import persona.core.moduleapi.LocalUIPlacementState
import persona.core.moduleapi.SecondaryAction
import persona.core.moduleapi.SecondaryPlacementRegion
import persona.feature.inbox.LocalInboxListActive

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w360dp-h900dp-xhdpi")
class CollabChatTest {
    @get:Rule val rule = createComposeRule()

    private val architect = ParticipantID("architect")
    private val reviewer = ParticipantID("reviewer")
    private val group = CollabGroup(GroupID("group"), name = "Planning")
    private val members = listOf(GroupMember(participantId = architect, displayName = "Architect"),
        GroupMember(participantId = reviewer, displayName = "Reviewer"))

    @Test fun selectingAndRemovingMentionsDoesNotEditTheDraft() {
        var text by mutableStateOf("")
        var selected by mutableStateOf(emptyList<ParticipantID>())
        var sending by mutableStateOf(false)
        val source = MutableStateFlow(UIPlacementEditorState())
        rule.setContent {
            CompositionLocalProvider(LocalUIPlacementState provides source) {
                PersonaTheme(darkTheme = false, reduceMotion = true) {
                    CollabComposer(text, selected, members, enabled = true, sending = sending,
                        onText = { text = it },
                        onToggle = { selected = if (it in selected) selected - it else selected + it },
                        onSend = { sending = true })
                }
            }
        }
        rule.onNodeWithContentDescription("Mention members").assertDoesNotExist()
        rule.onNodeWithContentDescription("More message actions").assertDoesNotExist()
        rule.runOnIdle { source.value = collabPlacement(UIPlacementVisibility.Pinned) }
        rule.onNodeWithContentDescription("Send").assertIsNotEnabled()
        rule.onNode(hasSetTextAction()).performTextInput("Review this")
        rule.onNodeWithContentDescription("Mention members").performClick()
        rule.onNodeWithText("@architect").performClick()
        rule.onNodeWithText("@reviewer").performClick()
        rule.onNodeWithText("Done").performClick()
        rule.runOnIdle { assertEquals(listOf(architect, reviewer), selected) }
        rule.onNodeWithContentDescription("Remove mention of Architect").performClick()
        rule.onNodeWithContentDescription("Send").performClick()
        rule.onNodeWithContentDescription("Send").assertIsNotEnabled()
        rule.runOnIdle {
            assertTrue(sending)
            assertEquals("Review this", text)
            assertEquals(listOf(reviewer), selected)
        }
    }

    @Test fun removingARecipientStillWorksWhenTheMentionPickerIsHidden() {
        val source = MutableStateFlow(collabPlacement(UIPlacementVisibility.More))
        var selected by mutableStateOf(listOf(architect))
        rule.setContent {
            CompositionLocalProvider(LocalUIPlacementState provides source) {
                PersonaTheme(darkTheme = true, reduceMotion = true) {
                    CollabComposer("Draft", selected, members, enabled = true, sending = false,
                        onText = {}, onToggle = { selected = selected - it }, onSend = {})
                }
            }
        }
        rule.onNodeWithContentDescription("More message actions").assertIsDisplayed()
        rule.onNodeWithContentDescription("Mention members").assertDoesNotExist()
        rule.runOnIdle { source.value = collabPlacement(UIPlacementVisibility.Hidden) }
        rule.onNodeWithContentDescription("More message actions").assertDoesNotExist()
        rule.onNodeWithContentDescription("Remove mention of Architect").performClick()
        rule.runOnIdle { assertTrue(selected.isEmpty()) }
    }

    private fun message(position: Long) = GroupMessage(
        id = GroupMessageID("m$position"), position = position, senderId = architect, senderKind = ParticipantKind.CodingAgent,
        kind = GroupMessageKind.Statement, text = "Message $position",
    )

    @Test fun systemEventsDraftsAndLateRepliesHaveSeparateLabels() {
        val rows = listOf(
            message(1).copy(senderId = ParticipantID("owner"), senderKind = ParticipantKind.Human),
            message(2).copy(createdAt = "2026-01-02T03:04:05Z"),
            message(3).copy(kind = GroupMessageKind.System, senderKind = ParticipantKind.PersonaAgent,
                senderName = "Collab Guardrail", text = "Run halted by guardrail: completed"),
            message(4).copy(kind = GroupMessageKind.RelayDraft),
            message(5).copy(returnedAfterTakeover = true),
        )
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true) {
                CollabMessages(CollabDetail(group, members, rows), PaddingValues(), onRead = {}) { Text("Members") }
            }
        }
        for (label in listOf("You", "Message 2", "System", "Run halted by guardrail: completed", "Relay draft", "Reply after takeover")) {
            rule.onNodeWithText(label).assertExists()
        }
    }

    @Test fun readsRequireAnActiveResumedAndFocusedHostAndIgnoreCoveredMessages() {
        val rows = (1L..80L).map(::message)
        val detail = CollabDetail(group, members, rows)
        val reads = mutableListOf<Long>()
        var resumed by mutableStateOf(false)
        var shown by mutableStateOf(true)
        var focused by mutableStateOf(true)
        rule.setContent {
            val actual = LocalWindowInfo.current
            val window = remember(actual) { object : WindowInfo by actual {
                override val isWindowFocused: Boolean get() = focused
            } }
            val owner = rememberLifecycleOwner(maxLifecycle = if (resumed) Lifecycle.State.RESUMED else Lifecycle.State.STARTED)
            CompositionLocalProvider(LocalLifecycleOwner provides owner, LocalInboxListActive provides shown, LocalWindowInfo provides window) {
                PersonaTheme(darkTheme = false, reduceMotion = true) {
                    CollabMessages(detail, PaddingValues(), onRead = { reads += it }) { Text("Members") }
                }
            }
        }
        rule.runOnIdle { assertTrue(reads.isEmpty()); shown = false; resumed = true }
        rule.runOnIdle { assertTrue(reads.isEmpty()); focused = false; shown = true }
        rule.runOnIdle { assertTrue(reads.isEmpty()) }
        rule.onNodeWithText("Message 80").assertIsDisplayed()
        rule.onNode(hasScrollToIndexAction()).performScrollToIndex(rows.size)
        rule.onNodeWithText("Members").assertIsDisplayed()
        rule.runOnIdle { focused = true }
        rule.runOnIdle { assertTrue(reads.isNotEmpty() && reads.all { it in 1L until 80L }) }
    }
}

/** A user choice for the optional group controls, independent of the manager's shared switch. */
internal fun collabPlacement(visibility: UIPlacementVisibility): UIPlacementEditorState {
    val binding = UIPlacementBinding(hosts = listOf("android"))
    val entries = listOf(SecondaryAction.NewCollaboration, SecondaryAction.CollaborationMentions).map {
        UIPlacementEntry(it.id, binding, visibility)
    }
    val buckets = listOf(UIPlacementBucket(UIPlacementScope("global"), SecondaryPlacementRegion.Messages.region.id, entries))
    return UIPlacementEditorState(UIPlacementSnapshot(UIPlacementLayout(baseline = buckets),
        UIPlacementRecommendation("example", buckets)), UIPlacementAccess.Ready)
}
