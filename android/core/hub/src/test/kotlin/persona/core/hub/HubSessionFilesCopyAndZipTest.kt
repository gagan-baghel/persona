package persona.core.hub

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test
import persona.core.contracts.api.FILE_COPY_FEATURE
import persona.core.contracts.api.FILE_ZIP_FEATURE
import persona.core.contracts.api.SessionFileExistsException
import persona.core.contracts.api.SessionMoveConflictPolicy
import java.io.ByteArrayOutputStream
import java.util.concurrent.TimeUnit

class HubSessionFilesCopyAndZipTest {
    private val jsonMediaType = "application/json".toMediaType()

    private fun withServer(
        features: () -> Set<String> = { setOf(FILE_COPY_FEATURE, FILE_ZIP_FEATURE) },
        block: suspend (MockWebServer, HubSessionFiles) -> Unit,
    ) = runBlocking {
        val server = MockWebServer()
        val http = OkHttpClient()
        server.start()
        try {
            val api = HubSessionFiles(
                request = { path ->
                    val request = Request.Builder().url(server.url(path.removePrefix("/"))).get().build()
                    val response = http.newCall(request).awaitResponse()
                    if (!response.isSuccessful) response.use { throw HubFailure.from(it) }
                    response
                },
                stream = { path ->
                    val request = Request.Builder().url(server.url(path.removePrefix("/"))).get().build()
                    val response = http.newCall(request).awaitResponse(buffered = false)
                    if (!response.isSuccessful) response.use { throw HubFailure.from(it) }
                    response
                },
                editPost = { path, body ->
                    val request = Request.Builder()
                        .url(server.url(path.removePrefix("/")))
                        .post(body.toRequestBody(jsonMediaType))
                        .build()
                    val response = http.newCall(request).awaitResponse()
                    if (!response.isSuccessful) response.use { throw HubFailure.from(it) }
                    response
                },
                features = features,
                longEditPost = { path, body ->
                    val request = Request.Builder()
                        .url(server.url(path.removePrefix("/")))
                        .post(body.toRequestBody(jsonMediaType))
                        .build()
                    val response = http.newCall(request).awaitResponse()
                    if (!response.isSuccessful) response.use { throw HubFailure.from(it) }
                    response
                },
            )
            block(server, api)
        } finally {
            server.shutdown()
            http.connectionPool.evictAll()
            http.dispatcher.executorService.shutdown()
        }
    }

    @Test fun capabilityFlagsTrackFileCopyAndFileZipFeatures() {
        var current = emptySet<String>()
        val api = HubSessionFiles({ error("unused") }, features = { current })
        assertFalse(api.copiesFiles("mac"))
        assertFalse(api.zipsFiles("mac"))

        current = setOf(FILE_COPY_FEATURE)
        assertTrue(api.copiesFiles("mac"))
        assertFalse(api.zipsFiles("mac"))

        current = setOf(FILE_ZIP_FEATURE)
        assertFalse(api.copiesFiles("mac"))
        assertTrue(api.zipsFiles("mac"))

        current = setOf(FILE_COPY_FEATURE, FILE_ZIP_FEATURE)
        assertTrue(api.copiesFiles("mac"))
        assertTrue(api.zipsFiles("mac"))
    }

    @Test fun copyPostsConflictPolicyOperationIdAndMaps409Exists() = withServer { server, api ->
        server.enqueue(
            MockResponse().setResponseCode(200).setBody(
                """{"copied":[{"from":"/Users/me/repo/a b.txt","to":"/Users/me/dest/a b.txt"}]}""",
            ),
        )
        val copied = api.copy(
            machineId = "mac/1",
            cwd = "/Users/me/repo",
            paths = listOf("/Users/me/repo/a b.txt"),
            directory = "/Users/me/dest",
            conflict = null,
            operationId = "op-copy-1",
        )
        assertEquals(1, copied.size)
        assertEquals("/Users/me/dest/a b.txt", copied.single().to)

        val firstReq = server.takeRequest()
        assertEquals("POST", firstReq.method)
        assertEquals("/api/v1/machines/mac%2F1/files/copy", firstReq.path)
        val firstBody = Json.parseToJsonElement(firstReq.body.readUtf8()).jsonObject
        assertEquals(listOf("/Users/me/repo/a b.txt"), firstBody["paths"]!!.jsonArray.map { it.jsonPrimitive.content })
        assertEquals("/Users/me/repo", firstBody["cwd"]?.jsonPrimitive?.content)
        assertEquals("/Users/me/dest", firstBody["dir"]?.jsonPrimitive?.content)
        assertEquals("op-copy-1", firstBody["operation_id"]?.jsonPrimitive?.content)
        assertNull(firstBody["conflict"])

        // 409 exists maps to SessionFileExistsException
        server.enqueue(
            MockResponse().setResponseCode(409).setBody("""{"error":"already exists","code":"exists","name":"a b.txt"}"""),
        )
        try {
            api.copy("mac/1", "/Users/me/repo", listOf("/Users/me/repo/a b.txt"), "/Users/me/dest")
            fail("Expected SessionFileExistsException")
        } catch (exists: SessionFileExistsException) {
            assertEquals("a b.txt", exists.name)
            assertTrue(exists.cause is HubFailure)
        }
        server.takeRequest()

        // KeepBoth and Replace send conflict="keep" / "replace"
        server.enqueue(
            MockResponse().setResponseCode(200).setBody(
                """{"copied":[{"from":"/Users/me/repo/a b.txt","to":"/Users/me/dest/a b 2.txt"}]}""",
            ),
        )
        val kept = api.copy(
            machineId = "mac/1",
            cwd = "/Users/me/repo",
            paths = listOf("/Users/me/repo/a b.txt"),
            directory = "/Users/me/dest",
            conflict = SessionMoveConflictPolicy.KeepBoth,
            operationId = "op-copy-2",
        )
        assertEquals("/Users/me/dest/a b 2.txt", kept.single().to)
        val keepBody = Json.parseToJsonElement(server.takeRequest().body.readUtf8()).jsonObject
        assertEquals("keep", keepBody["conflict"]?.jsonPrimitive?.content)
        assertEquals("op-copy-2", keepBody["operation_id"]?.jsonPrimitive?.content)

        server.enqueue(
            MockResponse().setResponseCode(200).setBody(
                """{"copied":[{"from":"/Users/me/repo/a b.txt","to":"/Users/me/dest/a b.txt"}]}""",
            ),
        )
        api.copy(
            machineId = "mac/1",
            cwd = "/Users/me/repo",
            paths = listOf("/Users/me/repo/a b.txt"),
            directory = "/Users/me/dest",
            conflict = SessionMoveConflictPolicy.Replace,
        )
        val replaceBody = Json.parseToJsonElement(server.takeRequest().body.readUtf8()).jsonObject
        assertEquals("replace", replaceBody["conflict"]?.jsonPrimitive?.content)
        assertNull(replaceBody["operation_id"])
    }

    @Test fun zipSupportsInFolderCompressAndTempDownloadAndErrors() = withServer { server, api ->
        // 1) Compress into current folder (dir present)
        server.enqueue(
            MockResponse().setResponseCode(200).setBody(
                """{"path":"/Users/me/repo/docs.zip","name":"docs.zip","size":2048,"files":5}""",
            ),
        )
        val compressed = api.zip(
            machineId = "mac/1",
            cwd = "/Users/me/repo",
            paths = listOf("/Users/me/repo/docs", "/Users/me/repo/notes.txt"),
            name = "docs.zip",
            directory = "/Users/me/repo",
            operationId = "op-zip-1",
        )
        assertEquals("/Users/me/repo/docs.zip", compressed.path)
        assertEquals("docs.zip", compressed.name)
        assertEquals(2048L, compressed.size)
        assertEquals(5, compressed.files)

        val compressReq = server.takeRequest()
        assertEquals("POST", compressReq.method)
        assertEquals("/api/v1/machines/mac%2F1/files/zip", compressReq.path)
        val compressBody = Json.parseToJsonElement(compressReq.body.readUtf8()).jsonObject
        assertEquals(
            listOf("/Users/me/repo/docs", "/Users/me/repo/notes.txt"),
            compressBody["paths"]!!.jsonArray.map { it.jsonPrimitive.content },
        )
        assertEquals("/Users/me/repo", compressBody["dir"]?.jsonPrimitive?.content)
        assertEquals("docs.zip", compressBody["name"]?.jsonPrimitive?.content)
        assertEquals("op-zip-1", compressBody["operation_id"]?.jsonPrimitive?.content)

        // 2) Multi-item / folder download zip (dir omitted -> temp archive -> download stream)
        server.enqueue(
            MockResponse().setResponseCode(200).setBody(
                """{"path":"/tmp/persona-zips/z-42/Selection.zip","name":"Selection.zip","size":4,"files":2}""",
            ),
        )
        server.enqueue(
            MockResponse()
                .setResponseCode(200)
                .setHeader("Content-Type", "application/zip")
                .setBody("PK\u0005\u0006"),
        )
        val tempZip = api.zip(
            machineId = "mac/1",
            cwd = "/Users/me/repo",
            paths = listOf("/Users/me/repo/dir with space"),
            name = "Selection.zip",
            directory = null,
            operationId = "op-zip-2",
        )
        assertEquals("/tmp/persona-zips/z-42/Selection.zip", tempZip.path)
        val downloadZipReq = server.takeRequest()
        val downloadZipBody = Json.parseToJsonElement(downloadZipReq.body.readUtf8()).jsonObject
        assertNull(downloadZipBody["dir"])
        assertEquals("Selection.zip", downloadZipBody["name"]?.jsonPrimitive?.content)

        val out = ByteArrayOutputStream()
        val written = api.download("mac/1", "/Users/me/repo", tempZip.path, out)
        assertEquals(4L, written)
        assertEquals("PK\u0005\u0006", out.toString(Charsets.ISO_8859_1.name()))
        val fetchReq = server.takeRequest()
        assertEquals("GET", fetchReq.method)
        assertTrue(fetchReq.path!!.startsWith("/api/v1/machines/mac%2F1/file/download?"))
        assertEquals("/tmp/persona-zips/z-42/Selection.zip", fetchReq.requestUrl!!.queryParameter("path"))

        // 3) Server too_large error surfaces HubFailure with code="too_large"
        server.enqueue(
            MockResponse().setResponseCode(409).setBody("""{"error":"more than 2 GB to zip","code":"too_large"}"""),
        )
        try {
            api.zip("mac/1", "/Users/me/repo", listOf("/Users/me/repo/huge"))
            fail("Expected HubFailure")
        } catch (failure: HubFailure) {
            assertEquals(409, failure.status)
            assertEquals("too_large", failure.code)
        }
        server.takeRequest()
    }

    @Test fun fileOperationPollsEncodedEndpointAndHandles404() = withServer { server, api ->
        server.enqueue(
            MockResponse().setResponseCode(200).setBody(
                """{"id":"op/1 a","kind":"copy","state":"running","files_done":4,"files_total":12,"bytes_done":1024,"bytes_total":8192}""",
            ),
        )
        val status = api.fileOperation("mac/1", "op/1 a")
        assertEquals("op/1 a", status.id)
        assertEquals("copy", status.kind)
        assertTrue(status.running)
        assertEquals(4, status.filesDone)
        assertEquals(12, status.filesTotal)
        assertEquals(1024L, status.bytesDone)
        assertEquals(8192L, status.bytesTotal)

        val req = server.takeRequest()
        assertEquals("GET", req.method)
        assertEquals("/api/v1/machines/mac%2F1/files/operations/op%2F1%20a", req.path)

        server.enqueue(
            MockResponse().setResponseCode(404).setBody("""{"error":"file operation not found","code":"not_found"}"""),
        )
        try {
            api.fileOperation("mac/1", "missing")
            fail("Expected HubFailure")
        } catch (failure: HubFailure) {
            assertEquals(404, failure.status)
            assertEquals("not_found", failure.code)
        }
        server.takeRequest()
    }

    @Test fun cancellingCoroutineCancelsInFlightZipHttpRequest() = withServer { server, api ->
        server.enqueue(
            MockResponse()
                .setResponseCode(200)
                .setHeadersDelay(5, TimeUnit.SECONDS)
                .setBody("""{"path":"/tmp/x.zip","name":"x.zip","size":10,"files":1}"""),
        )
        coroutineScope {
            val deferred = async(Dispatchers.IO) {
                api.zip("mac/1", "/Users/me/repo", listOf("/Users/me/repo/big"), name = "x.zip", operationId = "op-cancel")
            }
            val req = server.takeRequest(3, TimeUnit.SECONDS)
            assertEquals("/api/v1/machines/mac%2F1/files/zip", req?.path)
            delay(50)
            deferred.cancel()
            try {
                deferred.await()
                fail("Expected CancellationException")
            } catch (_: CancellationException) {
                // Expected: coroutine cancellation cancels the underlying OkHttp call.
            }
        }
    }

    @Test fun batchMovePostsMultiplePaths() = withServer { server, api ->
        server.enqueue(
            MockResponse().setResponseCode(200).setBody(
                """{"moved":[{"from":"/repo/a.txt","to":"/repo/sub/a.txt"},{"from":"/repo/b.txt","to":"/repo/sub/b.txt"}]}""",
            ),
        )
        val moved = api.move("mac/1", "/repo", listOf("/repo/a.txt", "/repo/b.txt"), "/repo/sub")
        assertEquals(2, moved.size)
        val req = server.takeRequest()
        assertEquals("/api/v1/machines/mac%2F1/files/move", req.path)
        val body = Json.parseToJsonElement(req.body.readUtf8()).jsonObject
        assertEquals(listOf("/repo/a.txt", "/repo/b.txt"), body["paths"]!!.jsonArray.map { it.jsonPrimitive.content })
        assertEquals("/repo/sub", body["dir"]?.jsonPrimitive?.content)
    }
}
