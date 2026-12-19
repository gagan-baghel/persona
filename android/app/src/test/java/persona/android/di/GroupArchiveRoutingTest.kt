package persona.android.di

import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.SessionArchiveEntry
import persona.core.contracts.api.SessionArchiveListing
import persona.core.contracts.api.SessionDirectory
import persona.core.contracts.api.SessionFileContent
import persona.core.contracts.api.SessionFiles
import persona.core.contracts.api.SessionGitDiff
import persona.core.contracts.api.SessionGitLog
import persona.core.contracts.api.SessionGitStatus
import java.io.ByteArrayOutputStream
import java.io.File

class GroupArchiveRoutingTest {
    @Test fun sessionFilesArchiveCallsTranslateMachineIdAndRouteAcrossHubs() = runBlocking {
        val group = GroupNames("g0a1b2c3d")
        val seenMachines = mutableListOf<String>()
        val source = object : SessionFiles {
            override fun previewsArchives(machineId: String): Boolean {
                seenMachines += "cap:$machineId"
                return machineId == "macbook"
            }

            override suspend fun archiveList(machineId: String, cwd: String, path: String): SessionArchiveListing {
                seenMachines += "list:$machineId"
                return SessionArchiveListing(
                    path = path,
                    name = "release.zip",
                    format = "zip",
                    size = 128,
                    revision = "r1",
                    entries = listOf(SessionArchiveEntry("a.txt", "a.txt", size = 5, sizeKnown = true)),
                )
            }

            override suspend fun downloadArchiveEntry(
                machineId: String,
                cwd: String,
                path: String,
                entry: String,
                revision: String,
                into: File,
                inline: Boolean,
                onProgress: (downloaded: Long, total: Long) -> Unit,
            ): Long {
                seenMachines += "file:$machineId:$inline"
                into.writeText("hello")
                onProgress(5L, 5L)
                return 5L
            }

            override suspend fun downloadArchiveEntry(
                machineId: String,
                cwd: String,
                path: String,
                entry: String,
                revision: String,
                into: java.io.OutputStream,
                inline: Boolean,
                onProgress: (downloaded: Long, total: Long) -> Unit,
            ): Long {
                seenMachines += "stream:$machineId:$inline"
                val bytes = "world".toByteArray()
                into.write(bytes)
                onProgress(bytes.size.toLong(), bytes.size.toLong())
                return bytes.size.toLong()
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
        val mergedMachine = group.machineId("macbook")

        assertTrue(routed.previewsArchives(mergedMachine))
        assertFalse(routed.previewsArchives("unknown-machine"))

        val listing = routed.archiveList(mergedMachine, "/repo", "/repo/release.zip")
        assertEquals("zip", listing.format)

        val tmp = File.createTempFile("routed-archive-", ".txt")
        try {
            assertEquals(5L, routed.downloadArchiveEntry(mergedMachine, "/repo", "/repo/release.zip", "a.txt", "r1", tmp, inline = true))
            assertEquals("hello", tmp.readText())
        } finally {
            val _ = tmp.delete()
        }

        val out = ByteArrayOutputStream()
        assertEquals(5L, routed.downloadArchiveEntry(mergedMachine, "/repo", "/repo/release.zip", "a.txt", "r1", out, inline = false))
        assertEquals("world", out.toString())

        assertEquals(
            listOf("cap:macbook", "list:macbook", "file:macbook:true", "stream:macbook:false"),
            seenMachines,
        )
    }
}
