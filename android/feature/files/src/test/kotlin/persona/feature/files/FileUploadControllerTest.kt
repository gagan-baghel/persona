package persona.feature.files

import android.content.ContentProvider
import android.content.ContentValues
import android.database.Cursor
import android.database.MatrixCursor
import android.net.Uri
import android.provider.OpenableColumns
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runTest
import kotlinx.coroutines.withContext
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.annotation.Config
import persona.core.contracts.api.MAX_DIR_UPLOAD_BYTES
import persona.core.contracts.api.SessionDirectory
import persona.core.contracts.api.SessionFileContent
import persona.core.contracts.api.SessionFileEntry
import persona.core.contracts.api.SessionFileExistsException
import persona.core.contracts.api.SessionFiles
import persona.core.contracts.api.SessionGitDiff
import persona.core.contracts.api.SessionGitLog
import persona.core.contracts.api.SessionGitStatus
import persona.core.contracts.api.SessionMoveConflictPolicy
import persona.core.contracts.api.SessionUploadedFile
import persona.core.hub.HubError
import persona.core.hub.HubFailure
import java.io.ByteArrayInputStream
import java.io.File
import java.io.InputStream
import java.nio.file.Files

@OptIn(ExperimentalCoroutinesApi::class)
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class FileUploadControllerTest {
    private data class RecordedUpload(
        val directory: String,
        val name: String,
        val contentLength: Long,
        val conflict: SessionMoveConflictPolicy?,
        val payload: String,
    )

    private class FakeUploadMachine(
        var supportsUpload: Boolean = true,
        var onUpload: (suspend (
            directory: String,
            name: String,
            contentLength: Long,
            openInput: () -> InputStream,
            conflict: SessionMoveConflictPolicy?,
            onProgress: (Long, Long) -> Unit,
        ) -> SessionUploadedFile)? = null,
    ) : SessionFiles {
        val calls = mutableListOf<RecordedUpload>()
        var directoryReads = 0

        override fun uploadsFiles(machineId: String): Boolean = supportsUpload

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
            onUpload?.let { handler ->
                return handler(directory, name, contentLength, openInput, conflict, onProgress)
            }
            val text = openInput().use { it.readBytes() }.decodeToString()
            calls += RecordedUpload(directory, name, contentLength, conflict, text)
            onProgress(contentLength / 2, contentLength)
            onProgress(contentLength, contentLength)
            return SessionUploadedFile(path = "$directory/$name", name = name, size = contentLength)
        }

        override suspend fun directory(machineId: String, cwd: String, path: String): SessionDirectory {
            directoryReads++
            return SessionDirectory(path, listOf(SessionFileEntry("existing.txt", size = 10)))
        }

        override suspend fun file(machineId: String, cwd: String, path: String) = SessionFileContent(path, "f")
        override suspend fun status(machineId: String, cwd: String) = SessionGitStatus(false)
        override suspend fun diff(machineId: String, cwd: String, path: String, staged: Boolean) = SessionGitDiff()
        override suspend fun log(machineId: String, cwd: String, skip: Int, limit: Int) = SessionGitLog()
        override suspend fun show(machineId: String, cwd: String, hash: String) = error("unused")
    }

    private fun localSource(name: String, content: String, declaredSize: Long = content.toByteArray().size.toLong()): LocalUploadSource =
        LocalUploadSource(
            name = name,
            size = declaredSize,
            openInput = { ByteArrayInputStream(content.toByteArray()) },
        )

    @Test fun singleAndMultiFileUploadRefreshDirectoryAndReportSuccess() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val machine = FakeUploadMachine()
        val controller = FilesController(machine, "mac", "/Users/me/proj", this, computeDispatcher = dispatcher)
        controller.directory("/Users/me/proj")
        advanceUntilIdle()
        val readsBefore = machine.directoryReads

        val reports = mutableListOf<FileEdit>()
        controller.uploadFiles(
            directory = "/Users/me/proj",
            sources = listOf(localSource("a.txt", "alpha"), localSource("b.txt", "beta")),
            report = { reports += it },
        )
        advanceUntilIdle()

        assertNull(controller.uploadProgress.value)
        assertNull(controller.uploadConflict.value)
        assertEquals(2, machine.calls.size)
        assertEquals(listOf("a.txt", "b.txt"), machine.calls.map { it.name })
        assertTrue("directory should refresh after upload", machine.directoryReads > readsBefore)
        assertEquals(listOf(FileEdit.Uploaded(name = "b.txt", count = 2, skipped = 0)), reports)
    }

    @Test fun conflict409PromptsAndAppliesChoiceToRemainingItemsWhenChecked() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val attempts = mutableListOf<Pair<String, SessionMoveConflictPolicy?>>()
        val machine = FakeUploadMachine { directory, name, size, openInput, conflict, onProgress ->
            attempts += name to conflict
            if (conflict == null) {
                throw SessionFileExistsException(name = name, message = "exists")
            }
            val bytes = openInput().use { it.readBytes() }
            onProgress(bytes.size.toLong(), size)
            val savedName = if (conflict == SessionMoveConflictPolicy.KeepBoth) "${name.substringBeforeLast('.')} 2.txt" else name
            SessionUploadedFile(path = "$directory/$savedName", name = savedName, size = size)
        }
        val controller = FilesController(machine, "mac", "/Users/me/proj", this, computeDispatcher = dispatcher)
        val reports = mutableListOf<FileEdit>()

        controller.uploadFiles(
            directory = "/Users/me/proj",
            sources = listOf(localSource("one.txt", "1"), localSource("two.txt", "2"), localSource("three.txt", "3")),
            report = { reports += it },
        )
        advanceUntilIdle()

        // First file prompts with remainingCount = 2
        val conflict = controller.uploadConflict.value
        assertNotNull(conflict)
        assertEquals("one.txt", conflict!!.fileName)
        assertEquals(2, conflict.remainingCount)
        assertTrue(controller.uploadProgress.value?.waitingConflict == true)

        // Choose Replace + applyToRemaining -> retries one.txt with Replace and sends two/three with Replace directly
        controller.answerUploadConflict(conflict, UploadConflictChoice.Replace, applyToRemaining = true)
        advanceUntilIdle()

        assertNull(controller.uploadConflict.value)
        assertNull(controller.uploadProgress.value)
        assertEquals(
            listOf(
                "one.txt" to null,
                "one.txt" to SessionMoveConflictPolicy.Replace,
                "two.txt" to SessionMoveConflictPolicy.Replace,
                "three.txt" to SessionMoveConflictPolicy.Replace,
            ),
            attempts,
        )
        assertEquals(listOf(FileEdit.Uploaded(name = "three.txt", count = 3, skipped = 0)), reports)
    }

    @Test fun conflictSkipWithApplyToRemainingSkipsConflictingFilesAndUploadsNewOnes() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val existing = setOf("dup1.txt", "dup2.txt")
        val uploadedNames = mutableListOf<String>()
        val machine = FakeUploadMachine { directory, name, size, openInput, conflict, onProgress ->
            if (name in existing && conflict == null) {
                throw SessionFileExistsException(name = name)
            }
            val _ = openInput().use { it.readBytes() }
            uploadedNames += name
            onProgress(size, size)
            SessionUploadedFile(path = "$directory/$name", name = name, size = size)
        }
        val controller = FilesController(machine, "mac", "/Users/me/proj", this, computeDispatcher = dispatcher)
        val reports = mutableListOf<FileEdit>()

        controller.uploadFiles(
            directory = "/Users/me/proj",
            sources = listOf(
                localSource("dup1.txt", "a"),
                localSource("fresh.txt", "b"),
                localSource("dup2.txt", "c"),
            ),
            report = { reports += it },
        )
        advanceUntilIdle()

        val conflict = controller.uploadConflict.value!!
        assertEquals("dup1.txt", conflict.fileName)
        assertEquals(2, conflict.remainingCount)
        controller.answerUploadConflict(conflict, UploadConflictChoice.Skip, applyToRemaining = true)
        advanceUntilIdle()

        assertNull(controller.uploadConflict.value)
        assertEquals(listOf("fresh.txt"), uploadedNames)
        assertEquals(listOf(FileEdit.Uploaded(name = "fresh.txt", count = 1, skipped = 2)), reports)
    }

    @Test fun cancellingUploadAbortsInFlightStreamClearsQueueAndLeavesNoStaleState() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val gate = CompletableDeferred<Unit>()
        var cancelledCaught = false
        val started = mutableListOf<String>()
        val machine = FakeUploadMachine { directory, name, size, _, _, onProgress ->
            started += name
            onProgress(size / 2, size)
            try {
                gate.await()
                SessionUploadedFile(path = "$directory/$name", name = name, size = size)
            } catch (e: CancellationException) {
                cancelledCaught = true
                throw e
            }
        }
        val controller = FilesController(machine, "mac", "/Users/me/proj", this, computeDispatcher = dispatcher)
        val reports = mutableListOf<FileEdit>()

        controller.uploadFiles(
            directory = "/Users/me/proj",
            sources = listOf(localSource("first.bin", "123456"), localSource("second.bin", "abcdef")),
            report = { reports += it },
        )
        advanceUntilIdle()

        assertEquals("first.bin", controller.uploadProgress.value?.fileName)
        assertEquals(1, controller.uploadProgress.value?.currentIndex)
        assertEquals(2, controller.uploadProgress.value?.totalFiles)

        controller.cancelUpload(report = { reports += it })
        advanceUntilIdle()

        assertTrue("active upload coroutine should be cancelled", cancelledCaught)
        assertEquals(listOf("first.bin"), started)
        assertNull(controller.uploadProgress.value)
        assertNull(controller.uploadConflict.value)
        assertEquals(listOf(FileEdit.UploadCancelled), reports)
    }

    @Test fun cancellingSlowUploadAndStartingNewUploadDoesNotClobberNewUploadState() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val firstGate = CompletableDeferred<Unit>()
        val firstCleanupGate = CompletableDeferred<Unit>()
        val secondGate = CompletableDeferred<Unit>()
        var lateFirstProgress: ((Long, Long) -> Unit)? = null
        val machine = FakeUploadMachine { directory, name, size, _, _, onProgress ->
            if (name == "slow-old.bin") {
                lateFirstProgress = onProgress
                onProgress(100L, size)
                try {
                    firstGate.await()
                    SessionUploadedFile(path = "$directory/$name", name = name, size = size)
                } finally {
                    // Simulate slow IO teardown that finishes after the user already started a new upload
                    withContext(NonCancellable) {
                        firstCleanupGate.await()
                    }
                }
            } else {
                onProgress(200L, size)
                secondGate.await()
                onProgress(size, size)
                SessionUploadedFile(path = "$directory/$name", name = name, size = size)
            }
        }
        val controller = FilesController(machine, "mac", "/Users/me/proj", this, computeDispatcher = dispatcher, ioDispatcher = dispatcher)
        val reports = mutableListOf<FileEdit>()

        // 1. Start old upload and cancel while its teardown is still suspended
        controller.uploadFiles(
            directory = "/Users/me/proj",
            sources = listOf(localSource("slow-old.bin", "1234567890", declaredSize = 1_000L)),
            report = { reports += it },
        )
        advanceUntilIdle()
        assertEquals("slow-old.bin", controller.uploadProgress.value?.fileName)

        controller.cancelUpload(report = { reports += it })
        assertNull(controller.uploadProgress.value)

        // 2. Immediately start a new upload before the old upload's finally finishes
        controller.uploadFiles(
            directory = "/Users/me/proj",
            sources = listOf(localSource("fresh-new.bin", "abcdef", declaredSize = 2_000L)),
            report = { reports += it },
        )
        advanceUntilIdle()
        assertEquals("fresh-new.bin", controller.uploadProgress.value?.fileName)
        assertEquals(200L, controller.uploadProgress.value?.uploadedBytes)

        // 3. Emit a late onProgress from the old upload and let its finally complete
        lateFirstProgress?.invoke(999L, 1_000L)
        firstCleanupGate.complete(Unit)
        advanceUntilIdle()

        // New upload's progress must remain completely intact and unaffected
        val activeProgress = controller.uploadProgress.value
        assertNotNull("new upload progress must not be cleared by old finally", activeProgress)
        assertEquals("fresh-new.bin", activeProgress!!.fileName)
        assertEquals(200L, activeProgress.uploadedBytes)
        assertEquals(2_000L, activeProgress.totalBytes)

        // 4. Finish new upload cleanly and verify final report
        secondGate.complete(Unit)
        advanceUntilIdle()
        assertNull(controller.uploadProgress.value)
        assertEquals(
            listOf(
                FileEdit.UploadCancelled,
                FileEdit.Uploaded(name = "fresh-new.bin", count = 1, skipped = 0),
            ),
            reports,
        )
    }

    @Test fun preflightTooLargeAndServerErrorsMapToStructuredRefusals() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        var nextError: Throwable? = null
        val machine = FakeUploadMachine { _, _, _, _, _, _ ->
            throw requireNotNull(nextError)
        }
        val controller = FilesController(machine, "mac", "/Users/me/proj", this, computeDispatcher = dispatcher)
        val reports = mutableListOf<FileEdit>()

        // Pre-flight > 2 GiB file never hits network
        controller.uploadFiles(
            directory = "/Users/me/proj",
            sources = listOf(localSource("huge.iso", "", declaredSize = MAX_DIR_UPLOAD_BYTES + 1L)),
            report = { reports += it },
        )
        advanceUntilIdle()
        assertEquals(FileEdit.Failed(EditRefusal.UploadTooLarge("huge.iso")), reports.last())

        // Server 409 read_only
        nextError = HubFailure(HubError.Server, status = 409, code = "read_only", message = "read only", retryable = false)
        controller.uploadFiles("/etc", listOf(localSource("a.txt", "x")), report = { reports += it })
        advanceUntilIdle()
        assertEquals(FileEdit.Failed(EditRefusal.ReadOnly), reports.last())

        // Server 409 node_outdated
        nextError = HubFailure(HubError.Server, status = 409, code = "node_outdated", message = "update node", retryable = false)
        controller.uploadFiles("/Users/me/proj", listOf(localSource("a.txt", "x")), report = { reports += it })
        advanceUntilIdle()
        assertEquals(FileEdit.Failed(EditRefusal.NodeOutdated("update node")), reports.last())

        // Server 400 unknown dest (older hub)
        nextError = HubFailure(HubError.Server, status = 400, message = "unknown dest", retryable = false)
        controller.uploadFiles("/Users/me/proj", listOf(localSource("a.txt", "x")), report = { reports += it })
        advanceUntilIdle()
        assertEquals(FileEdit.Failed(EditRefusal.HubTooOld), reports.last())
    }

    @Test fun unknownLengthStreamSpoolsToTempFileAndCleansUp() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val cacheDir = Files.createTempDirectory("persona-upload-test").toFile()
        try {
            val machine = FakeUploadMachine()
            val controller = FilesController(machine, "mac", "/Users/me/proj", this, computeDispatcher = dispatcher, ioDispatcher = dispatcher)
            val reports = mutableListOf<FileEdit>()

            controller.uploadFiles(
                directory = "/Users/me/proj",
                sources = listOf(localSource("streamed.txt", "virtual content", declaredSize = -1L)),
                cacheDir = cacheDir,
                report = { reports += it },
            )
            advanceUntilIdle()

            assertEquals(1, machine.calls.size)
            assertEquals("virtual content".length.toLong(), machine.calls.single().contentLength)
            assertEquals("virtual content", machine.calls.single().payload)
            val spoolFiles = File(cacheDir, "files-upload-spool").listFiles().orEmpty()
            assertTrue("temp spool files must be deleted after upload", spoolFiles.isEmpty())
            assertEquals(listOf(FileEdit.Uploaded("streamed.txt", count = 1)), reports)
        } finally {
            val _ = cacheDir.deleteRecursively()
        }
    }

    @Test fun sanitizeUploadNameAndResolveUploadSourceExtractNameAndSize() {
        assertEquals("report.pdf", sanitizeUploadName("nested/path/report.pdf"))
        assertEquals(".gitignore", sanitizeUploadName(".gitignore"))
        assertEquals("upload", sanitizeUploadName(".."))
        assertEquals("upload", sanitizeUploadName("   "))

        val authority = "persona.test.upload.provider"
        val _ = Robolectric.buildContentProvider(FakeDocumentProvider::class.java).create(authority)
        val context = ApplicationProvider.getApplicationContext<android.content.Context>()
        val uri = Uri.parse("content://$authority/docs/42")
        val resolved = resolveUploadSource(context, uri)
        assertEquals("quarterly-plan.pdf", resolved.name)
        assertEquals(1_048_576L, resolved.size)
    }

    private class FakeDocumentProvider : ContentProvider() {
        override fun onCreate(): Boolean = true
        override fun query(
            uri: Uri,
            projection: Array<out String>?,
            selection: String?,
            selectionArgs: Array<out String>?,
            sortOrder: String?,
        ): Cursor = MatrixCursor(arrayOf(OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE)).apply {
            addRow(arrayOf<Any>("quarterly-plan.pdf", 1_048_576L))
        }

        override fun getType(uri: Uri): String = "application/pdf"
        override fun insert(uri: Uri, values: ContentValues?): Uri? = null
        override fun delete(uri: Uri, selection: String?, selectionArgs: Array<out String>?): Int = 0
        override fun update(uri: Uri, values: ContentValues?, selection: String?, selectionArgs: Array<out String>?): Int = 0
    }
}
