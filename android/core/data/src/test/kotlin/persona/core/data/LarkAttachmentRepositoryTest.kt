package persona.core.data

import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withContext
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.fail
import org.junit.Test
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.InboxAssistantConnection
import persona.core.contracts.api.InboxAssistantTransport
import persona.core.contracts.api.InteractionCenter
import persona.core.contracts.api.LarkAttachmentKind
import persona.core.contracts.api.LarkAttachmentOfflineException
import persona.core.contracts.api.LarkAttachmentReceiptMissing
import persona.core.contracts.api.LarkAttachmentRoute
import persona.core.contracts.api.LarkAttachmentUpload
import persona.core.contracts.api.ManagerPins
import persona.core.contracts.api.RequestManager
import persona.core.contracts.api.SessionsRepository
import java.io.File
import java.nio.file.Files

/** #576 G121: repository-level receipt validation, manager resolution, and offline gating for Lark attachments. */
class LarkAttachmentRepositoryTest {
    private data class RecordedCall(val kind: LarkAttachmentKind, val feedId: String, val upload: LarkAttachmentUpload, val manager: String?)

    private class FakeTransport : InboxAssistantTransport {
        override val scope = "hub-a/gen-1"
        val calls = mutableListOf<RecordedCall>()
        var nextImageResponse: JsonObject = buildJsonObject { put("message_id", "om_img_1") }
        var nextFileResponse: JsonObject = buildJsonObject { put("message_id", "om_file_1") }

        override suspend fun inbox() = buildJsonObject { put("items", kotlinx.serialization.json.JsonArray(emptyList())) }
        override suspend fun setDone(itemId: String, done: Boolean) = buildJsonObject {}
        override suspend fun reply(itemId: String?, feedId: String?, text: String, clientId: String) = buildJsonObject {}
        override suspend fun messages(feedId: String, around: Long?, before: String?, after: String?) = buildJsonObject {}
        override suspend fun assistant() = buildJsonObject {}
        override suspend fun createConversation(main: Boolean) = buildJsonObject {}
        override suspend fun pins() = buildJsonObject {}
        override suspend fun mutes() = buildJsonObject {}
        override suspend fun media(ref: String) = ByteArray(0)

        override suspend fun sendLarkImage(feedId: String, upload: LarkAttachmentUpload, manager: String?): JsonObject {
            calls += RecordedCall(LarkAttachmentKind.Image, feedId, upload, manager)
            return nextImageResponse
        }

        override suspend fun sendLarkFile(feedId: String, upload: LarkAttachmentUpload, manager: String?): JsonObject {
            calls += RecordedCall(LarkAttachmentKind.File, feedId, upload, manager)
            return nextFileResponse
        }
    }

    private fun newRepo(transport: FakeTransport, state: MutableStateFlow<ConnectionState> = MutableStateFlow(ConnectionState.Online)): Pair<RealInboxRepository, CoroutineScope> {
        val dir = Files.createTempDirectory("lark-attach-repo-").toFile().apply { deleteOnExit() }
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.Default)
        val journal = InboxReplyJournal(dir, transport.scope)
        val conn = object : InboxAssistantConnection {
            override val current: StateFlow<InboxAssistantTransport?> = MutableStateFlow(transport)
        }
        val hubConn = object : HubConnection {
            override val state: StateFlow<ConnectionState> = state
            override val events = kotlinx.coroutines.flow.MutableSharedFlow<persona.core.contracts.ServerEvent>()
            override fun reconnect() = Unit
            override fun send(message: JsonObject) = false
        }
        val sessions = object : SessionsRepository {
            override val sessions = MutableStateFlow(emptyList<persona.core.contracts.Session>())
            override val machines = MutableStateFlow(emptyList<persona.core.contracts.Machine>())
            override val listStatus = MutableStateFlow(persona.core.contracts.api.SessionListStatus())
            override suspend fun refresh() = Unit
        }
        val interactions = object : InteractionCenter {
            override val pending = MutableStateFlow(emptyList<persona.core.contracts.Interaction>())
            override suspend fun refresh() = Unit
            override suspend fun resolve(id: String, resolution: persona.core.contracts.Resolution) = Unit
        }
        val repo = RealInboxRepository(
            connection = conn,
            journal = journal,
            sessions = sessions,
            interactions = interactions,
            scope = scope,
            hubConnection = hubConn,
            download = { _, _ -> "content://test/file" },
        )
        return repo to scope
    }

    private fun tempFile(name: String, content: ByteArray = "abc".toByteArray()): File =
        Files.createTempFile("lark-repo-", name).toFile().apply { writeBytes(content); deleteOnExit() }

    @Test fun validatesImageAndFileReceiptsAndResolvesPinnedManagers() = runBlocking {
        val transport = FakeTransport()
        val (repo, scope) = newRepo(transport)
        try {
            val imgFile = tempFile(".jpg")
            val docFile = tempFile(".pdf")

            // 1. Image with valid message_id succeeds under ManagerPins
            val pins = ManagerPins.of(listOf(listOf("lark", "conversations", "oc_1")), "mgr-work")!!
            val imgReceipt = withContext(pins) {
                repo.sendLarkAttachment(
                    "oc_1",
                    LarkAttachmentUpload("c1", LarkAttachmentKind.Image, "a.jpg", "image/jpeg", imgFile, 3L, LarkAttachmentRoute("om_q", true, "om_root")),
                )
            }
            assertEquals("om_img_1", imgReceipt.messageId)
            assertEquals("mgr-work", transport.calls.last().manager)
            assertEquals("om_root", transport.calls.last().upload.route.effectiveThreadRoot)

            // 2. Explicit default RequestManager("") overrides ManagerPins
            withContext(pins + RequestManager("")) {
                repo.sendLarkAttachment(
                    "oc_1",
                    LarkAttachmentUpload("c2", LarkAttachmentKind.Image, "a.jpg", "image/jpeg", imgFile, 3L),
                )
            }
            assertNull(transport.calls.last().manager)

            // 3. Image missing message_id throws LarkAttachmentReceiptMissing
            transport.nextImageResponse = buildJsonObject { put("message_id", "") }
            try {
                repo.sendLarkAttachment("oc_1", LarkAttachmentUpload("c3", LarkAttachmentKind.Image, "a.jpg", "image/jpeg", imgFile, 3L))
                fail("Expected LarkAttachmentReceiptMissing for image without message_id")
            } catch (_: LarkAttachmentReceiptMissing) {
            }

            // 4. File without message_id or with local: id still returns accepted receipt (messageId = null)
            transport.nextFileResponse = buildJsonObject { put("message_id", "") }
            assertNull(
                repo.sendLarkAttachment("oc_1", LarkAttachmentUpload("c4", LarkAttachmentKind.File, "doc.pdf", "application/pdf", docFile, 3L)).messageId,
            )
            transport.nextFileResponse = buildJsonObject { put("message_id", "local:temp-1") }
            assertNull(
                repo.sendLarkAttachment("oc_1", LarkAttachmentUpload("c5", LarkAttachmentKind.File, "doc.pdf", "application/pdf", docFile, 3L)).messageId,
            )
        } finally {
            scope.cancel()
        }
    }

    @Test fun refusesUploadWhenOfflineWithoutTouchingTransport() = runBlocking {
        val transport = FakeTransport()
        val (repo, scope) = newRepo(transport, state = MutableStateFlow(ConnectionState.WaitingForNetwork))
        try {
            val file = tempFile(".pdf")
            try {
                repo.sendLarkAttachment("oc_1", LarkAttachmentUpload("c-off", LarkAttachmentKind.File, "doc.pdf", "application/pdf", file, 3L))
                fail("Expected LarkAttachmentOfflineException when offline")
            } catch (_: LarkAttachmentOfflineException) {
            }
            assertEquals(0, transport.calls.size)
        } finally {
            scope.cancel()
        }
    }
}
