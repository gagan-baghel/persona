package persona.core.domain.answer

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.Interaction
import persona.core.contracts.InteractionField
import persona.core.contracts.SenderOption
import persona.core.contracts.api.LarkMention

class SenderOptionsAndEditableTextTest {
    private val botEnabled = SenderOption(key = "bot:1", label = "Bot", connector = "larkcli", identity = "bot", chatScope = "group", disabled = false)
    private val botDisabled = botEnabled.copy(disabled = true, unavailableReason = "Bot not in chat")
    private val userEnabled = SenderOption(key = "user:1", label = "Me", connector = "lark", identity = "user", chatScope = "owner_dm", disabled = false)
    private val userDisabled = userEnabled.copy(disabled = true, unavailableReason = "Signed out")

    private fun permissionCard(
        options: List<SenderOption>? = listOf(botEnabled, userEnabled),
        defaultSender: String? = "bot:1",
        editableText: String? = null,
        alwaysHonored: Boolean? = true,
        alwaysLabel: String? = "Always allow this tool",
        ownerProposal: Boolean? = null,
        approvalBatchId: String? = null,
        phrases: List<String>? = null,
        fields: List<InteractionField>? = null,
    ) = Interaction(
        id = "ix-1",
        machineId = "m1",
        sessionId = "s1",
        kind = "permission",
        toolName = "lark_send",
        senderOptions = options,
        defaultSender = defaultSender,
        editableText = editableText,
        alwaysHonored = alwaysHonored,
        alwaysLabel = alwaysLabel,
        ownerProposal = ownerProposal,
        approvalBatchId = approvalBatchId,
        ownerApprovalPhrases = phrases,
        fields = fields,
    )

    @Test
    fun nonAutoPromotionWhenDefaultEmptyOrDisabledOrAllUnavailable() {
        val emptyDefault = OutboundSenderState.resolve(listOf(botEnabled, userEnabled), defaultSender = "")
        assertNull(emptyDefault.selected)
        assertNull(emptyDefault.effectiveKey)
        assertFalse(emptyDefault.canSend)
        assertTrue(emptyDefault.needsExplicitPick)

        // Default points to disabled bot; MUST NOT silently promote to enabled user identity!
        val disabledDefault = OutboundSenderState.resolve(listOf(botDisabled, userEnabled), defaultSender = "bot:1")
        assertEquals(botDisabled, disabledDefault.selected)
        assertTrue(disabledDefault.isSelectedDisabled)
        assertNull(disabledDefault.effectiveKey)
        assertFalse(disabledDefault.canSend)
        assertFalse(disabledDefault.isPersonalIdentity)
        assertEquals("Bot not in chat", disabledDefault.unavailableReason)

        // Explicit pick of user identity unlocks sending and exposes personal identity hint.
        val pickedUser = OutboundSenderState.resolve(listOf(botDisabled, userEnabled), defaultSender = "bot:1", userChoice = "user:1")
        assertEquals("user:1", pickedUser.effectiveKey)
        assertTrue(pickedUser.canSend)
        assertTrue(pickedUser.isPersonalIdentity)

        // All disabled blocks sending completely.
        val allOff = OutboundSenderState.resolve(listOf(botDisabled, userDisabled), defaultSender = "bot:1")
        assertTrue(allOff.allUnavailable)
        assertFalse(allOff.canSend)
        assertEquals("Bot not in chat", allOff.unavailableReason)
    }

    @Test
    fun offersAlwaysIsAlwaysFalseWhenSenderOptionsPresentAndBlocksQuickAllow() {
        val card = permissionCard(alwaysHonored = true, alwaysLabel = "All sends")
        assertTrue(card.hasSenderOptions)
        assertTrue(card.blocksQuickAllow)
        assertFalse(card.offersAlways)

        val alwaysResult = AnswerBuilder.build(card, AnswerAction.Always, AnswerDraft(selectedSender = "bot:1"))
        assertFalse(alwaysResult.allowed)
        assertNull(alwaysResult.resolution)
    }

    @Test
    fun quickEntriesCannotBlindlyAllowSenderOptionCards() {
        val card = permissionCard()
        for (entry in listOf(AnswerEntry.Notification, AnswerEntry.LockScreen, AnswerEntry.Watch, AnswerEntry.SiriShortcut)) {
            val res = AnswerBuilder.build(card, AnswerAction.Allow, AnswerDraft(), AnswerContext(entry = entry))
            assertFalse("Entry $entry must block blind Allow on sender_options card", res.allowed)
            assertNull(res.resolution)
        }
    }

    @Test
    fun allowEnforcesStrictSenderValidationAndNeverFallsBackFromInvalidExplicitPick() {
        val emptyDefaultCard = permissionCard(defaultSender = "")
        assertFalse(AnswerBuilder.build(emptyDefaultCard, AnswerAction.Allow, AnswerDraft()).allowed)

        val disabledDefaultCard = permissionCard(options = listOf(botDisabled, userEnabled), defaultSender = "bot:1")
        assertFalse(AnswerBuilder.build(disabledDefaultCard, AnswerAction.Allow, AnswerDraft()).allowed)

        val explicitUser = AnswerBuilder.build(disabledDefaultCard, AnswerAction.Allow, AnswerDraft(selectedSender = "user:1"))
        assertTrue(explicitUser.allowed)
        assertEquals("user:1", explicitUser.resolution?.selectedSender)
        assertEquals(true, explicitUser.resolution?.allow)

        // Bogus explicit selectedSender must NOT silently fall back to valid defaultSender.
        val validDefaultCard = permissionCard(defaultSender = "bot:1")
        assertFalse(AnswerBuilder.build(validDefaultCard, AnswerAction.Allow, AnswerDraft(selectedSender = "bogus:key")).allowed)

        // Card without sender_options rejects selectedSender.
        val plainCard = permissionCard(options = null, defaultSender = null)
        assertFalse(AnswerBuilder.build(plainCard, AnswerAction.Allow, AnswerDraft(selectedSender = "bot:1")).allowed)
    }

    @Test
    fun editableTextSentOnlyWhenModifiedAndNonBlankAndNeverWithAlwaysOrDeny() {
        val card = permissionCard(options = null, defaultSender = null, editableText = "Draft A", alwaysHonored = true)

        // Unchanged text omits edited_text and still allows Always.
        val unchangedAllow = AnswerBuilder.build(card, AnswerAction.Allow, AnswerDraft(editedText = "Draft A"))
        assertTrue(unchangedAllow.allowed)
        assertNull(unchangedAllow.resolution?.editedText)
        assertTrue(AnswerBuilder.build(card, AnswerAction.Always, AnswerDraft(editedText = "Draft A")).allowed)

        // Modified non-blank text sends edited_text and blocks Always.
        val modifiedAllow = AnswerBuilder.build(card, AnswerAction.Allow, AnswerDraft(editedText = "Draft B"))
        assertTrue(modifiedAllow.allowed)
        assertEquals("Draft B", modifiedAllow.resolution?.editedText)
        assertFalse(AnswerBuilder.build(card, AnswerAction.Always, AnswerDraft(editedText = "Draft B")).allowed)

        // Blank modified text is blocked.
        assertFalse(AnswerBuilder.build(card, AnswerAction.Allow, AnswerDraft(editedText = "   ")).allowed)

        // Fields card rejects edited_text.
        val fieldsCard = permissionCard(options = null, defaultSender = null, editableText = "Draft A",
            fields = listOf(InteractionField(key = "note", label = "Note")))
        assertFalse(AnswerBuilder.build(fieldsCard, AnswerAction.Allow,
            AnswerDraft(values = mapOf("note" to "ok"), editedText = "Draft B")).allowed)
    }

    @Test
    fun denyNeverCarriesSelectedSenderOrEditedTextEvenIfDraftRetainsThem() {
        val card = permissionCard(editableText = "Original")
        val denyResult = AnswerBuilder.build(
            card,
            AnswerAction.Deny,
            AnswerDraft(message = "Wrong recipient", selectedSender = "user:1", editedText = "Edited"),
        )
        assertTrue(denyResult.allowed)
        val res = denyResult.resolution!!
        assertEquals(false, res.allow)
        assertEquals("Wrong recipient", res.message)
        assertNull(res.selectedSender)
        assertNull(res.editedText)
        assertNull(res.always)
    }

    @Test
    fun ownerReplyBlockedWhenSenderChangesOrTextIsEdited() {
        val card = permissionCard(
            editableText = "Original",
            ownerProposal = true,
            approvalBatchId = "batch-1",
            phrases = listOf("approve"),
        )
        assertTrue(AnswerBuilder.build(card, AnswerAction.OwnerReply, AnswerDraft()).allowed)
        assertFalse(AnswerBuilder.build(card, AnswerAction.OwnerReply, AnswerDraft(selectedSender = "user:1")).allowed)
        assertFalse(AnswerBuilder.build(card, AnswerAction.OwnerReply, AnswerDraft(editedText = "Changed")).allowed)
    }

    @Test
    fun alternateMessagingSenderAndMentionSanitizationMatchWebRules() {
        val singleConnectorDualId = OutboundSenderState.resolve(
            options = listOf(
                SenderOption(key = "lark:bot", label = "Bot", connector = "lark", identity = "bot"),
                SenderOption(key = "lark:user", label = "Me", connector = "lark", identity = "user"),
            ),
            defaultSender = "lark:user",
        )
        assertTrue(OutboundSenderRules.isAlternateMessagingSender(singleConnectorDualId, "lark"))

        val nativeDefaultOnly = OutboundSenderState.resolve(
            options = listOf(
                SenderOption(key = "lark:user", label = "Me", connector = "lark", identity = "user"),
                SenderOption(key = "larkcli:bot", label = "Bot", connector = "larkcli", identity = "bot"),
            ),
            defaultSender = "lark:user",
        )
        assertFalse(OutboundSenderRules.isAlternateMessagingSender(nativeDefaultOnly, "lark"))

        val switchedToBot = OutboundSenderState.resolve(
            options = nativeDefaultOnly.options,
            defaultSender = "lark:user",
            userChoice = "larkcli:bot",
        )
        assertTrue(OutboundSenderRules.isAlternateMessagingSender(switchedToBot, "lark"))

        val sanitized = OutboundSenderRules.toOutboundMentions(listOf(
            LarkMention("u1", "Alice"),
            LarkMention("u1", "Alice Dup"),
            LarkMention("bad id", "Space"),
            LarkMention("u2", "Has@Sign"),
            LarkMention("ALL", "Everyone"),
            LarkMention("all", "Everyone2"),
        ))
        assertEquals(2, sanitized.size)
        assertEquals("u1", sanitized[0].ref)
        assertEquals("ALL", sanitized[1].ref)
    }

    @Test
    fun toOutboundMentionsDuplicateNameDoesNotPolluteSeenRefsForLaterValidMention() {
        val sanitized = OutboundSenderRules.toOutboundMentions(listOf(
            LarkMention("u1", "Bob"),
            LarkMention("u2", "Bob"),      // duplicate name: must NOT add u2 to seenRefs
            LarkMention("u2", "Charlie"),  // same ref with distinct valid name: MUST be kept
        ))
        assertEquals(2, sanitized.size)
        assertEquals("u1", sanitized[0].ref)
        assertEquals("Bob", sanitized[0].name)
        assertEquals("u2", sanitized[1].ref)
        assertEquals("Charlie", sanitized[1].name)
    }

    @Test
    fun senderInvalidationNeverTriggersOnUnknownDeliveryOr503Unrecorded() {
        // delivered == "unknown" must NEVER trigger sender invalidation (would risk double-send with new clientId)
        assertFalse(OutboundSenderRules.shouldInvalidateMessagingSenders("outbound_send_refused", "unknown", status = 400, hadSenderSelection = true))
        assertFalse(OutboundSenderRules.shouldInvalidateMessagingSenders("invalid_sender_selection", "unknown", status = 400, hadSenderSelection = true))
        assertFalse(OutboundSenderRules.shouldInvalidateInboxSenders("invalid_sender_selection", "unknown", status = 400, hadSenderSelection = true))

        // 503 inbox_send_unrecorded (delivered="none") must NOT be misclassified as SenderChanged
        assertFalse(OutboundSenderRules.shouldInvalidateMessagingSenders("inbox_send_unrecorded", "none", status = 503, hadSenderSelection = true))
        assertFalse(OutboundSenderRules.shouldInvalidateInboxSenders("inbox_send_unrecorded", "none", status = 503, hadSenderSelection = true))

        // Explicit sender invalidation with non-unknown delivery MUST trigger
        assertTrue(OutboundSenderRules.shouldInvalidateMessagingSenders("outbound_send_refused", "none", status = 400, hadSenderSelection = true))
        assertTrue(OutboundSenderRules.shouldInvalidateInboxSenders("invalid_sender_selection", "none", status = 400, hadSenderSelection = true))
    }
}
