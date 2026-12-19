package persona.core.hub

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withContext
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.mockwebserver.Dispatcher
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.RecordedRequest
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.ExtensionUiContext
import persona.core.contracts.api.ExtensionUploadInput
import persona.core.contracts.api.ExtensionUploadProgress
import persona.core.contracts.api.ManagerPins
import persona.core.contracts.api.pinned
import java.io.ByteArrayInputStream
import java.io.ByteArrayOutputStream
import java.io.InputStream
import java.util.concurrent.CopyOnWriteArrayList

class HttpExtensionUploadsTest {
    private val device = ExtensionUiContext(
        tz = "Asia/Shanghai",
        locale = "en-US",
        platform = "android",
        uiVersion = HttpExtensionManagement.UI_VERSION,
    )

    private fun <T> withHub(
        legacy: Boolean = false,
        block: suspend CoroutineScope.(MockWebServer, HttpExtensionManagement) -> T,
    ): T = runBlocking {
        MockWebServer().use { server ->
            server.start()
            val http = OkHttpClient.Builder().retryOnConnectionFailure(false).build()
            val api = HttpExtensionManagement(
                request = { path, method, body, _, _ ->
                    val url = server.url(path).withRequestManager()
                    http.newCall(Request.Builder().url(url).method(method, body).build()).awaitResponse()
                },
                device = { device },
                legacy = legacy,
            )
            block(server, api)
        }
    }

    @Test fun streamsFilesInManagerChunksAndSubmitsActionWithUploads() = withHub { server, api ->
        // 150 KiB file: chunk_bytes=1 clamps to 64 KiB, producing 3 chunks (64 KiB + 64 KiB + 22 KiB).
        val smallBytes = "hi".encodeToByteArray()
        val largeBytes = ByteArray(150 * 1024) { (it % 251).toByte() }
        val emptyBytes = ByteArray(0)
        val receivedChunks = mutableMapOf<String, ByteArrayOutputStream>()
        val requestLog = CopyOnWriteArrayList<String>()
        var nextId = 0

        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                val path = request.path.orEmpty()
                requestLog += "${request.method} $path"
                return when {
                    request.method == "POST" && path == "/api/v1/extensions/bookshelf/-/ui/shelf/uploads" -> {
                        val id = "up_${++nextId}"
                        receivedChunks[id] = ByteArrayOutputStream()
                        MockResponse().setBody("""{"id":"$id","name":"f","chunk_bytes":1,"expires_at":"2026-12-14T12:00:00Z"}""")
                    }
                    request.method == "PUT" && path.startsWith("/api/v1/extensions/bookshelf/-/uploads/") -> {
                        assertEquals("application/octet-stream", request.getHeader("Content-Type"))
                        val uploadId = path.substringAfter("/uploads/").substringBefore('?')
                        val bytes = request.body.readByteArray()
                        receivedChunks.getValue(uploadId).write(bytes)
                        MockResponse().setBody("""{"received":${receivedChunks.getValue(uploadId).size()}}""")
                    }
                    request.method == "POST" && path == "/api/v1/extensions/bookshelf/-/ui/shelf" -> {
                        val json = Json.parseToJsonElement(request.body.readUtf8()).jsonObject
                        assertEquals("import", json["action"]?.jsonPrimitive?.content)
                        assertEquals(
                            listOf("up_1", "up_2", "up_3"),
                            json["uploads"]?.jsonArray?.map { it.jsonPrimitive.content },
                        )
                        MockResponse().setBody("""{"toast":"Imported 3 files"}""")
                    }
                    else -> MockResponse().setResponseCode(404)
                }
            }
        }

        val progressEvents = mutableListOf<ExtensionUploadProgress>()
        val ids = api.uploadUiFiles(
            extension = "bookshelf",
            ui = "shelf",
            files = listOf(
                ExtensionUploadInput("a.txt", smallBytes.size.toLong()) { ByteArrayInputStream(smallBytes) },
                ExtensionUploadInput("empty.txt", 0L) { ByteArrayInputStream(emptyBytes) },
                ExtensionUploadInput("big.epub", largeBytes.size.toLong()) { ByteArrayInputStream(largeBytes) },
            ),
            onProgress = { progressEvents += it },
        )

        assertEquals(listOf("up_1", "up_2", "up_3"), ids)
        assertEquals(
            listOf(
                "POST /api/v1/extensions/bookshelf/-/ui/shelf/uploads",
                "PUT /api/v1/extensions/bookshelf/-/uploads/up_1?offset=0",
                "POST /api/v1/extensions/bookshelf/-/ui/shelf/uploads",
                "POST /api/v1/extensions/bookshelf/-/ui/shelf/uploads",
                "PUT /api/v1/extensions/bookshelf/-/uploads/up_3?offset=0",
                "PUT /api/v1/extensions/bookshelf/-/uploads/up_3?offset=65536",
                "PUT /api/v1/extensions/bookshelf/-/uploads/up_3?offset=131072",
            ),
            requestLog.toList(),
        )
        assertArrayEquals(smallBytes, receivedChunks.getValue("up_1").toByteArray())
        assertEquals(0, receivedChunks.getValue("up_2").size())
        assertArrayEquals(largeBytes, receivedChunks.getValue("up_3").toByteArray())
        assertTrue(progressEvents.isNotEmpty())
        assertEquals(smallBytes.size.toLong() + largeBytes.size.toLong(), progressEvents.last().sentBytes)
        assertEquals(100, progressEvents.last().percent)

        val result = api.uiAction("bookshelf", "shelf", "import", uploads = ids)
        assertEquals("Imported 3 files", result.toast)
    }

    @Test fun omitsUploadsFieldWhenEmptyAndUsesCanonicalPathEvenOnLegacyFlag() = withHub(legacy = true) { server, api ->
        server.enqueue(MockResponse().setBody("""{"id":"up_1","chunk_bytes":131072}"""))
        server.enqueue(MockResponse().setBody("""{"received":4}"""))
        val ids = api.uploadUiFiles(
            "bookshelf",
            "shelf",
            listOf(ExtensionUploadInput("a.txt", 4L) { ByteArrayInputStream("test".encodeToByteArray()) }),
        )
        assertEquals(listOf("up_1"), ids)
        assertEquals("/api/v1/extensions/bookshelf/-/ui/shelf/uploads", server.takeRequest().path)
        assertEquals("/api/v1/extensions/bookshelf/-/uploads/up_1?offset=0", server.takeRequest().path)

        server.enqueue(MockResponse().setBody("""{"toast":"ok"}"""))
        api.uiAction("bookshelf", "shelf", "refresh", uploads = emptyList())
        val reqBody = Json.parseToJsonElement(server.takeRequest().body.readUtf8()).jsonObject
        assertNull(reqBody["uploads"])
    }

    @Test fun propagatesPinnedManagerAcrossUploadAndActionRequests() = withHub { server, api ->
        val pinned = api.pinned(ManagerPins.of(listOf(listOf("extensions", "bookshelf")), "m-2"))
        val paths = CopyOnWriteArrayList<String>()
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                paths += "${request.method} ${request.path}"
                return when {
                    request.path?.contains("/ui/shelf/uploads") == true -> MockResponse().setBody("""{"id":"up_9","chunk_bytes":65536}""")
                    request.method == "PUT" -> MockResponse().setBody("""{"received":3}""")
                    else -> MockResponse().setBody("""{"toast":"done"}""")
                }
            }
        }
        val ids = pinned.uploadUiFiles(
            "bookshelf",
            "shelf",
            listOf(ExtensionUploadInput("note.txt", 3L) { ByteArrayInputStream("abc".encodeToByteArray()) }),
        )
        pinned.uiAction("bookshelf", "shelf", "import", uploads = ids)
        assertEquals(
            listOf(
                "POST /api/v1/extensions/bookshelf/-/ui/shelf/uploads?manager=m-2",
                "PUT /api/v1/extensions/bookshelf/-/uploads/up_9?offset=0&manager=m-2",
                "POST /api/v1/extensions/bookshelf/-/ui/shelf?manager=m-2",
            ),
            paths.toList(),
        )
    }

    @Test fun deletesStartedUploadsWhenAChunkFails() = withHub { server, api ->
        val deletes = CopyOnWriteArrayList<String>()
        var nextId = 0
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                val path = request.path.orEmpty()
                return when {
                    request.method == "POST" && path.endsWith("/uploads") ->
                        MockResponse().setBody("""{"id":"up_${++nextId}","chunk_bytes":65536}""")
                    request.method == "PUT" && path.contains("up_2?") ->
                        MockResponse().setResponseCode(500).setBody("""{"error":"disk full","code":"internal"}""")
                    request.method == "PUT" -> MockResponse().setBody("""{"received":2}""")
                    request.method == "DELETE" -> {
                        deletes += path
                        MockResponse().setResponseCode(204)
                    }
                    else -> MockResponse().setResponseCode(404)
                }
            }
        }
        val err = runCatching {
            api.uploadUiFiles(
                "bookshelf",
                "shelf",
                listOf(
                    ExtensionUploadInput("a.txt", 2L) { ByteArrayInputStream("hi".encodeToByteArray()) },
                    ExtensionUploadInput("b.txt", 2L) { ByteArrayInputStream("no".encodeToByteArray()) },
                ),
            )
        }.exceptionOrNull()
        assertTrue(err is HubFailure)
        assertEquals("disk full", err?.message)
        assertEquals(
            listOf(
                "/api/v1/extensions/bookshelf/-/uploads/up_1",
                "/api/v1/extensions/bookshelf/-/uploads/up_2",
            ),
            deletes.sorted(),
        )
    }

    @Test fun cancelsInFlightUploadAndDeletesCreatedServerUpload() = withHub { server, api ->
        val chunkStarted = CompletableDeferred<Unit>()
        val deleted = CompletableDeferred<String>()
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                val path = request.path.orEmpty()
                val rawPath = path.substringBefore('?')
                return when {
                    request.method == "POST" && rawPath.endsWith("/uploads") ->
                        MockResponse().setBody("""{"id":"up_cancel","chunk_bytes":65536}""")
                    request.method == "DELETE" -> {
                        deleted.complete(path)
                        MockResponse().setResponseCode(204)
                    }
                    else -> MockResponse().setBody("""{"received":0}""")
                }
            }
        }
        // Custom blocking stream that signals once the first read begins and pauses until interrupted.
        val slowStream = object : InputStream() {
            private var emitted = 0
            override fun read(): Int = 0x41
            override fun read(b: ByteArray, off: Int, len: Int): Int {
                if (emitted == 0) {
                    emitted = len
                    chunkStarted.complete(Unit)
                    return len
                }
                Thread.sleep(5_000)
                return len
            }
        }
        val job = launch {
            withContext(checkNotNull(ManagerPins.of(listOf(listOf("extensions", "bookshelf")), "m-5"))) {
                api.uploadUiFiles(
                    "bookshelf",
                    "shelf",
                    listOf(ExtensionUploadInput("huge.epub", 200_000L) { slowStream }),
                )
            }
        }
        chunkStarted.await()
        job.cancel(CancellationException("user cancelled"))
        job.join()
        assertEquals("/api/v1/extensions/bookshelf/-/uploads/up_cancel?manager=m-5", deleted.await())
    }

    @Test fun rejectsUnsafeIdsBeforeSendingRequests() = withHub { server, api ->
        assertTrue(
            runCatching {
                api.uploadUiFiles("../bad", "shelf", listOf(ExtensionUploadInput("a.txt", 1L) { ByteArrayInputStream(byteArrayOf(1)) }))
            }.exceptionOrNull() is IllegalArgumentException,
        )
        assertTrue(
            runCatching {
                api.uploadUiFiles("bookshelf", "../bad", listOf(ExtensionUploadInput("a.txt", 1L) { ByteArrayInputStream(byteArrayOf(1)) }))
            }.exceptionOrNull() is IllegalArgumentException,
        )
        assertEquals(0, server.requestCount)

        server.enqueue(MockResponse().setBody("""{"id":"../escape","chunk_bytes":65536}"""))
        val badId = runCatching {
            api.uploadUiFiles("bookshelf", "shelf", listOf(ExtensionUploadInput("a.txt", 1L) { ByteArrayInputStream(byteArrayOf(1)) }))
        }.exceptionOrNull()
        assertTrue(badId is HubFailure && badId.kind == HubError.Protocol)
    }
}
