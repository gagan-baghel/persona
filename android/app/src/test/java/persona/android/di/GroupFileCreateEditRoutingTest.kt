package persona.android.di

import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test
import persona.core.contracts.api.SessionDirectory
import persona.core.contracts.api.SessionFileChangedException
import persona.core.contracts.api.SessionFileContent
import persona.core.contracts.api.SessionFileExistsException
import persona.core.contracts.api.SessionFileWriteOptions
import persona.core.contracts.api.SessionFiles
import persona.core.contracts.api.SessionGitDiff
import persona.core.contracts.api.SessionGitLog
import persona.core.contracts.api.SessionGitStatus
import persona.core.contracts.api.SessionWrittenFile

class GroupFileCreateEditRoutingTest {
    @Test fun sessionFilesCreateAndWriteTranslateMachineIdAndRouteAcrossHubs() = runBlocking {
        val group = GroupNames("g12345678")
        val seen = mutableListOf<String>()
        var failWith: Exception? = null
        val source = object : SessionFiles {
            override fun createsFolders(machineId: String): Boolean {
                seen += "mkdir-cap:$machineId"
                return machineId == "studio"
            }

            override fun writesTextFiles(machineId: String): Boolean {
                seen += "write-cap:$machineId"
                return machineId == "studio"
            }

            override suspend fun makeFolder(machineId: String, cwd: String, directory: String, name: String): String {
                seen += "mkdir:$machineId:$directory:$name"
                failWith?.let { throw it }
                return "$directory/$name"
            }

            override suspend fun writeTextFile(
                machineId: String,
                cwd: String,
                path: String,
                text: String,
                options: SessionFileWriteOptions,
            ): SessionWrittenFile {
                seen += "write:$machineId:$path:create=${options.create}:rev=${options.revision}:force=${options.force}"
                failWith?.let { throw it }
                return SessionWrittenFile(path = path, size = text.toByteArray().size.toLong(), revision = "rev-next")
            }

            override suspend fun directory(machineId: String, cwd: String, path: String) = SessionDirectory(path)
            override suspend fun file(machineId: String, cwd: String, path: String) = SessionFileContent(path, "f")
            override suspend fun status(machineId: String, cwd: String) = SessionGitStatus(false)
            override suspend fun diff(machineId: String, cwd: String, path: String, staged: Boolean) = SessionGitDiff()
            override suspend fun log(machineId: String, cwd: String, skip: Int, limit: Int) = SessionGitLog()
            override suspend fun show(machineId: String, cwd: String, hash: String) = error("unused")
        }

        val grouped = source.inGroup(group)
        val routed = routedFiles { machineId -> if (group.owns(machineId)) grouped else null }
        val mergedMachine = group.machineId("studio")

        assertTrue(routed.createsFolders(mergedMachine))
        assertTrue(routed.writesTextFiles(mergedMachine))
        assertFalse(routed.createsFolders("other-hub-machine"))
        assertFalse(routed.writesTextFiles("other-hub-machine"))

        assertEquals("/repo/docs", routed.makeFolder(mergedMachine, "/repo", "/repo", "docs"))
        val written = routed.writeTextFile(
            machineId = mergedMachine,
            cwd = "/repo",
            path = "/repo/docs/readme.md",
            text = "hello",
            options = SessionFileWriteOptions(revision = "rev-1", sha256 = "abcd"),
        )
        assertEquals("rev-next", written.revision)

        failWith = SessionFileExistsException("docs")
        try {
            routed.makeFolder(mergedMachine, "/repo", "/repo", "docs")
            fail("Expected SessionFileExistsException")
        } catch (exists: SessionFileExistsException) {
            assertEquals("docs", exists.name)
        }

        failWith = SessionFileChangedException(revision = "rev-9", mtime = "2026-12-14T02:00:00Z")
        try {
            routed.writeTextFile(mergedMachine, "/repo", "/repo/docs/readme.md", "hi", SessionFileWriteOptions(revision = "rev-1"))
            fail("Expected SessionFileChangedException")
        } catch (changed: SessionFileChangedException) {
            assertEquals("rev-9", changed.revision)
            assertEquals("2026-12-14T02:00:00Z", changed.mtime)
        }

        assertEquals(
            listOf(
                "mkdir-cap:studio",
                "write-cap:studio",
                "mkdir:studio:/repo:docs",
                "write:studio:/repo/docs/readme.md:create=false:rev=rev-1:force=false",
                "mkdir:studio:/repo:docs",
                "write:studio:/repo/docs/readme.md:create=false:rev=rev-1:force=false",
            ),
            seen,
        )
    }
}
