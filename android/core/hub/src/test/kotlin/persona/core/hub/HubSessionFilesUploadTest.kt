package persona.core.hub

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.mockwebserver.Dispatcher
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.RecordedRequest
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.SessionFileExistsException
import persona.core.contracts.api.SessionMoveConflictPolicy
import persona.core.contracts.api.UPLOAD_DIR_FEATURE
import java.io.ByteArrayInputStream
import java.io.InputStream
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicLong

class HubSessionFilesUploadTest {
    private fun streamingHubFiles(
        server: MockWebServer,
        features: () -> Set<String> = { setOf(UPLOAD_DIR_FEATURE) },
        client: OkHttpClient = OkHttpClient(),
    ): HubSessionFiles = HubSessionFiles(
        request = { path ->
            client.newCall(Request.Builder().url(server.url(path)).get().build()).awaitResponse()
        },
        features = features,
        uploadPost = { path, body ->
            client.newCall(Request.Builder().url(server.url(path)).post(body).build()).awaitResponse()
        },
    )

    @Test fun uploadDirCapabilityGateTracksHelloFeature() {
        var announced = emptySet<String>()
        val api = HubSessionFiles(
            request = { error("unused") },
            features = { announced },
        )
        assertFalse(api.uploadsFiles("mac"))
        announced = setOf("file_edit", "file_mkdir")
        assertFalse(api.uploadsFiles("mac"))
        announced = setOf("file_edit", UPLOAD_DIR_FEATURE)
        assertTrue(api.uploadsFiles("mac"))
    }

    @Test fun streamingUploadSendsExpectedQueryHeadersBodyAndProgress() = runBlocking {
        val payload = ByteArray(192 * 1024) { idx -> (idx % 251).toByte() }
        MockWebServer().use { server ->
            server.enqueue(
                MockResponse()
                    .setResponseCode(200)
                    .setHeader("Content-Type", "application/json")
                    .setBody("""{"path":"/Users/me/proj/report final.bin","name":"report final.bin","size":${payload.size}}"""),
            )
            server.start()
            val api = streamingHubFiles(server)
            val progressMarks = mutableListOf<Pair<Long, Long>>()

            val uploaded = api.upload(
                machineId = "mac/1",
                cwd = "/Users/me/proj",
                directory = "/Users/me/proj/docs",
                name = "report final.bin",
                contentLength = payload.size.toLong(),
                openInput = { ByteArrayInputStream(payload) },
                conflict = null,
                onProgress = { sent, total -> progressMarks += sent to total },
            )

            assertEquals("/Users/me/proj/report final.bin", uploaded.path)
            assertEquals("report final.bin", uploaded.name)
            assertEquals(payload.size.toLong(), uploaded.size)

            val recorded = server.takeRequest(5, TimeUnit.SECONDS)
            assertNotNull(recorded)
            assertEquals("POST", recorded!!.method)
            val url = recorded.requestUrl!!
            assertEquals("/api/v1/machines/mac%2F1/files", url.encodedPath)
            assertEquals("report final.bin", url.queryParameter("name"))
            assertEquals("dir", url.queryParameter("dest"))
            assertEquals("/Users/me/proj/docs", url.queryParameter("dir"))
            assertEquals("/Users/me/proj", url.queryParameter("cwd"))
            assertNull(url.queryParameter("conflict"))
            assertEquals(payload.size.toString(), recorded.getHeader("Content-Length"))
            assertTrue(recorded.getHeader("Content-Type").orEmpty().startsWith("application/octet-stream"))
            assertArrayEquals(payload, recorded.body.readByteArray())

            // Multiple chunk callbacks (64 KiB each) ending at exact total
            assertTrue("expected multiple progress updates, got $progressMarks", progressMarks.size >= 4)
            assertEquals(0L to payload.size.toLong(), progressMarks.first())
            assertEquals(payload.size.toLong() to payload.size.toLong(), progressMarks.last())
        }
    }

    @Test fun conflict409ExistsMapsToSessionFileExistsAndRetriesWithReplaceAndKeep() = runBlocking {
        val data = "hello upload".toByteArray()
        MockWebServer().use { server ->
            server.enqueue(
                MockResponse()
                    .setResponseCode(409)
                    .setHeader("Content-Type", "application/json")
                    .setBody("""{"error":"already exists","code":"exists","name":"notes.txt"}"""),
            )
            server.enqueue(
                MockResponse()
                    .setResponseCode(200)
                    .setHeader("Content-Type", "application/json")
                    .setBody("""{"path":"/Users/me/proj/notes.txt","name":"notes.txt","size":${data.size}}"""),
            )
            server.enqueue(
                MockResponse()
                    .setResponseCode(200)
                    .setHeader("Content-Type", "application/json")
                    .setBody("""{"path":"/Users/me/proj/notes 2.txt","name":"notes 2.txt","size":${data.size}}"""),
            )
            server.start()
            val api = streamingHubFiles(server)

            val firstFailure = runCatching {
                api.upload(
                    machineId = "mac",
                    cwd = "/Users/me/proj",
                    directory = "/Users/me/proj",
                    name = "notes.txt",
                    contentLength = data.size.toLong(),
                    openInput = { ByteArrayInputStream(data) },
                )
            }.exceptionOrNull()
            assertTrue("expected SessionFileExistsException, got $firstFailure", firstFailure is SessionFileExistsException)
            assertEquals("notes.txt", (firstFailure as SessionFileExistsException).name)

            val replaced = api.upload(
                machineId = "mac",
                cwd = "/Users/me/proj",
                directory = "/Users/me/proj",
                name = "notes.txt",
                contentLength = data.size.toLong(),
                openInput = { ByteArrayInputStream(data) },
                conflict = SessionMoveConflictPolicy.Replace,
            )
            assertEquals("notes.txt", replaced.name)

            val kept = api.upload(
                machineId = "mac",
                cwd = "/Users/me/proj",
                directory = "/Users/me/proj",
                name = "notes.txt",
                contentLength = data.size.toLong(),
                openInput = { ByteArrayInputStream(data) },
                conflict = SessionMoveConflictPolicy.KeepBoth,
            )
            assertEquals("notes 2.txt", kept.name)

            val req1 = server.takeRequest(5, TimeUnit.SECONDS)!!
            val req2 = server.takeRequest(5, TimeUnit.SECONDS)!!
            val req3 = server.takeRequest(5, TimeUnit.SECONDS)!!
            assertNull(req1.requestUrl!!.queryParameter("conflict"))
            assertEquals("replace", req2.requestUrl!!.queryParameter("conflict"))
            assertEquals("keep", req3.requestUrl!!.queryParameter("conflict"))
        }
    }

    @Test fun structuredErrorCodesMapReadOnlyTooLargeNodeOutdatedAnd404() = runBlocking {
        val data = "x".toByteArray()
        MockWebServer().use { server ->
            server.enqueue(MockResponse().setResponseCode(409).setBody("""{"error":"read only","code":"read_only"}"""))
            server.enqueue(MockResponse().setResponseCode(413).setBody("""{"error":"file over 2048 MB","code":"too_large"}"""))
            server.enqueue(MockResponse().setResponseCode(409).setBody("""{"error":"node too old","code":"node_outdated"}"""))
            server.enqueue(MockResponse().setResponseCode(404).setBody("""{"error":"not found"}"""))
            server.start()
            val api = streamingHubFiles(server)

            suspend fun callFailure(): HubFailure = runCatching {
                api.upload("mac", "/w", "/etc", "a.txt", data.size.toLong(), { ByteArrayInputStream(data) })
            }.exceptionOrNull() as HubFailure

            val readOnly = callFailure()
            assertEquals(409, readOnly.status)
            assertEquals("read_only", readOnly.code)

            val tooLarge = callFailure()
            assertEquals(413, tooLarge.status)
            assertEquals("too_large", tooLarge.code)

            val outdated = callFailure()
            assertEquals(409, outdated.status)
            assertEquals("node_outdated", outdated.code)

            val notFound = callFailure()
            assertEquals(404, notFound.status)
            assertNull(notFound.code)
        }
    }

    @Test fun coroutineCancellationAbortsStreamingUploadAndClosesInput() = runBlocking {
        val firstChunkWritten = CountDownLatch(1)
        val inputClosed = AtomicBoolean(false)
        val streamedBytes = AtomicLong(0L)
        val releaseBlock = CountDownLatch(1)
        val totalSize = 512L * 1024L

        MockWebServer().use { server ->
            server.dispatcher = object : Dispatcher() {
                override fun dispatch(request: RecordedRequest): MockResponse =
                    MockResponse().setResponseCode(200).setBody("""{"path":"/w/big.bin","name":"big.bin","size":$totalSize}""")
            }
            server.start()
            val api = streamingHubFiles(server)
            val caught = CompletableDeferred<Throwable?>()

            val job = launch(Dispatchers.IO) {
                try {
                    api.upload(
                        machineId = "mac",
                        cwd = "/w",
                        directory = "/w",
                        name = "big.bin",
                        contentLength = totalSize,
                        openInput = {
                            object : InputStream() {
                                private var sent = 0L
                                override fun read(): Int = throw UnsupportedOperationException()
                                override fun read(b: ByteArray, off: Int, len: Int): Int {
                                    if (sent == 0L) {
                                        val chunk = minOf(len, 64 * 1024)
                                        sent += chunk
                                        return chunk
                                    }
                                    firstChunkWritten.countDown()
                                    releaseBlock.await(10, TimeUnit.SECONDS)
                                    return -1
                                }

                                override fun close() {
                                    inputClosed.set(true)
                                    releaseBlock.countDown()
                                }
                            }
                        },
                        onProgress = { sent, _ -> streamedBytes.set(sent) },
                    )
                    caught.complete(null)
                } catch (t: Throwable) {
                    caught.complete(t)
                    if (t is CancellationException) throw t
                }
            }

            assertTrue("upload should begin streaming", firstChunkWritten.await(5, TimeUnit.SECONDS))
            job.cancelAndJoin()
            val error = withTimeout(5_000) { caught.await() }
            assertTrue("expected CancellationException, got $error", error is CancellationException)
            assertTrue("input stream must be closed on cancel", inputClosed.get())
            assertTrue("upload should abort before sending full body", streamedBytes.get() < totalSize)
        }
    }
}
