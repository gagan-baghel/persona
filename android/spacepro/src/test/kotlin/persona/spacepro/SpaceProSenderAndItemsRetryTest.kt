package persona.spacepro

import java.net.SocketTimeoutException
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.atomic.AtomicInteger
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.HubScope
import persona.core.contracts.Interaction
import persona.core.contracts.Item
import persona.core.contracts.ItemsResponse
import persona.core.contracts.Machine
import persona.core.contracts.Resolution
import persona.core.contracts.SenderOption
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ChatTransport
import persona.core.contracts.api.ItemsErrorKind
import persona.core.contracts.api.ItemsQuery
import persona.core.contracts.api.MessageRequest
import persona.core.contracts.api.MessageTransport
import persona.core.contracts.api.MessageTransportResult
import persona.core.contracts.api.ResolveOutcome
import persona.core.contracts.generated.VoiceLintEditReason
import persona.core.contracts.generated.VoiceLintHardBlock
import persona.core.contracts.generated.VoiceLintHardBlockCode
import persona.core.contracts.generated.VoiceLintLang
import persona.core.contracts.generated.VoiceLintReport
import persona.core.domain.answer.AnswerAction
import persona.core.domain.answer.AnswerDraft
import persona.core.domain.answer.OutboundDraftHash
import persona.core.domain.tasks.SessionReviewPresentation
import persona.core.hub.HubError
import persona.core.hub.HubFailure
import persona.spacepro.state.SpatialAppController
import persona.spacepro.state.SpatialApprovalReceipt
import persona.spacepro.state.SubwindowTab

class SpaceProSenderAndItemsRetryTest {
    private val key = SessionKey("m1", "s1")

    private class FakeSpatialChatTransport(
        private val onItems: suspend (SessionKey, ItemsQuery) -> ItemsResponse,
        private val onResolve: suspend (Interaction, Resolution) -> ResolveOutcome = { _, _ -> ResolveOutcome() },
        private val onInteractions: suspend () -> List<Interaction> = { emptyList() },
    ) : ChatTransport {
        val resolutions = CopyOnWriteArrayList<Pair<String, Resolution>>()
        val interactionsRefreshCount = AtomicInteger(0)
        override suspend fun machines(): List<Machine> = emptyList()
        override suspend fun sessions(): List<Session> = emptyList()
        override suspend fun interactions(): List<Interaction> {
            interactionsRefreshCount.incrementAndGet()
            return onInteractions()
        }
        override suspend fun items(session: SessionKey, query: ItemsQuery): ItemsResponse = onItems(session, query)
        override suspend fun fullItem(session: SessionKey, itemId: String): Item = Item(itemId, 1)
        override suspend fun image(session: SessionKey, itemId: String): ByteArray = ByteArray(0)
        override suspend fun resolve(id: String, resolution: Resolution) {
            resolutions += id to resolution
        }
        override suspend fun resolveOccurrence(interaction: Interaction, resolution: Resolution, handoffCard: Boolean): ResolveOutcome {
            resolutions += interaction.id to resolution
            return onResolve(interaction, resolution)
        }
    }

    private val noopMessages = object : MessageTransport {
        override val readyToSend: StateFlow<Boolean> = MutableStateFlow(true)
        override val supportsClientOps: Boolean = false
        override suspend fun send(request: MessageRequest): MessageTransportResult = MessageTransportResult.Accepted
    }

    private suspend fun awaitUntil(predicate: () -> Boolean) = withTimeout(5_000) {
        while (!predicate()) delay(5)
    }

    @Test
    fun formatUserFacingErrorLocalizes400SenderAndEditedTextRefusals() {
        val senderErr = HubFailure(HubError.Server, "selected_sender is invalid or unavailable for this card", status = 400)
        assertEquals("hub_err_sender_invalid", SpatialAppController.formatUserFacingError(senderErr, "en"))
        assertEquals("hub_err_sender_invalid", SpatialAppController.formatUserFacingError(senderErr, "zh-Hans"))

        val editedErr = HubFailure(HubError.Server, "edited_text requires an editable permission card and a plain allow", status = 400)
        assertEquals("hub_err_edited_text_invalid", SpatialAppController.formatUserFacingError(editedErr, "en"))
        assertEquals("hub_err_edited_text_invalid", SpatialAppController.formatUserFacingError(editedErr, "ja"))

        val ackErr = HubFailure(HubError.Server, "ack required", status = 400, code = "voice_lint_ack_required")
        assertEquals("hub_err_voice_lint_ack_required", SpatialAppController.formatUserFacingError(ackErr, "en"))
        assertEquals("hub_err_voice_lint_ack_required", SpatialAppController.formatUserFacingError(ackErr, "zh-Hans"))

        // HTTP 409 approved_text_mismatch MUST map cleanly across all locales!
        val mismatch409 = HubFailure(HubError.Server, "HTTP 409", status = 409, code = "approved_text_mismatch")
        assertEquals("hub_err_approved_text_mismatch", SpatialAppController.formatUserFacingError(mismatch409, "en"))
        assertEquals("hub_err_approved_text_mismatch", SpatialAppController.formatUserFacingError(mismatch409, "zh-Hans"))
        assertEquals("hub_err_approved_text_mismatch", SpatialAppController.formatUserFacingError(mismatch409, "ja"))

        val editReasonErr = HubFailure(HubError.Server, "invalid edit_reason", status = 400, code = "invalid_edit_reason")
        assertEquals("hub_err_invalid_edit_reason", SpatialAppController.formatUserFacingError(editReasonErr, "en"))
        assertEquals("hub_err_invalid_edit_reason", SpatialAppController.formatUserFacingError(editReasonErr, "ja"))
    }

    @Test
    fun resolveInteractionEnforcesVoiceGateHardBlocksSha256AndEditReasonSemantics() = runBlocking {
        val job = SupervisorJob()
        val scope = CoroutineScope(job + Dispatchers.Default)
        val transport = FakeSpatialChatTransport(onItems = { _, _ -> ItemsResponse() })
        val controller = SpatialAppController(scope)
        controller.installLiveTransportsForTest(HubScope("hub1", "gen-vg"), noopMessages, null, chatTransport = transport)

        val card = Interaction(
            id = "ix-sp-voice-1",
            machineId = "m1",
            sessionId = "s1",
            kind = "permission",
            toolName = "lark_send",
            editableText = "第一行\r\n第二行",
            draftSha256 = OutboundDraftHash.sha256Hex("第一行\r\n第二行"),
            alwaysHonored = true,
            lintReport = VoiceLintReport(
                lang = VoiceLintLang.Zh,
                hardBlocks = listOf(
                    VoiceLintHardBlock(code = VoiceLintHardBlockCode.NEWNUMBER, msg = "新增数字"),
                ),
            ),
        )
        try {
            // Unacked & unedited Allow and Always are blocked before transport send.
            controller.resolveInteraction(card, AnswerAction.Allow, AnswerDraft())
            controller.resolveInteraction(card, AnswerAction.Allow, AnswerDraft(editedText = "第一行\n第二行"))
            controller.resolveInteraction(card, AnswerAction.Always, AnswerDraft(ackHardBlocks = true))
            delay(50)
            assertTrue(transport.resolutions.isEmpty())

            // Acked unedited Allow sends ack_hard_blocks=true and canonical SHA-256.
            controller.resolveInteraction(card, AnswerAction.Allow, AnswerDraft(ackHardBlocks = true))
            awaitUntil { transport.resolutions.size == 1 }
            val ackedRes = transport.resolutions[0].second
            assertEquals(true, ackedRes.allow)
            assertEquals(true, ackedRes.ackHardBlocks)
            assertEquals("61f8655a9b219b9ce122c6c7cd59ad09feac38240699cfec8d0c9b1e81a748ab", ackedRes.approvedTextSha256)
            assertNull(ackedRes.editedText)
            assertNull(ackedRes.editReason)

            // Edited Allow hashes edited text, omits ack_hard_blocks, and carries edit_reason.
            controller.resolveInteraction(
                card,
                AnswerAction.Allow,
                AnswerDraft(editedText = "Ship 🚀🎉 now", editReason = VoiceLintEditReason.FactError),
            )
            awaitUntil { transport.resolutions.size == 2 }
            val editedRes = transport.resolutions[1].second
            assertEquals("Ship 🚀🎉 now", editedRes.editedText)
            assertEquals("a7173d6f2f27a86bc92ace6e12ededf9407587403158f09a72c81ddfb7aa0c5d", editedRes.approvedTextSha256)
            assertEquals(VoiceLintEditReason.FactError, editedRes.editReason)
            assertNull(editedRes.ackHardBlocks)

            // Deny carries edit_reason and strips ack_hard_blocks / approved_text_sha256 / edited_text.
            controller.resolveInteraction(
                card,
                AnswerAction.Deny,
                AnswerDraft(
                    message = "不准确",
                    editedText = "Should strip",
                    ackHardBlocks = true,
                    editReason = VoiceLintEditReason.Overstepped,
                ),
            )
            awaitUntil { transport.resolutions.size == 3 }
            val denyRes = transport.resolutions[2].second
            assertEquals(false, denyRes.allow)
            assertEquals("不准确", denyRes.message)
            assertEquals(VoiceLintEditReason.Overstepped, denyRes.editReason)
            assertNull(denyRes.ackHardBlocks)
            assertNull(denyRes.approvedTextSha256)
            assertNull(denyRes.editedText)
        } finally {
            job.cancelAndJoin()
        }
    }

    @Test
    fun voiceGateRefusalsRefreshPendingInteractionsAndIncrementAckResetGeneration() = runBlocking {
        val job = SupervisorJob()
        val scope = CoroutineScope(job + Dispatchers.Default)
        val staleCard = Interaction(
            id = "ix-sp-409",
            machineId = "m1",
            sessionId = "s1",
            kind = "permission",
            toolName = "lark_send",
            createdAt = "2026-12-09T00:00:00Z",
            editableText = "Stale draft",
            draftSha256 = OutboundDraftHash.sha256Hex("Stale draft"),
            lintReport = VoiceLintReport(
                lang = VoiceLintLang.En,
                hardBlocks = listOf(VoiceLintHardBlock(code = VoiceLintHardBlockCode.NEWNUMBER, msg = "New number")),
            ),
        )
        val updatedCard = staleCard.copy(
            editableText = "Fresh server draft",
            draftSha256 = OutboundDraftHash.sha256Hex("Fresh server draft"),
        )
        val resolveKey = SessionReviewPresentation.occurrenceKey(staleCard)
        val resolveAttempt = AtomicInteger(0)
        var serverPending = listOf(updatedCard)
        val transport = FakeSpatialChatTransport(
            onItems = { _, _ -> ItemsResponse() },
            onResolve = { _, _ ->
                when (resolveAttempt.incrementAndGet()) {
                    1 -> throw HubFailure(HubError.Server, "HTTP 409", status = 409, code = "approved_text_mismatch")
                    2 -> throw HubFailure(HubError.Server, "ack required", status = 400, code = "voice_lint_ack_required")
                    else -> ResolveOutcome()
                }
            },
            onInteractions = { serverPending },
        )
        val controller = SpatialAppController(scope)
        controller.installLiveTransportsForTest(HubScope("hub1", "gen-409"), noopMessages, null, chatTransport = transport)
        try {
            // 1) HTTP 409 approved_text_mismatch refreshes pending card to latest draft AND bumps ack reset generation.
            controller.resolveInteraction(staleCard, AnswerAction.Allow, AnswerDraft(ackHardBlocks = true))
            awaitUntil {
                transport.interactionsRefreshCount.get() == 1 &&
                    controller.state.value.resolvingInteractionIds.isEmpty()
            }
            assertEquals("hub_err_approved_text_mismatch", controller.state.value.bannerNotice)
            assertEquals(1, controller.state.value.pendingInteractions.size)
            assertEquals("Fresh server draft", controller.state.value.pendingInteractions.single().editableText)
            assertEquals(1, controller.state.value.interactionAckResetGenerations[resolveKey])

            // 2) HTTP 400 voice_lint_ack_required with the SAME card still refreshes AND bumps ack reset generation.
            controller.resolveInteraction(updatedCard, AnswerAction.Allow, AnswerDraft(editedText = "Residual risk edit"))
            awaitUntil {
                transport.interactionsRefreshCount.get() == 2 &&
                    controller.state.value.resolvingInteractionIds.isEmpty()
            }
            assertEquals("hub_err_voice_lint_ack_required", controller.state.value.bannerNotice)
            assertEquals(2, controller.state.value.interactionAckResetGenerations[resolveKey])

            // 3) Once resolved and removed from pendingInteractions, ack reset generation entry is pruned cleanly.
            serverPending = emptyList()
            controller.resolveInteraction(updatedCard, AnswerAction.Allow, AnswerDraft(ackHardBlocks = true))
            awaitUntil {
                controller.state.value.pendingInteractions.isEmpty() &&
                    controller.state.value.resolvingInteractionIds.isEmpty()
            }
            assertNull(controller.state.value.interactionAckResetGenerations[resolveKey])
        } finally {
            job.cancelAndJoin()
        }
    }

    @Test
    fun resolveInteractionEnforcesNonAutoPromotionAndStripsSenderOnDeny() = runBlocking {
        val job = SupervisorJob()
        val scope = CoroutineScope(job + Dispatchers.Default)
        val transport = FakeSpatialChatTransport(onItems = { _, _ -> ItemsResponse() })
        val controller = SpatialAppController(scope)
        controller.installLiveTransportsForTest(HubScope("hub1", "gen1"), noopMessages, null, chatTransport = transport)

        val botDisabled = SenderOption(key = "bot:1", label = "Bot", connector = "larkcli", identity = "bot", disabled = true, unavailableReason = "Not in chat")
        val userEnabled = SenderOption(key = "user:1", label = "Me", connector = "lark", identity = "user", disabled = false)
        val card = Interaction(
            id = "ix-sp-1",
            machineId = "m1",
            sessionId = "s1",
            kind = "permission",
            toolName = "lark_send",
            senderOptions = listOf(botDisabled, userEnabled),
            defaultSender = "bot:1",
            editableText = "Original",
        )
        try {
            // Non-Auto-Promotion: disabled default without explicit pick must not send resolve.
            controller.resolveInteraction(card, AnswerAction.Allow, AnswerDraft())
            delay(50)
            assertTrue(transport.resolutions.isEmpty())

            // Always is blocked for sender_options cards.
            controller.resolveInteraction(card, AnswerAction.Always, AnswerDraft(selectedSender = "user:1"))
            delay(50)
            assertTrue(transport.resolutions.isEmpty())

            // Deny strips selectedSender and editedText even if passed in draft.
            controller.resolveInteraction(card, AnswerAction.Deny, AnswerDraft(message = "Skip", selectedSender = "user:1", editedText = "Changed"))
            awaitUntil { transport.resolutions.size == 1 }
            val denyRes = transport.resolutions[0].second
            assertEquals(false, denyRes.allow)
            assertEquals("Skip", denyRes.message)
            assertNull(denyRes.selectedSender)
            assertNull(denyRes.editedText)

            // Explicit enabled pick + modified text sends both and publishes localized approval receipt.
            controller.resolveInteraction(card, AnswerAction.Allow, AnswerDraft(selectedSender = "user:1", editedText = "Updated"))
            awaitUntil { transport.resolutions.size == 2 && controller.state.value.approvalReceipt?.interactionId == "ix-sp-1" && controller.state.value.approvalReceipt?.kind == SpatialApprovalReceipt.Kind.Allowed }
            val allowRes = transport.resolutions[1].second
            assertEquals(true, allowRes.allow)
            assertEquals("user:1", allowRes.selectedSender)
            assertEquals("Updated", allowRes.editedText)
            val receipt = controller.state.value.approvalReceipt!!
            assertEquals(SpatialApprovalReceipt.Kind.Allowed, receipt.kind)
            assertTrue(receipt.edited)
            assertEquals("Me", receipt.senderLabel)
            assertNull(receipt.denyReason)

            // Static receipt builder reflects authoritative `already` resolution and deny reason too.
            val alreadyDenied = SpatialAppController.buildApprovalReceipt(
                interaction = card,
                submitted = allowRes,
                outcome = ResolveOutcome(already = true, resolution = Resolution(allow = false, message = "Policy denied")),
            )!!
            assertEquals(SpatialApprovalReceipt.Kind.Denied, alreadyDenied.kind)
            assertFalse(alreadyDenied.edited)
            assertNull(alreadyDenied.senderLabel)
            assertEquals("Policy denied", alreadyDenied.denyReason)
        } finally {
            job.cancelAndJoin()
        }
    }

    @Test
    fun itemsTimeoutTriggersBoundedThreeAutoRetriesAndNonRetryable404DoesNot() = runBlocking {
        val job = SupervisorJob()
        val scope = CoroutineScope(job + Dispatchers.Default)
        val attempts = AtomicInteger(0)
        val transport = FakeSpatialChatTransport(onItems = { _, _ ->
            attempts.incrementAndGet()
            throw SocketTimeoutException("timed out")
        })
        val controller = SpatialAppController(scope).apply {
            itemsAutoRetryDelaysMs = longArrayOf(20L, 25L, 30L)
        }
        controller.installLiveTransportsForTest(HubScope("hub1", "gen1"), noopMessages, null, chatTransport = transport)
        try {
            controller.loadSessionItems(key)
            awaitUntil {
                val load = controller.state.value.itemsLoadBySession[key]
                attempts.get() == 4 && load != null && !load.retrying && !load.autoRetryPending
            }
            delay(80)
            assertEquals(4, attempts.get())
            assertEquals(ItemsErrorKind.Timeout, controller.state.value.itemsLoadBySession[key]?.errorKind)
            assertFalse(controller.state.value.itemsLoadBySession[key]?.anchored == true)

            // Now test non-retryable 404 and not_loaded on fresh sessions -> 0 auto-retries.
            val key404 = SessionKey("m1", "s-404")
            val attempts404 = AtomicInteger(0)
            val transport404 = FakeSpatialChatTransport(onItems = { _, _ ->
                attempts404.incrementAndGet()
                throw HubFailure(HubError.Server, "Not found", status = 404, code = "not_found")
            })
            controller.installLiveTransportsForTest(HubScope("hub1", "gen2"), noopMessages, null, chatTransport = transport404)
            controller.loadSessionItems(key404)
            awaitUntil { attempts404.get() == 1 && controller.state.value.itemsLoadBySession[key404]?.errorKind == ItemsErrorKind.Unavailable }
            delay(80)
            assertEquals(1, attempts404.get())
            assertFalse(controller.state.value.itemsLoadBySession[key404]?.autoRetryPending == true)

            val keyNotLoaded = SessionKey("m1", "s-not-loaded")
            val attemptsNotLoaded = AtomicInteger(0)
            val transportNotLoaded = FakeSpatialChatTransport(onItems = { _, _ ->
                attemptsNotLoaded.incrementAndGet()
                throw HubFailure(HubError.Server, "Not loaded", status = 503, code = "not_loaded")
            })
            controller.installLiveTransportsForTest(HubScope("hub1", "gen3"), noopMessages, null, chatTransport = transportNotLoaded)
            controller.loadSessionItems(keyNotLoaded)
            awaitUntil { attemptsNotLoaded.get() == 1 && controller.state.value.itemsLoadBySession[keyNotLoaded]?.errorKind == ItemsErrorKind.Unavailable }
            delay(80)
            assertEquals(1, attemptsNotLoaded.get())
            assertFalse(controller.state.value.itemsLoadBySession[keyNotLoaded]?.autoRetryPending == true)
        } finally {
            job.cancelAndJoin()
        }
    }

    @Test
    fun consecutiveFallbackResponsesConvergeAfterThreeRetriesAndOmitSinceSeqWhileUnanchored() = runBlocking {
        val job = SupervisorJob()
        val scope = CoroutineScope(job + Dispatchers.Default)
        val attempts = AtomicInteger(0)
        val transport = FakeSpatialChatTransport(onItems = { _, _ ->
            val n = attempts.incrementAndGet()
            if (n <= 4) {
                ItemsResponse(items = listOf(Item("10#0", 10, role = "assistant", kind = "text", text = "Partial")), hasMore = true, toSeq = 10, fallback = true)
            } else {
                ItemsResponse(items = listOf(Item("1#0", 1, role = "assistant", kind = "text", text = "Full"), Item("10#0", 10, role = "assistant", kind = "text", text = "Partial")), hasMore = false, toSeq = 10, fallback = false)
            }
        })
        val controller = SpatialAppController(scope).apply {
            itemsAutoRetryDelaysMs = longArrayOf(15L, 20L, 25L)
        }
        controller.installLiveTransportsForTest(HubScope("hub1", "gen-fb"), noopMessages, null, chatTransport = transport)
        try {
            controller.loadSessionItems(key)
            awaitUntil {
                val load = controller.state.value.itemsLoadBySession[key]
                attempts.get() == 4 && load != null && !load.retrying && !load.autoRetryPending
            }
            delay(80)
            assertEquals("Initial + 3 fallback retries = 4 attempts total", 4, attempts.get())
            assertEquals("Retry job handles must be cleaned up when budget is exhausted", 0, controller.activeItemsAutoRetryCountForTest())
            val unanchoredLoad = controller.state.value.itemsLoadBySession[key]!!
            assertFalse(unanchoredLoad.anchored)
            assertTrue(unanchoredLoad.partial)
            assertFalse(unanchoredLoad.autoRetryPending)

            // Even with items present from fallback, unanchored subscribe payload MUST omit since_seq!
            val unanchoredSub = controller.buildSessionSubscribePayload(key)
            assertNull("Unanchored session must NOT send since_seq on subscribe/reconnect", unanchoredSub["since_seq"])

            // Explicit manual retry receives authoritative non-fallback page -> anchors and allows since_seq!
            controller.retrySessionItems(key)
            awaitUntil { controller.state.value.itemsLoadBySession[key]?.anchored == true }
            val anchoredSub = controller.buildSessionSubscribePayload(key)
            assertEquals("10", anchoredSub["since_seq"]?.toString())
        } finally {
            job.cancelAndJoin()
        }
    }

    @Test
    fun switchingSessionsClosingSubwindowAndTeardownCancelPendingItemsRetries() = runBlocking {
        val job = SupervisorJob()
        val scope = CoroutineScope(job + Dispatchers.Default)
        val keyA = SessionKey("m1", "s-a")
        val keyB = SessionKey("m1", "s-b")
        val attemptsA = AtomicInteger(0)
        val attemptsB = AtomicInteger(0)
        val transport = FakeSpatialChatTransport(onItems = { target, _ ->
            if (target == keyA) {
                attemptsA.incrementAndGet()
                throw SocketTimeoutException("timeout A")
            } else {
                attemptsB.incrementAndGet()
                throw SocketTimeoutException("timeout B")
            }
        })
        val controller = SpatialAppController(scope).apply {
            itemsAutoRetryDelaysMs = longArrayOf(5_000L, 5_000L, 5_000L)
        }
        controller.installLiveTransportsForTest(HubScope("hub1", "gen-cancel"), noopMessages, null, chatTransport = transport)
        try {
            // Open session A -> timeout arms retry job.
            controller.openAgentInSubwindow(keyA, SubwindowTab.Chat)
            awaitUntil { attemptsA.get() == 1 && controller.activeItemsAutoRetryCountForTest() == 1 }

            // Close subwindow -> immediately cancels and clears session A retry job!
            controller.closeSubwindow()
            assertEquals(0, controller.activeItemsAutoRetryCountForTest())
            assertFalse(controller.state.value.itemsLoadBySession[keyA]?.autoRetryPending == true)

            // Open session B -> timeout arms retry job; teardown via new hub install cancels all retry jobs!
            controller.openAgentInSubwindow(keyB, SubwindowTab.Chat)
            awaitUntil { attemptsB.get() == 1 && controller.activeItemsAutoRetryCountForTest() == 1 }
            controller.installLiveTransportsForTest(HubScope("hub1", "gen-cancel-2"), noopMessages, null, chatTransport = transport)
            assertEquals("Hub teardown must cancel all itemsAutoRetryJobs", 0, controller.activeItemsAutoRetryCountForTest())
        } finally {
            job.cancelAndJoin()
        }
    }
}
