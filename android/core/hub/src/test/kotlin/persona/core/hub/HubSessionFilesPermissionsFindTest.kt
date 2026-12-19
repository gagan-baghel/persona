package persona.core.hub

import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.Json
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.mockwebserver.MockResponse
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.FILE_CHMOD_FEATURE
import persona.core.contracts.api.FILE_INFO_FEATURE
import persona.core.hub.ProtocolCompatibilityMockServer as MockWebServer

class HubSessionFilesPermissionsFindTest {
    private fun <T> withHub(
        features: Set<String> = setOf(FILE_INFO_FEATURE, FILE_CHMOD_FEATURE),
        timeouts: MutableList<Long> = mutableListOf(),
        block: suspend (MockWebServer, HubSessionFiles) -> T,
    ): T = runBlocking {
        MockWebServer().use { server ->
            val http = OkHttpClient.Builder().retryOnConnectionFailure(false).build()
            val jsonType = "application/json; charset=utf-8".toMediaType()
            val files = HubSessionFiles(
                request = { path ->
                    http.newCall(Request.Builder().url(server.url(path)).get().build()).execute()
                },
                decoding = Dispatchers.Unconfined,
                slow = { path, seconds ->
                    timeouts += seconds
                    http.newCall(Request.Builder().url(server.url(path)).get().build()).execute()
                },
                features = { features },
                editPost = { path, body ->
                    http.newCall(Request.Builder().url(server.url(path)).post(body.toRequestBody(jsonType)).build()).execute()
                },
            )
            block(server, files)
        }
    }

    @Test fun fileInfoRequestsStatWithDetailFlagAndDecodesSymlinkMetadata() = withHub { server, files ->
        assertTrue(files.readsFileInfo("m1"))
        server.enqueue(
            MockResponse().setBody(
                """{"stats":[{"path":"/Users/me/proj/app.sh","kind":"file","size":2048,"mode":493,"owner":"alice","group":"staff","mtime":"2026-12-10T10:00:00Z","ctime":"2026-12-10T10:01:00Z","birthtime":"2026-12-01T08:00:00Z","symlink":true,"link_target":"./bin/app.sh","link_real":"/Users/me/proj/bin/app.sh","link_broken":false,"mime":"text/x-shellscript"}]}""",
            ),
        )
        val info = files.fileInfo("desk/a", "/Users/me/proj", "/Users/me/proj/app.sh")
        val req = server.takeRequest()
        assertEquals("GET", req.method)
        assertEquals("/api/v1/machines/desk%2Fa/stat", req.requestUrl?.encodedPath)
        assertEquals("/Users/me/proj", req.requestUrl?.queryParameter("cwd"))
        assertEquals("/Users/me/proj/app.sh", req.requestUrl?.queryParameter("path"))
        assertEquals("1", req.requestUrl?.queryParameter("detail"))

        assertEquals("file", info.kind)
        assertEquals(2048L, info.size)
        assertEquals(493, info.mode)
        assertEquals("alice", info.owner)
        assertEquals("staff", info.group)
        assertTrue(info.symlink)
        assertEquals("./bin/app.sh", info.linkTarget)
        assertEquals("/Users/me/proj/bin/app.sh", info.linkReal)
        assertFalse(info.linkBroken)

        server.enqueue(MockResponse().setBody("""{"stats":[]}"""))
        val emptyFailure = runCatching { files.fileInfo("desk", "/Users/me/proj", "/Users/me/proj/a") }.exceptionOrNull() as HubFailure
        assertEquals(HubError.Protocol, emptyFailure.kind)
    }

    @Test fun readsFileInfoAndChangesPermissionsRespectHelloFeatures() = withHub(features = setOf("file_edit")) { _, files ->
        assertFalse(files.readsFileInfo("m1"))
        assertFalse(files.changesPermissions("m1"))
    }

    @Test fun emptyFeatureSetOffersFileInfoForLegacyCompatibilityButGatesChmod() = withHub(features = emptySet()) { _, files ->
        assertTrue(files.readsFileInfo("m1"))
        assertFalse(files.changesPermissions("m1"))
    }

    @Test fun chmodPostsModeAndMapsServerErrorsAndValidatesRange() = withHub { server, files ->
        assertTrue(files.changesPermissions("m1"))
        // Bounds check before touching network
        assertTrue(runCatching { files.chmod("m1", "/repo", "/repo/a.sh", -1) }.exceptionOrNull() is IllegalArgumentException)
        assertTrue(runCatching { files.chmod("m1", "/repo", "/repo/a.sh", 0x200) }.exceptionOrNull() is IllegalArgumentException)
        assertEquals(0, server.requestCount)

        server.enqueue(MockResponse().setBody("""{"path":"/repo/a.sh","mode":493}"""))
        val result = files.chmod("desk/a", "/repo", "/repo/a.sh", 493)
        assertEquals("/repo/a.sh", result.path)
        assertEquals(493, result.mode)
        val req = server.takeRequest()
        assertEquals("POST", req.method)
        assertEquals("/api/v1/machines/desk%2Fa/files/chmod", req.requestUrl?.encodedPath)
        assertEquals(
            Json.parseToJsonElement("""{"path":"/repo/a.sh","cwd":"/repo","mode":493}"""),
            Json.parseToJsonElement(req.body.readUtf8()),
        )

        // Windows computer -> 409 unsupported
        server.enqueue(MockResponse().setResponseCode(409).setBody("""{"error":"this computer has no Unix permissions to change","code":"unsupported"}"""))
        val unsupported = runCatching { files.chmod("win", "C:\\proj", "C:\\proj\\a.txt", 420) }.exceptionOrNull() as HubFailure
        assertEquals(409, unsupported.status)
        assertEquals("unsupported", unsupported.code)

        // Outside home -> 409 read_only
        server.enqueue(MockResponse().setResponseCode(409).setBody("""{"error":"read only","code":"read_only"}"""))
        val readOnly = runCatching { files.chmod("mac", "/etc", "/etc/hosts", 420) }.exceptionOrNull() as HubFailure
        assertEquals(409, readOnly.status)
        assertEquals("read_only", readOnly.code)

        // Missing path -> 404 not_found
        server.enqueue(MockResponse().setResponseCode(404).setBody("""{"error":"not found","code":"not_found"}"""))
        val missing = runCatching { files.chmod("mac", "/repo", "/repo/gone.sh", 420) }.exceptionOrNull() as HubFailure
        assertEquals(404, missing.status)
        assertEquals("not_found", missing.code)
    }

    @Test fun findFilesQueriesFsFindWithTimeoutAndOptionalLimit() {
        val timeouts = mutableListOf<Long>()
        withHub(timeouts = timeouts) { server, files ->
            server.enqueue(MockResponse().setBody("""{"cwd":"/Users/me/proj","files":["src/App.kt","README.md"],"truncated":false,"source":"git"}"""))
            val result = files.findFiles("desk/a", "/Users/me/proj", limit = 500)
            assertEquals(listOf("src/App.kt", "README.md"), result.files)
            assertFalse(result.truncated)
            assertEquals("git", result.source)
            assertEquals(listOf(HubSessionFiles.FIND_TIMEOUT_SECONDS), timeouts)

            val req = server.takeRequest()
            assertEquals("GET", req.method)
            assertEquals("/api/v1/machines/desk%2Fa/fs/find", req.requestUrl?.encodedPath)
            assertEquals("/Users/me/proj", req.requestUrl?.queryParameter("cwd"))
            assertEquals("500", req.requestUrl?.queryParameter("limit"))

            server.enqueue(MockResponse().setResponseCode(404).setBody("""{"error":"unknown method"}"""))
            val failure = runCatching { files.findFiles("desk", "/Users/me/proj") }.exceptionOrNull() as HubFailure
            assertEquals(404, failure.status)
        }
    }
}
