package persona.core.contracts

import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test
import persona.core.contracts.api.FILE_ARCHIVE_FEATURE
import persona.core.contracts.api.SessionArchiveEntry
import persona.core.contracts.api.SessionArchiveListing
import persona.core.contracts.api.SessionFiles
import java.io.ByteArrayOutputStream
import java.io.File

class SessionArchiveContractTest {
    @Test fun decodesArchiveListingAndEntriesWithOptionalFields() {
        val raw = """
            {
              "path": "/Users/me/releases/app-1.2.tar.gz",
              "name": "app-1.2.tar.gz",
              "format": "tar.gz",
              "size": 98304,
              "revision": "rev-abc123",
              "total_entries": 3,
              "unsafe_entries": 2,
              "max_entry_bytes": 52428800,
              "future_field": true,
              "entries": [
                {
                  "path": "app-1.2/README.md",
                  "name": "README.md",
                  "is_dir": false,
                  "size": 1420,
                  "size_known": true,
                  "compressed_size": 612,
                  "mtime": "2026-12-01T10:15:30Z",
                  "mime": "text/markdown"
                },
                {
                  "path": "app-1.2/secrets.bin",
                  "name": "secrets.bin",
                  "is_dir": false,
                  "size": 256,
                  "size_known": true,
                  "encrypted": true
                },
                {
                  "path": "app-1.2/current",
                  "name": "current",
                  "is_dir": false,
                  "size": 0,
                  "size_known": false,
                  "symlink": true,
                  "link_target": "README.md"
                }
              ]
            }
        """.trimIndent()

        val listing = JsonCodec.decodeFromString<SessionArchiveListing>(raw)
        assertEquals("file_archive", FILE_ARCHIVE_FEATURE)
        assertEquals("/Users/me/releases/app-1.2.tar.gz", listing.path)
        assertEquals("app-1.2.tar.gz", listing.name)
        assertEquals("tar.gz", listing.format)
        assertEquals(98304L, listing.size)
        assertEquals("rev-abc123", listing.revision)
        assertEquals(3, listing.totalEntries)
        assertEquals(2, listing.unsafeEntries)
        assertEquals(52428800L, listing.maxEntryBytes)
        assertEquals(3, listing.entries.size)

        val readme = listing.entries[0]
        assertEquals("app-1.2/README.md", readme.path)
        assertEquals("README.md", readme.name)
        assertFalse(readme.isDir)
        assertEquals(1420L, readme.size)
        assertTrue(readme.sizeKnown)
        assertEquals(612L, readme.compressedSize)
        assertEquals("2026-12-01T10:15:30Z", readme.mtime)
        assertEquals("text/markdown", readme.mime)
        assertFalse(readme.encrypted)
        assertFalse(readme.symlink)
        assertNull(readme.linkTarget)

        val secret = listing.entries[1]
        assertTrue(secret.encrypted)

        val link = listing.entries[2]
        assertTrue(link.symlink)
        assertEquals("README.md", link.linkTarget)
        assertFalse(link.sizeKnown)
    }

    @Test fun decodesMinimalAndNullEntriesGracefully() {
        val listing = JsonCodec.decodeFromString<SessionArchiveListing>(
            """{"path":"/tmp/empty.zip","entries":null}""",
        )
        assertEquals("/tmp/empty.zip", listing.path)
        assertTrue(listing.entries.isEmpty())
        assertEquals(0, listing.unsafeEntries)

        val minimalEntry = JsonCodec.decodeFromString<SessionArchiveEntry>("""{"path":"dir"}""")
        assertEquals("dir", minimalEntry.path)
        assertEquals("", minimalEntry.name)
        assertFalse(minimalEntry.isDir)
        assertFalse(minimalEntry.sizeKnown)
    }

    @Test fun defaultSessionFilesRejectsArchiveCalls() = runBlocking {
        val minimal = object : SessionFiles {
            override suspend fun directory(machineId: String, cwd: String, path: String) = error("unused")
            override suspend fun file(machineId: String, cwd: String, path: String) = error("unused")
            override suspend fun status(machineId: String, cwd: String) = error("unused")
            override suspend fun diff(machineId: String, cwd: String, path: String, staged: Boolean) = error("unused")
            override suspend fun log(machineId: String, cwd: String, skip: Int, limit: Int) = error("unused")
            override suspend fun show(machineId: String, cwd: String, hash: String) = error("unused")
        }
        assertFalse(minimal.previewsArchives("mac"))
        try {
            minimal.archiveList("mac", "/w", "/w/a.zip")
            fail("Expected UnsupportedOperationException")
        } catch (_: UnsupportedOperationException) {
        }
        val tmp = File.createTempFile("archive-contract-", ".bin")
        try {
            minimal.downloadArchiveEntry("mac", "/w", "/w/a.zip", "a.txt", "r1", tmp)
            fail("Expected UnsupportedOperationException")
        } catch (_: UnsupportedOperationException) {
        } finally {
            val _ = tmp.delete()
        }
        try {
            minimal.downloadArchiveEntry("mac", "/w", "/w/a.zip", "a.txt", "r1", ByteArrayOutputStream())
            fail("Expected UnsupportedOperationException")
        } catch (_: UnsupportedOperationException) {
        }
    }
}
