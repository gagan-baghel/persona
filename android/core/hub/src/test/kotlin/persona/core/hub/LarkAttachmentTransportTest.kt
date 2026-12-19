package persona.core.hub

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withContext
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.boolean
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import okhttp3.mockwebserver.MockResponse
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.fail
import org.junit.Test
import persona.core.contracts.api.AssistantManagerChoice
import persona.core.contracts.api.LarkAttachmentKind
import persona.core.contracts.api.LarkAttachmentLimits
import persona.core.contracts.api.LarkAttachmentReceiptMissing
import persona.core.contracts.api.LarkAttachmentRoute
import persona.core.contracts.api.LarkAttachmentUpload
import persona.core.contracts.api.RequestManager
import java.io.File
import java.nio.file.Files
import java.util.Base64
import persona.core.hub.ProtocolCompatibilityMockServer as MockWebServer

/** #576 G121: HTTP contract tests for `/api/v1/lark/conversations/{feed}/images` and `/files`. */
class LarkAttachmentTransportTest {
    private fun transportFor(
        server: MockWebServer,
        hubId: String = "hub-test",
        isCurrent: () -> Boolean = { true },
    ): HttpInboxAssistantTransport {
        val hubHttp = HubHttpClient(
            fingerprint = null,
            version = "test",
            localAddressPolicy = LocalAddressPolicy { true },
            hubId = hubId,
        )
        return HttpInboxAssistantTransport(
            scope = "scope",
            baseUrl = server.url("/").toString(),
            token = "test-token",
            client = hubHttp.client,
            isCurrent = isCurrent,
        )
    }

    private fun tempFile(name: String, bytes: ByteArray): File {
        val dir = Files.createTempDirectory("lark-attach-test-").toFile()
        return File(dir, name).apply {
            writeBytes(bytes)
            deleteOnExit()
            dir.deleteOnExit()
        }
    }

    @Test fun imageUploadEncodesBase64JsonQuoteAndThreadFields() = runBlocking {
        val raw = byteArrayOf(0xFF.toByte(), 0xD8.toByte(), 0x01, 0x02, 0x03)
        val file = tempFile("photo.jpg", raw)
        MockWebServer().use { server ->
            val transport = transportFor(server)
            repeat(3) { server.enqueue(MockResponse().setBody("""{"ok":true,"message_id":"om_img_$it"}""")) }

            // 1. Plain chat image (no reply_to / thread)
            transport.sendLarkImage(
                "feed/with#sep",
                LarkAttachmentUpload("cid-1", LarkAttachmentKind.Image, "photo.jpg", "image/jpeg", file, raw.size.toLong()),
            )
            val plainReq = server.takeRequest()
            assertEquals("POST", plainReq.method)
            assertEquals("/api/v1/lark/conversations/feed%2Fwith%23sep/images", plainReq.requestUrl?.encodedPath)
            assertEquals("Bearer test-token", plainReq.getHeader("Authorization"))
            val plainJson = Json.parseToJsonElement(plainReq.body.readUtf8()).jsonObject
            assertEquals("cid-1", plainJson["client_id"]?.jsonPrimitive?.content)
            assertEquals("photo.jpg", plainJson["name"]?.jsonPrimitive?.content)
            assertEquals("image/jpeg", plainJson["mime"]?.jsonPrimitive?.content)
            assertArrayEquals(raw, Base64.getDecoder().decode(plainJson["data"]?.jsonPrimitive?.content))
            assertFalse("reply_to" in plainJson)
            assertFalse("thread" in plainJson)

            // 2. Quoted image (reply_to only, no thread)
            transport.sendLarkImage(
                "oc_1",
                LarkAttachmentUpload(
                    "cid-2", LarkAttachmentKind.Image, "photo.jpg", "image/jpeg", file, raw.size.toLong(),
                    route = LarkAttachmentRoute(replyTo = "om_quote", thread = false),
                ),
            )
            val quoteJson = Json.parseToJsonElement(server.takeRequest().body.readUtf8()).jsonObject
            assertEquals("om_quote", quoteJson["reply_to"]?.jsonPrimitive?.content)
            assertFalse("thread" in quoteJson)

            // 3. Thread image (reply_to + thread: true)
            transport.sendLarkImage(
                "oc_1",
                LarkAttachmentUpload(
                    "cid-3", LarkAttachmentKind.Image, "photo.jpg", "image/jpeg", file, raw.size.toLong(),
                    route = LarkAttachmentRoute(replyTo = "om_root", thread = true, threadRoot = "om_root"),
                ),
            )
            val threadJson = Json.parseToJsonElement(server.takeRequest().body.readUtf8()).jsonObject
            assertEquals("om_root", threadJson["reply_to"]?.jsonPrimitive?.content)
            assertEquals(true, threadJson["thread"]?.jsonPrimitive?.boolean)
        }
    }

    @Test fun fileUploadStreamsRawOctetBytesWithQueryMetadataAndThreadRoot() = runBlocking {
        val raw = "report-payload-bytes".toByteArray()
        val file = tempFile("quarterly report.pdf", raw)
        MockWebServer().use { server ->
            val transport = transportFor(server)
            repeat(2) { server.enqueue(MockResponse().setBody("""{"ok":true,"message_id":"om_file_$it"}""")) }

            // 1. Thread reply file carries reply_to and thread_root
            transport.sendLarkFile(
                "feed/with#sep",
                LarkAttachmentUpload(
                    "cid-f1", LarkAttachmentKind.File, "quarterly report.pdf", "application/pdf", file, raw.size.toLong(),
                    route = LarkAttachmentRoute(replyTo = "om_2", thread = true, threadRoot = "om_root"),
                ),
            )
            val threadReq = server.takeRequest()
            assertEquals("POST", threadReq.method)
            assertEquals("/api/v1/lark/conversations/feed%2Fwith%23sep/files", threadReq.requestUrl?.encodedPath)
            assertEquals("application/octet-stream", threadReq.getHeader("Content-Type"))
            assertEquals(raw.size.toString(), threadReq.getHeader("Content-Length"))
            assertEquals("cid-f1", threadReq.requestUrl?.queryParameter("client_id"))
            assertEquals("quarterly report.pdf", threadReq.requestUrl?.queryParameter("name"))
            assertEquals("application/pdf", threadReq.requestUrl?.queryParameter("mime"))
            assertEquals("om_2", threadReq.requestUrl?.queryParameter("reply_to"))
            assertEquals("om_root", threadReq.requestUrl?.queryParameter("thread_root"))
            assertArrayEquals(raw, threadReq.body.readByteArray())

            // 2. Quoted file carries reply_to and omits thread_root
            transport.sendLarkFile(
                "oc_1",
                LarkAttachmentUpload(
                    "cid-f2", LarkAttachmentKind.File, "quarterly report.pdf", "application/pdf", file, raw.size.toLong(),
                    route = LarkAttachmentRoute(replyTo = "om_quote", thread = false),
                ),
            )
            val quoteReq = server.takeRequest()
            assertEquals("om_quote", quoteReq.requestUrl?.queryParameter("reply_to"))
            assertNull(quoteReq.requestUrl?.queryParameter("thread_root"))
        }
    }

    @Test fun isolatesManagersViaExplicitXPersonaManagerHeaderWithoutQueryLeak() = runBlocking {
        val file = tempFile("note.txt", "hello".toByteArray())
        val img = tempFile("pic.jpg", byteArrayOf(1, 2, 3))
        try {
            AssistantManagerChoice.choose("hub-test", "mgr-ambient", "assistant")
            MockWebServer().use { server ->
                val transport = transportFor(server, hubId = "hub-test")
                repeat(4) { server.enqueue(MockResponse().setBody("""{"ok":true,"message_id":"om_$it"}""")) }

                withContext(RequestManager("mgr-outer")) {
                    // Default manager (null) -> NO X-Persona-Manager, NO ?manager=
                    transport.sendLarkImage(
                        "oc_1",
                        LarkAttachmentUpload("c1", LarkAttachmentKind.Image, "pic.jpg", "image/jpeg", img, 3L),
                        manager = null,
                    )
                    val defaultImg = server.takeRequest()
                    assertNull(defaultImg.getHeader(ManagerHeader))
                    assertNull(defaultImg.requestUrl?.queryParameter(ManagerQuery))

                    // Explicit default ("assistant") -> NO X-Persona-Manager, NO ?manager=
                    transport.sendLarkFile(
                        "oc_1",
                        LarkAttachmentUpload("c2", LarkAttachmentKind.File, "note.txt", "text/plain", file, 5L),
                        manager = "assistant",
                    )
                    val defaultFile = server.takeRequest()
                    assertNull(defaultFile.getHeader(ManagerHeader))
                    assertNull(defaultFile.requestUrl?.queryParameter(ManagerQuery))

                    // Explicit secondary manager -> X-Persona-Manager: mgr-work, NO ?manager=
                    transport.sendLarkImage(
                        "oc_1",
                        LarkAttachmentUpload("c3", LarkAttachmentKind.Image, "pic.jpg", "image/jpeg", img, 3L),
                        manager = "mgr-work",
                    )
                    val workImg = server.takeRequest()
                    assertEquals("mgr-work", workImg.getHeader(ManagerHeader))
                    assertNull(workImg.requestUrl?.queryParameter(ManagerQuery))

                    transport.sendLarkFile(
                        "oc_1",
                        LarkAttachmentUpload("c4", LarkAttachmentKind.File, "note.txt", "text/plain", file, 5L),
                        manager = "mgr-work",
                    )
                    val workFile = server.takeRequest()
                    assertEquals("mgr-work", workFile.getHeader(ManagerHeader))
                    assertNull(workFile.requestUrl?.queryParameter(ManagerQuery))
                }
            }
        } finally {
            AssistantManagerChoice.reset()
        }
    }

    @Test fun enforcesSizeBoundsOlderHubErrorsAndReceiptParsing() = runBlocking {
        val empty = tempFile("empty.bin", ByteArray(0))
        val valid = tempFile("ok.jpg", byteArrayOf(1, 2, 3))
        val oversizedImage = tempFile("huge.jpg", ByteArray(LarkAttachmentLimits.MAX_IMAGE_BYTES + 1))

        MockWebServer().use { server ->
            val transport = transportFor(server)

            // 0-byte file rejected client-side
            try {
                transport.sendLarkFile("oc_1", LarkAttachmentUpload("c0", LarkAttachmentKind.File, "empty.bin", "application/octet-stream", empty, 0L))
                fail("Expected IllegalArgumentException for empty file")
            } catch (_: IllegalArgumentException) {
            }

            // Image > 7.5 MiB rejected client-side
            try {
                transport.sendLarkImage(
                    "oc_1",
                    LarkAttachmentUpload("c1", LarkAttachmentKind.Image, "huge.jpg", "image/jpeg", oversizedImage, oversizedImage.length()),
                )
                fail("Expected IllegalArgumentException for oversized image")
            } catch (_: IllegalArgumentException) {
            }

            // Older hub 404 / 405 / 501 preserve HTTP status in HubFailure
            for (status in listOf(404, 405, 501)) {
                server.enqueue(MockResponse().setResponseCode(status).setBody("""{"error":"not supported"}"""))
                try {
                    transport.sendLarkImage("oc_1", LarkAttachmentUpload("c-$status", LarkAttachmentKind.Image, "ok.jpg", "image/jpeg", valid, 3L))
                    fail("Expected HubFailure $status")
                } catch (err: HubFailure) {
                    assertEquals(status, err.status)
                }
            }

            // 401 surfaces PairingExpired
            server.enqueue(MockResponse().setResponseCode(401).setBody("""{"code":"unauthorized"}"""))
            try {
                transport.sendLarkImage("oc_1", LarkAttachmentUpload("c-401", LarkAttachmentKind.Image, "ok.jpg", "image/jpeg", valid, 3L))
                fail("Expected PairingExpired")
            } catch (err: HubFailure) {
                assertEquals(HubError.PairingExpired, err.kind)
                assertEquals(401, err.status)
            }

            // Non-object receipt body throws LarkAttachmentReceiptMissing
            server.enqueue(MockResponse().setResponseCode(200).setBody("[]"))
            try {
                transport.sendLarkFile("oc_1", LarkAttachmentUpload("c-bad", LarkAttachmentKind.File, "ok.jpg", "application/octet-stream", valid, 3L))
                fail("Expected LarkAttachmentReceiptMissing")
            } catch (_: LarkAttachmentReceiptMissing) {
            }
        }

        // Stale pairing throws CancellationException before network
        MockWebServer().use { server ->
            val stale = transportFor(server, isCurrent = { false })
            try {
                stale.sendLarkImage("oc_1", LarkAttachmentUpload("c-stale", LarkAttachmentKind.Image, "ok.jpg", "image/jpeg", valid, 3L))
                fail("Expected CancellationException")
            } catch (_: CancellationException) {
            }
        }
    }
}
