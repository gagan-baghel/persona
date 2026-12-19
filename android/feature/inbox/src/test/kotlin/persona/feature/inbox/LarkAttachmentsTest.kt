package persona.feature.inbox

import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.async
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.flowOf
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.InboxEntry
import persona.core.contracts.api.LARK_ATTACHMENTS_FEATURE
import persona.core.contracts.api.LARK_ATTACHMENT_REPLY_FEATURE
import persona.core.contracts.api.LarkAttachmentKind
import persona.core.contracts.api.LarkAttachmentOfflineException
import persona.core.contracts.api.LarkAttachmentReceipt
import persona.core.contracts.api.LarkAttachmentReceiptMissing
import persona.core.contracts.api.LarkAttachmentRoute
import persona.core.contracts.api.LarkAttachmentUpload
import persona.core.contracts.api.ManagerPins
import persona.core.hub.HubError
import persona.core.hub.HubFailure
import persona.core.inbox.*
import java.io.File
import java.nio.file.Files

/** #576 G121: unit tests for batch fitting, error classification, sequential upload controller, and PinnedInboxRepository forwarding. */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
class LarkAttachmentsTest {
    private val resources get() = ApplicationProvider.getApplicationContext<android.content.Context>().resources

    private fun staged(id: String, kind: LarkAttachmentKind, name: String): LarkStagedAttachment {
        val file = Files.createTempFile("lark-staged-", name).toFile().apply {
            writeBytes("payload-$id".toByteArray())
            deleteOnExit()
        }
        return LarkStagedAttachment(
            id = id,
            clientId = "cid-$id",
            kind = kind,
            name = name,
            mime = if (kind == LarkAttachmentKind.Image) "image/jpeg" else "application/pdf",
            file = file,
            size = file.length(),
        )
    }

    @Test fun fitBatchEnforcesMax4LimitAndCountsDroppedItems() {
        assertEquals(LarkAttachmentPickFit(listOf(1, 2, 3, 4), 1), fitLarkAttachmentPick(0, listOf(1, 2, 3, 4, 5)))
        assertEquals(LarkAttachmentPickFit(listOf(1), 2), fitLarkAttachmentPick(3, listOf(1, 2, 3)))
        assertEquals(LarkAttachmentPickFit(emptyList<Int>(), 2), fitLarkAttachmentPick(4, listOf(1, 2)))
    }

    @Test fun errorClassifiersDistinguishOlderHubDefiniteRefusalAndUnknownFileOutcome() {
        assertTrue(isLarkAttachmentUnsupportedStatus(HubFailure(HubError.Server, status = 404)))
        assertTrue(isLarkAttachmentUnsupportedStatus(HubFailure(HubError.Server, status = 405)))
        assertTrue(isLarkAttachmentUnsupportedStatus(HubFailure(HubError.Server, status = 501)))
        assertFalse(isLarkAttachmentUnsupportedStatus(HubFailure(HubError.Server, status = 400)))
        assertFalse(isLarkAttachmentUnsupportedStatus(HubFailure(HubError.Server, status = 500)))

        assertFalse(isLarkFileOutcomeUnknown(HubFailure(HubError.Server, status = 400)))
        assertFalse(isLarkFileOutcomeUnknown(HubFailure(HubError.Server, status = 413)))
        assertFalse(isLarkFileOutcomeUnknown(HubFailure(HubError.Server, status = 429)))
        assertFalse(isLarkFileOutcomeUnknown(HubFailure(HubError.NoNetwork)))
        assertFalse(isLarkFileOutcomeUnknown(HubFailure(HubError.Unreachable)))
        assertFalse(isLarkFileOutcomeUnknown(LarkAttachmentOfflineException()))
        assertFalse(isLarkFileOutcomeUnknown(IllegalArgumentException("missing")))
        assertTrue(isLarkFileOutcomeUnknown(HubFailure(HubError.Server, status = 408)))
        assertTrue(isLarkFileOutcomeUnknown(HubFailure(HubError.Server, status = 502)))
        assertTrue(isLarkFileOutcomeUnknown(HubFailure(HubError.Timeout)))
        assertTrue(isLarkFileOutcomeUnknown(LarkAttachmentReceiptMissing()))
    }

    @Test fun offlineFileSubmitRemainsRetryableAndSucceedsOnceOnline() = runBlocking {
        val controller = LarkAttachmentDraftController()
        val fileItem = staged("f-off", LarkAttachmentKind.File, "proposal.pdf")
        controller.addStaged(listOf(fileItem))

        var offline = true
        var attempts = 0
        val repo = FakeRepo { _, upload ->
            attempts++
            if (offline) throw LarkAttachmentOfflineException()
            LarkAttachmentReceipt("om_${upload.clientId}")
        }

        val firstAttempt = controller.sendAll(
            repo, "oc_1", LarkAttachmentRoute(), setOf(LARK_ATTACHMENTS_FEATURE), false, resources,
        )
        assertFalse(firstAttempt)
        assertEquals(1, attempts)
        val afterOffline = controller.state.value
        assertFalse(afterOffline.hasUnknownFile)
        assertTrue(afterOffline.hasSendableAttachments)
        assertEquals(1, afterOffline.items.size)
        assertFalse(afterOffline.items.first().outcomeUnknown)
        assertTrue(afterOffline.items.first().canSend)
        assertTrue(afterOffline.notice!!.contains("proposal.pdf"))
        assertTrue(afterOffline.notice!!.contains(resources.getString(R.string.inbox_conn_waiting_network)))
        assertTrue(fileItem.file.exists())

        offline = false
        val retryAttempt = controller.sendAll(
            repo, "oc_1", LarkAttachmentRoute(), setOf(LARK_ATTACHMENTS_FEATURE), false, resources,
        )
        assertTrue(retryAttempt)
        assertEquals(2, attempts)
        assertTrue(controller.state.value.items.isEmpty())
        assertFalse(fileItem.file.exists())
    }

    @Test fun partialFailureRetainsRemainingAttachmentsAndRetryReusesClientId() = runBlocking {
        val controller = LarkAttachmentDraftController()
        val first = staged("1", LarkAttachmentKind.Image, "a.jpg")
        val second = staged("2", LarkAttachmentKind.File, "b.pdf")
        val third = staged("3", LarkAttachmentKind.Image, "c.jpg")
        controller.addStaged(listOf(first, second, third))

        val sentClientIds = mutableListOf<String>()
        var failSecond = true
        val repo = FakeRepo { _, upload ->
            sentClientIds += upload.clientId
            if (upload.clientId == "cid-2" && failSecond) {
                failSecond = false
                throw HubFailure(HubError.Server, message = "rate limited", status = 429)
            }
            LarkAttachmentReceipt("om_${upload.clientId}")
        }

        val firstRun = controller.sendAll(
            repository = repo,
            feedId = "oc_1",
            route = LarkAttachmentRoute(),
            hubFeatures = setOf(LARK_ATTACHMENTS_FEATURE),
            alternateSender = false,
            resources = resources,
        )
        assertTrue(firstRun) // first attachment succeeded
        assertEquals(listOf("cid-1", "cid-2"), sentClientIds)
        assertEquals(listOf("2", "3"), controller.state.value.items.map { it.id })
        assertFalse(first.file.exists()) // cleaned up on success
        assertTrue(second.file.exists()) // retained for retry
        assertFalse(controller.state.value.items.first().outcomeUnknown) // 429 is definite refusal, retryable
        assertNotNull(controller.state.value.notice)

        // Retry sends only remaining items reusing exact clientId
        val retryRun = controller.sendAll(
            repository = repo,
            feedId = "oc_1",
            route = LarkAttachmentRoute(),
            hubFeatures = setOf(LARK_ATTACHMENTS_FEATURE),
            alternateSender = false,
            resources = resources,
        )
        assertTrue(retryRun)
        assertEquals(listOf("cid-1", "cid-2", "cid-2", "cid-3"), sentClientIds)
        assertTrue(controller.state.value.items.isEmpty())
    }

    @Test fun unknownFileFailureBlocksAutoRetryAndOlderHub404ShowsUpgradeNotice() = runBlocking {
        val controller = LarkAttachmentDraftController()
        val fileItem = staged("f1", LarkAttachmentKind.File, "report.pdf")
        controller.addStaged(listOf(fileItem))

        var attempts = 0
        val timeoutRepo = FakeRepo { _, _ ->
            attempts++
            throw HubFailure(HubError.Server, status = 504)
        }
        val result = controller.sendAll(
            timeoutRepo, "oc_1", LarkAttachmentRoute(), setOf(LARK_ATTACHMENTS_FEATURE), false, resources,
        )
        assertFalse(result)
        assertEquals(1, attempts)
        assertTrue(controller.state.value.hasUnknownFile)
        assertFalse(controller.state.value.hasSendableAttachments)
        assertTrue(controller.state.value.notice!!.contains("report.pdf"))

        // Second sendAll MUST NOT reupload the unconfirmed file
        val secondResult = controller.sendAll(
            timeoutRepo, "oc_1", LarkAttachmentRoute(), setOf(LARK_ATTACHMENTS_FEATURE), false, resources,
        )
        assertFalse(secondResult)
        assertEquals(1, attempts)

        // Older hub 404/405/501 shows upgrade notice
        val controller2 = LarkAttachmentDraftController()
        controller2.addStaged(listOf(staged("i1", LarkAttachmentKind.Image, "photo.jpg")))
        val oldHubRepo = FakeRepo { _, _ -> throw HubFailure(HubError.Server, status = 501) }
        controller2.sendAll(oldHubRepo, "oc_1", LarkAttachmentRoute(), emptySet(), false, resources)
        assertEquals(resources.getString(R.string.inbox_lark_attach_upgrade), controller2.state.value.notice)
    }

    @Test fun featureGatesAlternateSenderDuplicateSubmitAndPinnedForwarding() = runBlocking {
        val controller = LarkAttachmentDraftController()
        val gate = CompletableDeferred<Unit>()
        controller.addStaged(listOf(staged("1", LarkAttachmentKind.Image, "one.jpg")))

        // Alternate sender blocks send
        val blockerSender = controller.preSendBlocker(LarkAttachmentRoute(), setOf(LARK_ATTACHMENTS_FEATURE), alternateSender = true, resources)
        assertEquals(resources.getString(R.string.inbox_lark_attach_native_only), blockerSender)

        // Missing lark_attachment_reply blocks thread/quote route
        val blockerQuote = controller.preSendBlocker(
            LarkAttachmentRoute(replyTo = "om_root", thread = true),
            setOf(LARK_ATTACHMENTS_FEATURE),
            alternateSender = false,
            resources,
        )
        assertEquals(resources.getString(R.string.inbox_lark_attach_quote_unsupported), blockerQuote)

        // Duplicate submit while in flight is ignored, and PinnedInboxRepository forwards ManagerPins
        var seenPinnedManager: String? = null
        var callCount = 0
        val baseRepo = FakeRepo { feedId, _ ->
            callCount++
            seenPinnedManager = currentCoroutineContext()[ManagerPins]?.manager(listOf("lark", "conversations", feedId))
            gate.await()
            LarkAttachmentReceipt("om_ok")
        }
        val pinned = baseRepo.pinned(ManagerPins.of(listOf(listOf("lark", "conversations", "oc_pinned")), "mgr-work"))
        val firstJob = async {
            controller.sendAll(
                pinned, "oc_pinned", LarkAttachmentRoute(replyTo = "om_root", thread = true),
                setOf(LARK_ATTACHMENTS_FEATURE, LARK_ATTACHMENT_REPLY_FEATURE), false, resources,
            )
        }
        while (!controller.state.value.sending) kotlinx.coroutines.yield()
        val duplicate = controller.sendAll(
            pinned, "oc_pinned", LarkAttachmentRoute(replyTo = "om_root", thread = true),
            setOf(LARK_ATTACHMENTS_FEATURE, LARK_ATTACHMENT_REPLY_FEATURE), false, resources,
        )
        assertFalse(duplicate)
        gate.complete(Unit)
        assertTrue(firstJob.await())
        assertEquals(1, callCount)
        assertEquals("mgr-work", seenPinnedManager)
    }

    private class FakeRepo(
        private val onUpload: suspend (String, LarkAttachmentUpload) -> LarkAttachmentReceipt,
    ) : InboxRepository {
        override val entries = MutableStateFlow(emptyList<InboxEntry>())
        override val snapshot = MutableStateFlow(InboxSnapshot())
        override val connectionState = flowOf(ConnectionState.Online)
        override suspend fun refresh() = Unit
        override fun conversation(feedId: String, startPosition: Long?) = flowOf(LarkConversation())
        override suspend fun loadOlder(feedId: String) = Unit
        override suspend fun refreshConversation(feedId: String) = Unit
        override suspend fun setDone(itemId: String, done: Boolean) = Unit
        override suspend fun readDraft(target: ReplyTarget): ReplyDraft? = null
        override suspend fun saveDraft(target: ReplyTarget, draft: ReplyDraft) = Unit
        override suspend fun reply(target: ReplyTarget, request: ReplyRequest) = Unit
        override suspend fun downloadFile(file: LarkPart.File): String = error("unused")
        override suspend fun sendLarkAttachment(feedId: String, upload: LarkAttachmentUpload): LarkAttachmentReceipt =
            onUpload(feedId, upload)
    }
}
