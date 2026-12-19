package persona.android.di

import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test
import persona.core.contracts.api.SessionDirectory
import persona.core.contracts.api.SessionFileContent
import persona.core.contracts.api.SessionFileExistsException
import persona.core.contracts.api.SessionFileOperation
import persona.core.contracts.api.SessionFiles
import persona.core.contracts.api.SessionGitDiff
import persona.core.contracts.api.SessionGitLog
import persona.core.contracts.api.SessionGitStatus
import persona.core.contracts.api.SessionMoveConflictPolicy
import persona.core.contracts.api.SessionMovedFile
import persona.core.contracts.api.SessionZippedFile
import persona.core.hub.HubError
import persona.core.hub.HubFailure

class GroupFileCopyAndZipRoutingTest {
    @Test fun sessionFilesCopyZipOperationsAndBatchMoveRouteAndStripGroupSuffix() = runBlocking {
        val secondaryGroup = GroupNames("g98765432")
        val seen = mutableListOf<String>()
        var failWith: Exception? = null
        val source = object : SessionFiles {
            override fun copiesFiles(machineId: String): Boolean {
                seen += "copy-cap:$machineId"
                return machineId == "mini"
            }

            override fun zipsFiles(machineId: String): Boolean {
                seen += "zip-cap:$machineId"
                return machineId == "mini"
            }

            override suspend fun copy(
                machineId: String,
                cwd: String,
                paths: List<String>,
                directory: String,
                conflict: SessionMoveConflictPolicy?,
                operationId: String?,
            ): List<SessionMovedFile> {
                seen += "copy:$machineId:${paths.joinToString(",")}:$directory:conflict=$conflict:op=$operationId"
                failWith?.let { throw it }
                return paths.map { SessionMovedFile(it, "$directory/${it.substringAfterLast('/')}") }
            }

            override suspend fun zip(
                machineId: String,
                cwd: String,
                paths: List<String>,
                name: String?,
                directory: String?,
                operationId: String?,
            ): SessionZippedFile {
                seen += "zip:$machineId:${paths.joinToString(",")}:name=$name:dir=$directory:op=$operationId"
                failWith?.let { throw it }
                return SessionZippedFile(
                    path = "${directory ?: "/tmp/persona-zips/z-1"}/${name ?: "Archive.zip"}",
                    name = name ?: "Archive.zip",
                    size = 512L,
                    files = paths.size,
                )
            }

            override suspend fun fileOperation(machineId: String, operationId: String): SessionFileOperation {
                seen += "op:$machineId:$operationId"
                return SessionFileOperation(
                    id = operationId,
                    kind = "zip",
                    state = "running",
                    filesDone = 2,
                    filesTotal = 5,
                    bytesDone = 256L,
                    bytesTotal = 1024L,
                )
            }

            override suspend fun move(
                machineId: String,
                cwd: String,
                paths: List<String>,
                directory: String,
                conflict: SessionMoveConflictPolicy?,
            ): List<SessionMovedFile> {
                seen += "move-batch:$machineId:${paths.joinToString(",")}:$directory:conflict=$conflict"
                return paths.map { SessionMovedFile(it, "$directory/${it.substringAfterLast('/')}") }
            }

            override suspend fun directory(machineId: String, cwd: String, path: String) = SessionDirectory(path)
            override suspend fun file(machineId: String, cwd: String, path: String) = SessionFileContent(path, "f")
            override suspend fun status(machineId: String, cwd: String) = SessionGitStatus(false)
            override suspend fun diff(machineId: String, cwd: String, path: String, staged: Boolean) = SessionGitDiff()
            override suspend fun log(machineId: String, cwd: String, skip: Int, limit: Int) = SessionGitLog()
            override suspend fun show(machineId: String, cwd: String, hash: String) = error("unused")
        }

        val grouped = source.inGroup(secondaryGroup)
        val routed = routedFiles { machineId -> if (secondaryGroup.owns(machineId)) grouped else null }
        val mergedMachine = secondaryGroup.machineId("mini")

        assertTrue(routed.copiesFiles(mergedMachine))
        assertTrue(routed.zipsFiles(mergedMachine))
        assertFalse(routed.copiesFiles("other-hub-machine"))
        assertFalse(routed.zipsFiles("other-hub-machine"))

        val copied = routed.copy(
            machineId = mergedMachine,
            cwd = "/repo",
            paths = listOf("/repo/a.txt", "/repo/b.txt"),
            directory = "/repo/dest",
            conflict = SessionMoveConflictPolicy.KeepBoth,
            operationId = "op-1",
        )
        assertEquals(2, copied.size)

        val zipped = routed.zip(
            machineId = mergedMachine,
            cwd = "/repo",
            paths = listOf("/repo/src"),
            name = "src.zip",
            directory = null,
            operationId = "op-2",
        )
        assertEquals("/tmp/persona-zips/z-1/src.zip", zipped.path)

        val op = routed.fileOperation(mergedMachine, "op-2")
        assertEquals(2, op.filesDone)
        assertEquals(5, op.filesTotal)

        val moved = routed.move(
            machineId = mergedMachine,
            cwd = "/repo",
            paths = listOf("/repo/a.txt", "/repo/b.txt"),
            directory = "/repo/archive",
            conflict = SessionMoveConflictPolicy.Replace,
        )
        assertEquals(2, moved.size)

        failWith = SessionFileExistsException("a.txt")
        try {
            routed.copy(mergedMachine, "/repo", listOf("/repo/a.txt"), "/repo/dest")
            fail("Expected SessionFileExistsException")
        } catch (exists: SessionFileExistsException) {
            assertEquals("a.txt", exists.name)
        }

        // Unowned machine fails as offline NoNetwork
        try {
            routed.zip("other-hub-machine", "/repo", listOf("/repo/a.txt"))
            fail("Expected HubFailure(NoNetwork)")
        } catch (failure: HubFailure) {
            assertEquals(HubError.NoNetwork, failure.kind)
        }

        assertEquals(
            listOf(
                "copy-cap:mini",
                "zip-cap:mini",
                "copy:mini:/repo/a.txt,/repo/b.txt:/repo/dest:conflict=KeepBoth:op=op-1",
                "zip:mini:/repo/src:name=src.zip:dir=null:op=op-2",
                "op:mini:op-2",
                "move-batch:mini:/repo/a.txt,/repo/b.txt:/repo/archive:conflict=Replace",
                "copy:mini:/repo/a.txt:/repo/dest:conflict=null:op=null",
            ),
            seen,
        )
    }
}
