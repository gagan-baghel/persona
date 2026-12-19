package persona.core.hub

import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.boolean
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
import persona.core.contracts.api.FILE_MKDIR_FEATURE
import persona.core.contracts.api.FILE_WRITE_FEATURE
import persona.core.contracts.api.SessionFileChangedException
import persona.core.contracts.api.SessionFileExistsException
import persona.core.contracts.api.SessionFileWriteOptions

class HubSessionFilesCreateAndWriteTest {
    private val jsonMediaType = "application/json".toMediaType()

    private fun withServer(
        features: () -> Set<String> = { setOf(FILE_MKDIR_FEATURE, FILE_WRITE_FEATURE) },
        block: suspend (MockWebServer, HubSessionFiles) -> Unit,
    ) = runBlocking {
        val server = MockWebServer()
        val http = OkHttpClient()
        server.start()
        try {
            val api = HubSessionFiles(
                request = { error("unexpected GET: $it") },
                editPost = { path, body ->
                    val request = Request.Builder()
                        .url(server.url(path.removePrefix("/")))
                        .post(body.toRequestBody(jsonMediaType))
                        .build()
                    val response = http.newCall(request).execute()
                    if (!response.isSuccessful) response.use { throw HubFailure.from(it) }
                    response
                },
                features = features,
            )
            block(server, api)
        } finally {
            server.shutdown()
            http.connectionPool.evictAll()
            http.dispatcher.executorService.shutdown()
        }
    }

    @Test fun capabilityFlagsTrackFileMkdirAndFileWriteFeatures() {
        var current = emptySet<String>()
        val api = HubSessionFiles({ error("unused") }, features = { current })
        assertFalse(api.createsFolders("mac"))
        assertFalse(api.writesTextFiles("mac"))

        current = setOf(FILE_MKDIR_FEATURE)
        assertTrue(api.createsFolders("mac"))
        assertFalse(api.writesTextFiles("mac"))

        current = setOf(FILE_WRITE_FEATURE)
        assertFalse(api.createsFolders("mac"))
        assertTrue(api.writesTextFiles("mac"))

        current = setOf(FILE_MKDIR_FEATURE, FILE_WRITE_FEATURE)
        assertTrue(api.createsFolders("mac"))
        assertTrue(api.writesTextFiles("mac"))
    }

    @Test fun makeFolderPostsMkdirAndMaps409Exists() = withServer { server, api ->
        server.enqueue(MockResponse().setResponseCode(200).setBody("""{"path":"/Users/me/repo/docs"}"""))
        val created = api.makeFolder("mac/1", "/Users/me/repo", "/Users/me/repo", "docs")
        assertEquals("/Users/me/repo/docs", created)

        val recorded = server.takeRequest()
        assertEquals("POST", recorded.method)
        assertEquals("/api/v1/machines/mac%2F1/files/mkdir", recorded.path)
        val payload = Json.parseToJsonElement(recorded.body.readUtf8()).jsonObject
        assertEquals("/Users/me/repo", payload["dir"]?.jsonPrimitive?.content)
        assertEquals("/Users/me/repo", payload["cwd"]?.jsonPrimitive?.content)
        assertEquals("docs", payload["name"]?.jsonPrimitive?.content)

        server.enqueue(
            MockResponse()
                .setResponseCode(409)
                .setBody("""{"error":"already exists","code":"exists","name":"docs"}"""),
        )
        try {
            api.makeFolder("mac/1", "/Users/me/repo", "/Users/me/repo", "docs")
            fail("Expected SessionFileExistsException")
        } catch (exists: SessionFileExistsException) {
            assertEquals("docs", exists.name)
            assertTrue(exists.cause is HubFailure)
        }
    }

    @Test fun writeTextFileHandlesCreateUpdateForceAnd409Conflicts() = withServer { server, api ->
        // 1) Create new file
        server.enqueue(
            MockResponse().setResponseCode(200).setBody(
                """{"path":"/Users/me/repo/notes.txt","size":0,"revision":"rev-1","mtime":"2026-12-14T01:00:00Z"}""",
            ),
        )
        val created = api.writeTextFile(
            machineId = "mac/1",
            cwd = "/Users/me/repo",
            path = "/Users/me/repo/notes.txt",
            text = "",
            options = SessionFileWriteOptions(create = true),
        )
        assertEquals("/Users/me/repo/notes.txt", created.path)
        assertEquals(0L, created.size)
        assertEquals("rev-1", created.revision)
        assertEquals("2026-12-14T01:00:00Z", created.mtime)
        val createReq = server.takeRequest()
        assertEquals("POST", createReq.method)
        assertEquals("/api/v1/machines/mac%2F1/files/write", createReq.path)
        val createBody = Json.parseToJsonElement(createReq.body.readUtf8()).jsonObject
        assertEquals("/Users/me/repo/notes.txt", createBody["path"]?.jsonPrimitive?.content)
        assertEquals("/Users/me/repo", createBody["cwd"]?.jsonPrimitive?.content)
        assertEquals("", createBody["text"]?.jsonPrimitive?.content)
        assertTrue(createBody["create"]!!.jsonPrimitive.boolean)
        assertNull(createBody["revision"])
        assertNull(createBody["sha256"])
        assertNull(createBody["force"])

        // 2) Revision-safe update with revision + sha256
        server.enqueue(
            MockResponse().setResponseCode(200).setBody(
                """{"path":"/Users/me/repo/notes.txt","size":12,"revision":"rev-2","mtime":"2026-12-14T01:05:00Z","sha256":"deadbeef"}""",
            ),
        )
        val updated = api.writeTextFile(
            machineId = "mac/1",
            cwd = "/Users/me/repo",
            path = "/Users/me/repo/notes.txt",
            text = "hello world\n",
            options = SessionFileWriteOptions(revision = "rev-1", sha256 = "0123abcd"),
        )
        assertEquals("rev-2", updated.revision)
        assertEquals(12L, updated.size)
        assertEquals("deadbeef", updated.sha256)
        val updateBody = Json.parseToJsonElement(server.takeRequest().body.readUtf8()).jsonObject
        assertEquals("rev-1", updateBody["revision"]?.jsonPrimitive?.content)
        assertEquals("0123abcd", updateBody["sha256"]?.jsonPrimitive?.content)
        assertNull(updateBody["create"])
        assertNull(updateBody["force"])

        // 3) 409 file_changed with server revision and mtime
        server.enqueue(
            MockResponse().setResponseCode(409).setBody(
                """{"error":"the file changed on the computer","code":"file_changed","revision":"rev-3","mtime":"2026-12-14T01:06:00Z"}""",
            ),
        )
        try {
            api.writeTextFile(
                machineId = "mac/1",
                cwd = "/Users/me/repo",
                path = "/Users/me/repo/notes.txt",
                text = "mine",
                options = SessionFileWriteOptions(revision = "rev-2", sha256 = "deadbeef"),
            )
            fail("Expected SessionFileChangedException")
        } catch (changed: SessionFileChangedException) {
            assertEquals("rev-3", changed.revision)
            assertEquals("2026-12-14T01:06:00Z", changed.mtime)
            assertTrue(changed.cause is HubFailure)
        }
        server.takeRequest()

        // 4) Force overwrite sends force=true
        server.enqueue(
            MockResponse().setResponseCode(200).setBody(
                """{"path":"/Users/me/repo/notes.txt","size":4,"revision":"rev-4","mtime":"2026-12-14T01:07:00Z"}""",
            ),
        )
        val forced = api.writeTextFile(
            machineId = "mac/1",
            cwd = "/Users/me/repo",
            path = "/Users/me/repo/notes.txt",
            text = "mine",
            options = SessionFileWriteOptions(revision = "rev-2", sha256 = "deadbeef", force = true),
        )
        assertEquals("rev-4", forced.revision)
        val forceBody = Json.parseToJsonElement(server.takeRequest().body.readUtf8()).jsonObject
        assertTrue(forceBody["force"]!!.jsonPrimitive.boolean)

        // 5) 409 exists when create=true targets an existing path (falls back to path basename if body omits name)
        server.enqueue(
            MockResponse().setResponseCode(409).setBody("""{"error":"taken","code":"exists"}"""),
        )
        try {
            api.writeTextFile(
                machineId = "mac/1",
                cwd = "/Users/me/repo",
                path = "/Users/me/repo/notes 2.txt",
                text = "copy",
                options = SessionFileWriteOptions(create = true),
            )
            fail("Expected SessionFileExistsException")
        } catch (exists: SessionFileExistsException) {
            assertEquals("notes 2.txt", exists.name)
        }
        server.takeRequest()
    }
}
