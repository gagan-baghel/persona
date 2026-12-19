package persona.android.di

import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.SessionDirectory
import persona.core.contracts.api.SessionFileContent
import persona.core.contracts.api.SessionFiles
import persona.core.contracts.api.SessionGitDiff
import persona.core.contracts.api.SessionGitLog
import persona.core.contracts.api.SessionGitStatus
import persona.core.contracts.api.SessionMoveConflictPolicy
import persona.core.contracts.api.SessionUploadedFile
import persona.core.hub.HubError
import persona.core.hub.HubFailure
import java.io.ByteArrayInputStream
import java.io.InputStream

class GroupFileUploadRoutingTest {
    @Test fun sessionFilesUploadRoutesToSecondaryGroupAndStripsMachineSuffix() = runBlocking {
        val secondary = GroupNames("g778899aa")
        val seen = mutableListOf<String>()
        val progressEvents = mutableListOf<Pair<Long, Long>>()

        val source = object : SessionFiles {
            override fun uploadsFiles(machineId: String): Boolean {
                seen += "upload-cap:$machineId"
                return machineId == "studio"
            }

            override suspend fun upload(
                machineId: String,
                cwd: String,
                directory: String,
                name: String,
                contentLength: Long,
                openInput: () -> InputStream,
                conflict: SessionMoveConflictPolicy?,
                onProgress: (uploaded: Long, total: Long) -> Unit,
            ): SessionUploadedFile {
                val payload = openInput().use { it.readBytes() }.decodeToString()
                seen += "upload:$machineId:$cwd:$directory:$name:$contentLength:$conflict:$payload"
                onProgress(contentLength / 2, contentLength)
                onProgress(contentLength, contentLength)
                return SessionUploadedFile(path = "$directory/$name", name = name, size = contentLength)
            }

            override suspend fun directory(machineId: String, cwd: String, path: String) = SessionDirectory(path)
            override suspend fun file(machineId: String, cwd: String, path: String) = SessionFileContent(path, "f")
            override suspend fun status(machineId: String, cwd: String) = SessionGitStatus(false)
            override suspend fun diff(machineId: String, cwd: String, path: String, staged: Boolean) = SessionGitDiff()
            override suspend fun log(machineId: String, cwd: String, skip: Int, limit: Int) = SessionGitLog()
            override suspend fun show(machineId: String, cwd: String, hash: String) = error("unused")
        }

        val grouped = source.inGroup(secondary)
        val routed = routedFiles { machineId -> if (secondary.owns(machineId)) grouped else null }
        val namespacedMachine = secondary.machineId("studio")

        assertTrue(routed.uploadsFiles(namespacedMachine))
        assertFalse(routed.uploadsFiles("primary-mac"))

        val bytes = "hello-multi-hub".toByteArray()
        val result = routed.upload(
            machineId = namespacedMachine,
            cwd = "/Users/me/repo",
            directory = "/Users/me/repo/assets",
            name = "spec.txt",
            contentLength = bytes.size.toLong(),
            openInput = { ByteArrayInputStream(bytes) },
            conflict = SessionMoveConflictPolicy.KeepBoth,
            onProgress = { sent, total -> progressEvents += sent to total },
        )

        assertEquals("/Users/me/repo/assets/spec.txt", result.path)
        assertEquals(bytes.size.toLong(), result.size)
        assertEquals(
            listOf(
                "upload-cap:studio",
                "upload:studio:/Users/me/repo:/Users/me/repo/assets:spec.txt:${bytes.size}:KeepBoth:hello-multi-hub",
            ),
            seen,
        )
        assertEquals(listOf((bytes.size / 2L) to bytes.size.toLong(), bytes.size.toLong() to bytes.size.toLong()), progressEvents)

        val offlineError = runCatching {
            routed.upload(
                machineId = "primary-mac",
                cwd = "/repo",
                directory = "/repo",
                name = "a.txt",
                contentLength = 1L,
                openInput = { ByteArrayInputStream(byteArrayOf(1)) },
            )
        }.exceptionOrNull() as HubFailure
        assertEquals(HubError.NoNetwork, offlineError.kind)
    }
}
