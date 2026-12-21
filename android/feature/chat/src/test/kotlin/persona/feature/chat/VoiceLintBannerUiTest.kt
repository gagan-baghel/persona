package persona.feature.chat

import android.content.Context
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.assertIsOff
import androidx.compose.ui.test.assertIsOn
import androidx.compose.ui.test.assertIsSelected
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollTo
import androidx.compose.ui.test.performTextReplacement
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import dagger.hilt.android.EntryPointAccessors
import kotlinx.coroutines.flow.MutableStateFlow
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.chatlist.ChatAnchorStore
import persona.core.chatlist.ChatReadingKey
import persona.core.chatlist.ChatReadingPosition
import persona.core.contracts.Interaction
import persona.core.contracts.SenderOption
import persona.core.contracts.generated.VoiceAutoFixCode
import persona.core.contracts.generated.VoiceLintEditReason
import persona.core.contracts.generated.VoiceLintHardBlock
import persona.core.contracts.generated.VoiceLintHardBlockCode
import persona.core.contracts.generated.VoiceLintLang
import persona.core.contracts.generated.VoiceLintReport
import persona.core.contracts.generated.VoiceLintSoftHint
import persona.core.contracts.generated.VoiceLintSoftHintCode
import persona.core.designsystem.PersonaTheme
import persona.core.domain.answer.AnswerAction
import persona.core.domain.answer.AnswerBuilder
import persona.core.domain.answer.AnswerDraft
import persona.core.domain.answer.OutboundDraftHash

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h900dp", application = QuestionTestApplication::class)
class VoiceLintBannerUiTest {
    @get:Rule val rule = createComposeRule()

    private val hardBlockInteraction = Interaction(
        id = "ix-voice-ui-1",
        machineId = "m1",
        sessionId = "s1",
        kind = "permission",
        toolName = "lark_send",
        summary = "Send update to team",
        editableText = "Line 1\r\nLine 2",
        alwaysHonored = true,
        alwaysLabel = "Always allow",
        draftSha256 = OutboundDraftHash.sha256Hex("Line 1\r\nLine 2"),
        lintReport = VoiceLintReport(
            lang = VoiceLintLang.En,
            hardBlocks = listOf(
                VoiceLintHardBlock(
                    code = VoiceLintHardBlockCode.POLARITYFLIP,
                    msg = "Draft reverses source meaning",
                    sourceClause = "Not approved yet",
                    outClause = "Already approved",
                ),
            ),
            softHints = listOf(
                VoiceLintSoftHint(code = VoiceLintSoftHintCode.ENMSGFILLER, msg = "Drop filler words"),
            ),
            autoFixes = listOf(VoiceAutoFixCode.CjkLatinSpace, VoiceAutoFixCode.TrailingPeriod),
        ),
    )

    @Test
    fun voiceLintBannerShowsHardBlocksClausesAndCollapsedSoftHintsWithNonInvertedAutoFixCopy() {
        var latestDraft = AnswerDraft()
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                var draft by remember { mutableStateOf(AnswerDraft()) }
                PermissionVoiceLintBanner(
                    interaction = hardBlockInteraction,
                    draft = draft,
                    update = {
                        draft = it
                        latestDraft = it
                    },
                    editable = true,
                )
            }
        }

        rule.onNodeWithTag("permission-voice-lint-banner").assertIsDisplayed()
        rule.onNodeWithTag("permission-voice-lint-hard-blocks").assertIsDisplayed()
        rule.onNodeWithText("Check before sending (1)").assertIsDisplayed()
        rule.onNodeWithText("Draft reverses source meaning").assertIsDisplayed()
        rule.onNodeWithText("Not approved yet").assertIsDisplayed()
        rule.onNodeWithText("Already approved").assertIsDisplayed()

        // Soft hints & auto-fixes start collapsed.
        rule.onAllNodesWithText("Drop filler words", substring = true).assertCountEquals(0)
        rule.onNodeWithTag("permission-voice-lint-soft-hints-toggle").performClick()
        rule.onNodeWithText("• Drop filler words").assertIsDisplayed()
        rule.onNodeWithText("• Removed extra spacing between Chinese and Latin text").assertIsDisplayed()
        rule.onNodeWithText("• Trimmed trailing period on a short reply").assertIsDisplayed()

        // Toggling acknowledgement updates draft.ackHardBlocks.
        rule.onNodeWithTag("permission-voice-lint-ack").performClick()
        assertTrue(latestDraft.ackHardBlocks)
    }

    @Test
    fun interactionFormLocksAllowUntilAckOrEditResetsAckOnEditAndClearsEditReasonOnRevert() {
        val submitted = mutableListOf<Pair<AnswerAction, AnswerDraft>>()
        var latestDraft = AnswerDraft()
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                var draft by remember { mutableStateOf(AnswerDraft()) }
                InteractionForm(
                    interaction = hardBlockInteraction,
                    machine = null,
                    draft = draft,
                    update = {
                        draft = it
                        latestDraft = it
                    },
                    busy = false,
                    uncertain = false,
                    full = true,
                    onAnswer = { action, value, _ -> submitted += action to value },
                    onTerminal = null,
                    onExpand = {},
                )
            }
        }

        // Always is hidden on hard_blocks; Allow is initially disabled; edit reason chips are hidden.
        rule.onAllNodesWithText("Always allow").assertCountEquals(0)
        rule.onNodeWithText("Allow").assertIsNotEnabled()
        rule.onAllNodesWithTag("permission-edit-reason-chips").assertCountEquals(0)

        // Checking acknowledgement unlocks Allow.
        rule.onNodeWithTag("permission-voice-lint-ack").performClick()
        rule.onNodeWithText("Allow").assertIsEnabled()

        // Opening editor and modifying text resets ackHardBlocks=false and reveals edit reason chips.
        rule.onNodeWithTag("permission-edit-text-toggle").performClick()
        val editField = rule.onNode(hasSetTextAction() and hasAnyAncestor(hasTestTag("permission-edit-text-input")))
        editField.performTextReplacement("Fixed message")
        assertFalse("Editing text must reset ackHardBlocks", latestDraft.ackHardBlocks)
        rule.onNodeWithTag("permission-edit-reason-chips").assertIsDisplayed()
        rule.onNodeWithTag("permission-voice-lint-edit-note").assertIsDisplayed()
        rule.onNodeWithText("Allow").assertIsEnabled()

        // Selecting an edit reason chip records it in the draft.
        rule.onNodeWithTag("permission-edit-reason-fact_error").performClick()
        assertEquals(VoiceLintEditReason.FactError, latestDraft.editReason)

        // Reverting via CRLF-equivalent text clears editedText, editReason, and re-locks Allow!
        editField.performTextReplacement("Line 1\nLine 2")
        assertNull(latestDraft.editedText)
        assertNull(latestDraft.editReason)
        assertFalse(latestDraft.ackHardBlocks)
        rule.onAllNodesWithTag("permission-edit-reason-chips").assertCountEquals(0)
        rule.onNodeWithText("Allow").assertIsNotEnabled()

        // Re-edit, tap Reset -> also resets ackHardBlocks, clears editReason, and re-locks Allow!
        editField.performTextReplacement("Temporary change")
        rule.onNodeWithTag("permission-edit-reason-too_long").performClick()
        assertEquals(VoiceLintEditReason.TooLong, latestDraft.editReason)
        rule.onNodeWithTag("permission-edit-text-reset").performClick()
        assertNull(latestDraft.editedText)
        assertNull(latestDraft.editReason)
        assertFalse(latestDraft.ackHardBlocks)
        rule.onNodeWithText("Allow").assertIsNotEnabled()

        // Re-edit, pick a reason, and click Allow -> outbound send opens confirmation, confirming submits resolution!
        editField.performTextReplacement("Ship 🚀🎉 now")
        rule.onNodeWithTag("permission-edit-reason-tone").performClick()
        rule.onNodeWithText("Allow").performClick()
        assertEquals(0, submitted.size)
        rule.onNodeWithTag("permission-confirm-submit").performClick()
        assertEquals(1, submitted.size)
        val (action, submittedDraft) = submitted.single()
        assertEquals(AnswerAction.Allow, action)
        val res = AnswerBuilder.build(hardBlockInteraction, action, submittedDraft).resolution!!
        assertEquals("Ship 🚀🎉 now", res.editedText)
        assertEquals("a7173d6f2f27a86bc92ace6e12ededf9407587403158f09a72c81ddfb7aa0c5d", res.approvedTextSha256)
        assertEquals(VoiceLintEditReason.Tone, res.editReason)
        assertNull(res.ackHardBlocks)
    }

    @Test
    fun denyReasonRevealsEditReasonChipsAndClearingHidesThem() {
        val submitted = mutableListOf<Pair<AnswerAction, AnswerDraft>>()
        var latestDraft = AnswerDraft()
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                var draft by remember { mutableStateOf(AnswerDraft()) }
                InteractionForm(
                    interaction = hardBlockInteraction,
                    machine = null,
                    draft = draft,
                    update = {
                        draft = it
                        latestDraft = it
                    },
                    busy = false,
                    uncertain = false,
                    full = true,
                    onAnswer = { action, value, _ -> submitted += action to value },
                    onTerminal = null,
                    onExpand = {},
                )
            }
        }

        // Before typing a deny note, edit-reason chips are hidden.
        rule.onAllNodesWithTag("permission-edit-reason-chips").assertCountEquals(0)

        // Typing a deny note reveals chips; picking a reason and clearing the note clears editReason and hides chips.
        val denyField = rule.onNode(hasSetTextAction())
        denyField.performTextReplacement("Wrong facts")
        rule.onNodeWithTag("permission-edit-reason-chips").assertIsDisplayed()
        rule.onNodeWithTag("permission-edit-reason-overstepped").performClick()
        assertEquals(VoiceLintEditReason.Overstepped, latestDraft.editReason)

        denyField.performTextReplacement("")
        assertNull(latestDraft.editReason)
        rule.onAllNodesWithTag("permission-edit-reason-chips").assertCountEquals(0)

        // Typing a deny note + picking a reason + clicking Deny produces a clean Deny resolution.
        denyField.performTextReplacement("Do not commit")
        rule.onNodeWithTag("permission-edit-reason-overstepped").performClick()
        rule.onNodeWithText("Deny").performClick()
        assertEquals(1, submitted.size)
        val (action, submittedDraft) = submitted.single()
        assertEquals(AnswerAction.Deny, action)
        val res = AnswerBuilder.build(hardBlockInteraction, action, submittedDraft).resolution!!
        assertEquals(false, res.allow)
        assertEquals("Do not commit", res.message)
        assertEquals(VoiceLintEditReason.Overstepped, res.editReason)
        assertNull(res.ackHardBlocks)
        assertNull(res.approvedTextSha256)
        assertNull(res.editedText)
    }

    @Test
    fun requestEditorPreservesEditsSenderAndReasonWhileResettingAckOnPersistedRefusal() {
        val context = ApplicationProvider.getApplicationContext<Context>()
        val store = EntryPointAccessors.fromApplication(context, RequestEditorServices::class.java).requestDrafts()
        @Suppress("UNCHECKED_CAST")
        val storageFlow = store.storage as MutableStateFlow<ChatStorageSnapshot?>
        val noopAnchors = object : ChatAnchorStore {
            override fun read(key: ChatReadingKey): ChatReadingPosition? = null
            override fun write(key: ChatReadingKey, position: ChatReadingPosition) = Unit
        }
        val scope = "test-hub/voice-lint-persisted"
        val card = hardBlockInteraction.copy(
            id = "ix-voice-re-persisted",
            senderOptions = listOf(
                SenderOption(key = "bot:1", label = "Assistant Bot", connector = "larkcli", identity = "bot"),
                SenderOption(key = "user:1", label = "Personal Account", connector = "lark", identity = "user"),
            ),
            defaultSender = "bot:1",
            editableText = "Original broken draft",
            draftSha256 = OutboundDraftHash.sha256Hex("Original broken draft"),
        )
        storageFlow.value = ChatStorageSnapshot(scope, noopAnchors)
        try {
            verifyRequestEditorPreservesEditsAndResetsAckOnRefusal(
                card = card,
                refusalText = "Check the confirmation box before sending.",
            )
        } finally {
            store.clear(scope, card)
            storageFlow.value = null
        }
    }

    @Test
    fun requestEditorPreservesEditsSenderAndReasonWhileResettingAckOnPageOnlyRefusal() {
        val card = hardBlockInteraction.copy(
            id = "ix-voice-re-page-only",
            senderOptions = listOf(
                SenderOption(key = "bot:1", label = "Assistant Bot", connector = "larkcli", identity = "bot"),
                SenderOption(key = "user:1", label = "Personal Account", connector = "lark", identity = "user"),
            ),
            defaultSender = "bot:1",
            editableText = "Original broken draft",
            draftSha256 = OutboundDraftHash.sha256Hex("Original broken draft"),
        )
        verifyRequestEditorPreservesEditsAndResetsAckOnRefusal(
            card = card,
            refusalText = "The draft changed. Review the latest text before sending.",
        )
    }

    private fun verifyRequestEditorPreservesEditsAndResetsAckOnRefusal(
        card: Interaction,
        refusalText: String,
    ) {
        val submitted = mutableListOf<Pair<AnswerAction, AnswerDraft>>()
        var refusal by mutableStateOf<String?>(null)
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                Column(modifier = Modifier.fillMaxSize()) {
                    RequestEditor(
                        request = card,
                        refusal = refusal,
                        onAnswer = { action, draft, _ ->
                            submitted += action to draft
                            if (submitted.size == 1) {
                                refusal = refusalText
                            }
                        },
                    )
                }
            }
        }

        // Pick non-default sender, edit text, pick edit reason, check hard-block ack, and submit Allow.
        rule.onNodeWithTag("permission-sender-option-user:1").performScrollTo().performClick()
        rule.onNodeWithTag("permission-edit-text-toggle").performScrollTo().performClick()
        val editField = rule.onNode(hasSetTextAction() and hasAnyAncestor(hasTestTag("permission-edit-text-input")))
        editField.performScrollTo().performTextReplacement("Edited fix with residual risk")
        rule.onNodeWithTag("permission-edit-reason-fact_error").performScrollTo().performClick()
        rule.onNodeWithTag("permission-voice-lint-ack").performScrollTo().performClick()
        rule.onNodeWithTag("permission-voice-lint-ack").assertIsOn()
        rule.onNodeWithText("Allow").performClick()
        rule.onNodeWithTag("permission-confirm-submit").performClick()

        // Refusal arrives: edits, sender, and editReason MUST stay preserved while ackHardBlocks resets to false!
        assertEquals(1, submitted.size)
        rule.onNodeWithText(refusalText).performScrollTo().assertIsDisplayed()
        rule.onNodeWithTag("permission-voice-lint-ack").performScrollTo().assertIsOff()
        rule.onNodeWithTag("permission-sender-option-user:1").performScrollTo().assertIsSelected()
        rule.onNodeWithTag("permission-edit-reason-fact_error").performScrollTo().assertIsOn()
        rule.onNodeWithText("Edited fix with residual risk").performScrollTo().assertIsDisplayed()

        // Re-check ack and retry Allow -> MUST transmit the preserved edited text, NOT the broken original!
        rule.onNodeWithTag("permission-voice-lint-ack").performScrollTo().performClick()
        rule.onNodeWithText("Allow").performClick()
        rule.onNodeWithTag("permission-confirm-submit").performClick()
        assertEquals(2, submitted.size)
        val (retryAction, retryDraft) = submitted[1]
        assertEquals(AnswerAction.Allow, retryAction)
        assertEquals("Edited fix with residual risk", retryDraft.editedText)
        assertEquals("user:1", retryDraft.selectedSender)
        assertEquals(VoiceLintEditReason.FactError, retryDraft.editReason)
        assertTrue(retryDraft.ackHardBlocks)
        val res = AnswerBuilder.build(card, retryAction, retryDraft).resolution!!
        assertEquals("Edited fix with residual risk", res.editedText)
        assertEquals("user:1", res.selectedSender)
        assertEquals(VoiceLintEditReason.FactError, res.editReason)
        assertEquals(true, res.ackHardBlocks)
        assertEquals(OutboundDraftHash.sha256Hex("Edited fix with residual risk"), res.approvedTextSha256)
    }
}
