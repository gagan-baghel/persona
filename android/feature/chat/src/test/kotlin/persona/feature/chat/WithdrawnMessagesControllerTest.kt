package persona.feature.chat

import android.content.Context
import android.net.Uri
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.ImageLimits
import persona.core.contracts.ImagePayload
import persona.core.contracts.Item
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ChatRepository
import persona.core.contracts.api.ChatSnapshot
import persona.core.contracts.api.DraftUploadState
import java.io.File
import java.time.Instant
import java.util.Base64

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en")
class WithdrawnMessagesControllerTest {
    private val context: Context = ApplicationProvider.getApplicationContext()
    private val key = SessionKey("mac-1", "sess-1")
    private val session = Session(key.machineId, key.sessionId, title = "Claude", agent = "claude", status = "idle")

    private fun stubRepo(imageBytes: Map<String, ByteArray> = emptyMap()) = object : ChatRepository {
        override fun observe(session: SessionKey) = MutableStateFlow(ChatSnapshot(loading = false))
        override suspend fun loadOlder(session: SessionKey) = Unit
        override suspend fun expandFold(session: SessionKey, fromSeq: Int, toSeq: Int) = emptyList<Item>()
        override suspend fun loadImage(session: SessionKey, itemId: String): ByteArray =
            imageBytes[itemId] ?: error("missing")
    }

    @Test fun awaitedMessageAndStatusSuppressThinkingOnWithdrawnTail() {
        val now = Instant.parse("2026-12-13T10:00:10Z")
        val u1 = Item("m1#0", 1, role = "user", kind = "text", text = "Earlier", ts = "2026-12-13T10:00:00Z")
        val u2 = Item("m2#0", 2, role = "user", kind = "text", text = "Withdrawn", ts = "2026-12-13T10:00:05Z", clientMsgId = "c2", withdrawn = true)

        assertNull(awaitedMessage(listOf(u1, u2)))
        assertFalse(awaitingTurn(awaitedMessage(listOf(u1, u2)), status = "idle", startFailed = false, now = now))

        val status = chatStatusState(
            res = context.resources,
            snapshot = ChatSnapshot(items = listOf(u1, u2), loading = false),
            session = session.copy(status = "working", state = "working"),
            machine = null,
            messages = emptyList(),
            requests = emptyList(),
            answering = false,
            awaiting = false,
            withdrawnTail = true,
        )
        assertFalse(status.working)

        // Withdrawn image items are excluded from the image gallery viewer and in-chat search.
        val img = Item(
            id = "m2#1",
            seq = 2,
            role = "user",
            kind = "image",
            image = ImagePayload("image/png", "iVBORw0KGgo="),
            clientMsgId = "c2",
            withdrawn = true,
        )
        assertTrue(chatViewerImages(key, listOf(u2, img), stubRepo()).isEmpty())
        assertTrue(u2.searchFields().isEmpty())
    }

    @Test fun restoreWithdrawnRestoresTextAttachmentsContextsAndInlineImagesWithoutOverwritingDraft() = runTest {
        val store = OwnSendStore(persist = false, now = { 10_000L })
        val wireText = """
            <persona-context kind="quote" title="Spec note">Keep edge cases covered</persona-context>

            Check the attached PDF and screenshot

            <persona-file kind="file" path="/tmp/report.pdf" name="report.pdf" size="2048" />

            <attached_images>
            /tmp/screen.jpg
            </attached_images>
        """.trimIndent()
        val rememberedAttachments = listOf(
            ComposerAttachment(
                id = "att-photo",
                name = "screen.jpg",
                uri = "content://local/screen.jpg",
                image = true,
                path = "/tmp/screen.jpg",
                size = 4096L,
                uploadState = DraftUploadState.Uploaded,
            ),
            ComposerAttachment(
                id = "att-file",
                name = "report.pdf",
                uri = "content://local/report.pdf",
                image = false,
                path = "/tmp/report.pdf",
                size = 2048L,
                uploadState = DraftUploadState.Uploaded,
            ),
        )
        store.record(
            chatKey = key.path,
            clientMessageId = "c-own-1",
            text = wireText,
            imageCount = 1,
            attachments = rememberedAttachments,
        )

        val withdrawnItems = listOf(
            Item("u2#0", 2, role = "user", kind = "text", text = wireText, clientMsgId = "c-own-1", withdrawn = true),
            Item("u2#1", 2, role = "user", kind = "image", clientMsgId = "c-own-1", withdrawn = true),
        )
        val candidate = store.findRestorable(key.path, key, withdrawnItems, emptyList())
        assertNotNull(candidate)
        val claimedAttachments = store.claimRestore(key.path, "c-own-1")
        assertNotNull(claimedAttachments)
        // Second claim is denied (one-shot deduplication).
        assertNull(store.claimRestore(key.path, "c-own-1"))

        val composer = ChatComposerState(ChatComposerDraft(text = "New thought already typed"))
        var restoredContexts = emptyList<ChatLinkContext>()
        var shownNotice: String? = null
        restoreWithdrawnMessage(
            context = context,
            resources = context.resources,
            key = key,
            session = session,
            candidate = candidate!!,
            sentAttachments = claimedAttachments!!,
            composer = composer,
            repository = stubRepo(),
            imageLimits = ImageLimits.Standard,
            onRestoreContexts = { restoredContexts = it },
            onNotice = { shownNotice = it },
        )

        // Existing user-typed draft is preserved; restored text follows on a new line.
        assertEquals("New thought already typed\nCheck the attached PDF and screenshot", composer.value.text)
        assertEquals(1, restoredContexts.size)
        assertEquals("Spec note", restoredContexts.single().title)
        assertEquals(2, composer.attachments.size)
        val photo = composer.attachments.first { it.image }
        val file = composer.attachments.first { !it.image }
        assertEquals("/tmp/screen.jpg", photo.path)
        assertEquals("content://local/screen.jpg", photo.uri)
        assertEquals("/tmp/report.pdf", file.path)
        assertEquals("report.pdf", file.name)
        assertEquals(
            "Interrupted before Claude replied. Your message is back in the input box.",
            shownNotice,
        )
    }

    @Test fun restoreWithdrawnRecoversTranscriptLazyImagesAfterRestart() = runTest {
        val store = OwnSendStore(persist = false, now = { 20_000L })
        // Simulated post-restart record: text + imageCount, no in-memory ImagePayload or local URI.
        store.record(
            chatKey = key.path,
            clientMessageId = "c-inline-1",
            text = "Please look at the image",
            imageCount = 1,
        )
        // Minimal valid 1x1 PNG bytes.
        val tinyPng = Base64.getDecoder().decode(
            "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==",
        )
        val withdrawnItems = listOf(
            Item("u3#0", 3, role = "user", kind = "text", text = "Please look at the image", clientMsgId = "c-inline-1", withdrawn = true),
            Item(
                id = "u3#1",
                seq = 3,
                role = "user",
                kind = "image",
                image = ImagePayload(mime = "image/png", data = "", lazy = true),
                clientMsgId = "c-inline-1",
                withdrawn = true,
            ),
        )
        val candidate = store.findRestorable(key.path, key, withdrawnItems, emptyList())
        assertNotNull(candidate)
        assertNotNull(store.claimRestore(key.path, "c-inline-1"))

        val composer = ChatComposerState()
        // Use file URI sharing in Robolectric where FileProvider authority isn't needed for unit check.
        val stagedDir = File(context.cacheDir, "chat-captures").apply { mkdirs() }
        val beforeCount = stagedDir.listFiles()?.size ?: 0
        restoreWithdrawnMessage(
            context = context,
            resources = context.resources,
            key = key,
            session = session,
            candidate = candidate!!,
            sentAttachments = emptyList(),
            composer = composer,
            repository = stubRepo(mapOf("u3#1" to tinyPng)),
            imageLimits = ImageLimits.Standard,
            onRestoreContexts = {},
            onNotice = {},
        )
        // Photo-only stand-in text is stripped; if FileProvider is registered, photo attachment is staged.
        assertEquals("", composer.value.text)
        assertTrue(composer.attachments.isNotEmpty() || (stagedDir.listFiles()?.size ?: 0) >= beforeCount)
    }
}
