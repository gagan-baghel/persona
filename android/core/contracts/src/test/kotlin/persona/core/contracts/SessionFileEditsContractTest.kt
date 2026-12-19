package persona.core.contracts

import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test
import persona.core.contracts.api.*

/** File changes (docs/protocol/protocol.md "Changing files"): answers and behavior on an unsupported transport. */
class SessionFileEditsContractTest {
    @Test fun theHubsAnswersDecode() {
        assertEquals("~/a/b.txt", JsonCodec.decodeFromString<SessionFilePath>("""{"path":"~/a/b.txt","future":1}""").path)
        assertEquals(listOf(SessionMovedFile("~/a.txt", "~/b/a 2.txt")),
            JsonCodec.decodeFromString<SessionMovedFiles>("""{"moved":[{"from":"~/a.txt","to":"~/b/a 2.txt"}]}""").moved)
        val trashed = JsonCodec.decodeFromString<SessionTrashedFiles>("""{"trashed":[{"path":"~/a","trash_id":"t1"}]}""").trashed
        assertEquals(listOf(SessionTrashedFile("~/a", "t1")), trashed)
        assertTrue(JsonCodec.decodeFromString<SessionTrashedFiles>("""{"trashed":null}""").trashed.isEmpty())
        assertEquals(listOf("~/a"), JsonCodec.decodeFromString<SessionRestoredFiles>("""{"restored":[{"path":"~/a"}]}""").restored.map { it.path })
        assertTrue(JsonCodec.decodeFromString<SessionRestoredFiles>("{}").restored.isEmpty())
        val written = JsonCodec.decodeFromString<SessionWrittenFile>(
            """{"path":"/Users/me/notes.txt","size":12,"revision":"rev-2","mtime":"2026-12-14T00:00:00Z","sha256":"abc123","future":true}""",
        )
        assertEquals("/Users/me/notes.txt", written.path)
        assertEquals(12L, written.size)
        assertEquals("rev-2", written.revision)
        assertEquals("2026-12-14T00:00:00Z", written.mtime)
        assertEquals("abc123", written.sha256)
        assertEquals(
            listOf(SessionMovedFile("~/a.txt", "~/b/a.txt")),
            JsonCodec.decodeFromString<SessionCopiedFiles>("""{"copied":[{"from":"~/a.txt","to":"~/b/a.txt"}]}""").copied,
        )
        val zipped = JsonCodec.decodeFromString<SessionZippedFile>(
            """{"path":"/tmp/persona-zips/z-1/Archive.zip","name":"Archive.zip","size":4096,"files":12,"future":1}""",
        )
        assertEquals("/tmp/persona-zips/z-1/Archive.zip", zipped.path)
        assertEquals("Archive.zip", zipped.name)
        assertEquals(4096L, zipped.size)
        assertEquals(12, zipped.files)
        val op = JsonCodec.decodeFromString<SessionFileOperation>(
            """{"id":"op-1","kind":"zip","state":"running","files_done":3,"files_total":10,"bytes_done":1024,"bytes_total":4096}""",
        )
        assertEquals("op-1", op.id)
        assertEquals("zip", op.kind)
        assertTrue(op.running)
        assertFalse(op.done)
        assertEquals(3, op.filesDone)
        assertEquals(10, op.filesTotal)
        assertEquals(1024L, op.bytesDone)
        assertEquals(4096L, op.bytesTotal)
        assertTrue(op.copy(state = "done").done)
        assertTrue(op.copy(state = "failed").failed)
        assertTrue(op.copy(state = "cancelled").cancelled)
    }

    @Test fun aTransportWithoutEditsSaysSo() = runBlocking {
        val readOnly = object : SessionFiles {
            override suspend fun directory(machineId: String, cwd: String, path: String) = error("unused")
            override suspend fun file(machineId: String, cwd: String, path: String) = error("unused")
            override suspend fun status(machineId: String, cwd: String) = error("unused")
            override suspend fun diff(machineId: String, cwd: String, path: String, staged: Boolean) = error("unused")
            override suspend fun log(machineId: String, cwd: String, skip: Int, limit: Int) = error("unused")
            override suspend fun show(machineId: String, cwd: String, hash: String) = error("unused")
        }
        assertFalse(readOnly.editsFiles("m"))
        assertFalse(readOnly.createsFolders("m"))
        assertFalse(readOnly.writesTextFiles("m"))
        assertFalse(readOnly.copiesFiles("m"))
        assertFalse(readOnly.zipsFiles("m"))
        for (call in listOf<suspend () -> Unit>(
            { readOnly.rename("m", "/w", "a", "b") },
            { readOnly.move("m", "/w", "a", "/w/b") },
            { readOnly.move("m", "/w", listOf("a", "b"), "/w/sub") },
            { readOnly.trash("m", "/w", listOf("a")) },
            { readOnly.restore("m", listOf("t1")) },
            { readOnly.makeFolder("m", "/w", "/w", "docs") },
            { readOnly.writeTextFile("m", "/w", "/w/a.txt", "hello") },
            { readOnly.copy("m", "/w", listOf("/w/a.txt"), "/w/sub") },
            { readOnly.zip("m", "/w", listOf("/w/a.txt"), "Archive.zip") },
            { readOnly.fileOperation("m", "op-1") },
        )) {
            try { call(); fail("Expected UnsupportedOperationException") } catch (_: UnsupportedOperationException) {}
        }
    }
}
