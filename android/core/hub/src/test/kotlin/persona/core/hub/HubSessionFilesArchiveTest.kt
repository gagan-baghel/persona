package persona.core.hub

import kotlinx.coroutines.runBlocking
import okhttp3.HttpUrl.Companion.toHttpUrl
import okhttp3.Protocol
import okhttp3.Request
import okhttp3.Response
import okhttp3.ResponseBody.Companion.toResponseBody
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test
import persona.core.contracts.api.FILE_ARCHIVE_FEATURE
import java.io.ByteArrayOutputStream
import java.io.File

class HubSessionFilesArchiveTest {
    @Test fun previewsArchivesTracksCapabilityAndListsEntries() = runBlocking {
        val requests = mutableListOf<Pair<String, Long>>()
        var features = emptySet<String>()
        var status = 200
        var body = """
            {
              "path": "/repo/dist/release.tar.gz",
              "name": "release.tar.gz",
              "format": "tar.gz",
              "size": 4096,
              "revision": "rev-1",
              "total_entries": 2,
              "unsafe_entries": 1,
              "max_entry_bytes": 52428800,
              "entries": [
                {"path": "release/notes.md", "name": "notes.md", "is_dir": false, "size": 120, "size_known": true}
              ]
            }
        """.trimIndent()

        val api = HubSessionFiles(
            request = { error("unexpected standard request: $it") },
            slow = { path, seconds ->
                requests += path to seconds
                Response.Builder()
                    .request(Request.Builder().url("https://example.com$path").build())
                    .protocol(Protocol.HTTP_1_1)
                    .code(status)
                    .message("ok")
                    .body(body.toResponseBody())
                    .build()
            },
            features = { features },
        )

        assertFalse(api.previewsArchives("m/1"))
        features = setOf(FILE_ARCHIVE_FEATURE)
        assertTrue(api.previewsArchives("m/1"))

        val listing = api.archiveList("m/1", "/repo/wt 1", "dist/release.tar.gz")
        assertEquals("tar.gz", listing.format)
        assertEquals("rev-1", listing.revision)
        assertEquals(1, listing.unsafeEntries)
        assertEquals(1, listing.entries.size)
        assertEquals("release/notes.md", listing.entries.single().path)

        val (path, timeout) = requests.last()
        assertEquals(HubSessionFiles.ARCHIVE_LIST_TIMEOUT_SECONDS, timeout)
        val url = "https://example.com$path".toHttpUrl()
        assertEquals("/api/v1/machines/m%2F1/file/archive", url.encodedPath)
        assertEquals("/repo/wt 1", url.queryParameter("cwd"))
        assertEquals("dist/release.tar.gz", url.queryParameter("path"))

        status = 409
        body = """{"error":"node is outdated","code":"node_outdated"}"""
        try {
            api.archiveList("m/1", "/repo", "dist/release.tar.gz")
            fail("Expected HubFailure for 409 node_outdated")
        } catch (failure: HubFailure) {
            assertEquals(409, failure.status)
            assertEquals("node_outdated", failure.code)
        }
    }

    @Test fun downloadArchiveEntryStreamsFileAndOutputStreamWithQueryParams() = runBlocking {
        val requests = mutableListOf<Pair<String, Long>>()
        val payload = "hello from inside zip\n".toByteArray()
        var status = 200
        var errorBody = ""

        val api = HubSessionFiles(
            request = { error("unexpected standard request: $it") },
            downloadStream = { path, seconds ->
                requests += path to seconds
                Response.Builder()
                    .request(Request.Builder().url("https://example.com$path").build())
                    .protocol(Protocol.HTTP_1_1)
                    .code(status)
                    .message(if (status == 200) "ok" else "err")
                    .body((if (status == 200) payload else errorBody.toByteArray()).toResponseBody())
                    .build()
            },
            features = { setOf(FILE_ARCHIVE_FEATURE) },
        )

        val outFile = File.createTempFile("archive-entry-", ".txt")
        try {
            val progress = mutableListOf<Pair<Long, Long>>()
            val written = api.downloadArchiveEntry(
                machineId = "m/1",
                cwd = "/repo",
                path = "bundle.zip",
                entry = "docs/hello world.txt",
                revision = "rev-9",
                into = outFile,
                inline = true,
            ) { done, total -> progress += done to total }

            assertEquals(payload.size.toLong(), written)
            assertArrayEquals(payload, outFile.readBytes())
            assertTrue(progress.any { it.first == payload.size.toLong() })

            val (filePath, timeout) = requests.last()
            assertEquals(HubSessionFiles.DOWNLOAD_TIMEOUT_SECONDS, timeout)
            val url = "https://example.com$filePath".toHttpUrl()
            assertEquals("/api/v1/machines/m%2F1/file/archive/entry", url.encodedPath)
            assertEquals("/repo", url.queryParameter("cwd"))
            assertEquals("bundle.zip", url.queryParameter("path"))
            assertEquals("docs/hello world.txt", url.queryParameter("entry"))
            assertEquals("rev-9", url.queryParameter("revision"))
            assertEquals("1", url.queryParameter("inline"))
        } finally {
            val _ = outFile.delete()
        }

        val streamOut = ByteArrayOutputStream()
        val streamed = api.downloadArchiveEntry(
            machineId = "m/1",
            cwd = "/repo",
            path = "bundle.zip",
            entry = "docs/hello world.txt",
            revision = "rev-9",
            into = streamOut,
            inline = false,
        )
        assertEquals(payload.size.toLong(), streamed)
        assertArrayEquals(payload, streamOut.toByteArray())
        val streamUrl = "https://example.com${requests.last().first}".toHttpUrl()
        assertEquals(null, streamUrl.queryParameter("inline"))

        status = 409
        errorBody = """{"error":"archive changed","code":"file_changed"}"""
        try {
            api.downloadArchiveEntry("m/1", "/repo", "bundle.zip", "docs/hello.txt", "rev-old", ByteArrayOutputStream())
            fail("Expected HubFailure for 409 file_changed")
        } catch (failure: HubFailure) {
            assertEquals(409, failure.status)
            assertEquals("file_changed", failure.code)
        }
    }

    @Test fun downloadArchiveEntryReplacesAFileAlreadyAtTheTarget() = runBlocking {
        // Opening an entry again downloads it over the copy already there. `File.renameTo` refused that on Windows (#32437).
        var payload = "first copy of the entry\n".toByteArray()
        var status = 200
        val api = HubSessionFiles(
            request = { error("unexpected standard request: $it") },
            downloadStream = { path, _ ->
                Response.Builder()
                    .request(Request.Builder().url("https://example.com$path").build())
                    .protocol(Protocol.HTTP_1_1)
                    .code(status)
                    .message(if (status == 200) "ok" else "err")
                    .body((if (status == 200) payload else """{"code":"not_found"}""".toByteArray()).toResponseBody())
                    .build()
            },
            features = { setOf(FILE_ARCHIVE_FEATURE) },
        )
        val dir = kotlin.io.path.createTempDirectory("archive-replace").toFile()
        try {
            val into = File(dir, "hello.txt")
            // Longer than either copy, so writing over it in place instead of replacing it would leave its tail.
            into.writeText("an older and much longer copy that the download must replace entirely\n")

            assertEquals(payload.size.toLong(), api.downloadArchiveEntry("m", "/repo", "bundle.zip", "hello.txt", "rev-1", into))
            assertArrayEquals(payload, into.readBytes())

            payload = "second\n".toByteArray()
            assertEquals(payload.size.toLong(), api.downloadArchiveEntry("m", "/repo", "bundle.zip", "hello.txt", "rev-2", into))
            assertArrayEquals(payload, into.readBytes())
            assertEquals(listOf("hello.txt"), dir.list()!!.toList())

            // A failed request leaves the file already there as it was, and no part file.
            status = 404
            try {
                val _ = api.downloadArchiveEntry("m", "/repo", "bundle.zip", "hello.txt", "rev-3", into)
                fail("Expected HubFailure for 404")
            } catch (failure: HubFailure) {
                assertEquals(404, failure.status)
            }
            assertArrayEquals("second\n".toByteArray(), into.readBytes())
            assertEquals(listOf("hello.txt"), dir.list()!!.toList())
        } finally {
            val _ = dir.deleteRecursively()
        }
    }
}
