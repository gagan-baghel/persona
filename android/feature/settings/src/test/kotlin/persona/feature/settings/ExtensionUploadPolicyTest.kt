package persona.feature.settings

import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.ExtensionUiPlace
import persona.core.contracts.api.ExtensionViewAction
import persona.core.contracts.generated.ExtensionUIUpload
import java.io.ByteArrayInputStream
import java.io.File
import java.nio.file.Files

class ExtensionUploadPolicyTest {
    private val spec = ExtensionUIUpload(
        accept = listOf(".epub", ".txt"),
        maxBytes = 10,
        maxFiles = 2,
    )

    private fun picked(name: String, size: Long, mime: String? = null, bytes: ByteArray = ByteArray(size.coerceAtLeast(0L).toInt())) =
        ExtensionPickedFile(name = name, size = size, mimeType = mime, openInput = { ByteArrayInputStream(bytes) })

    @Test fun acceptsMatchingExtensionsCaseInsensitivelyAndRejectsInvalidOnes() {
        assertNull(ExtensionUploadPolicy.validate(spec, listOf(picked("a.EPUB", 10), picked("b.txt", 0))))
        assertNull(ExtensionUploadPolicy.validate(spec, listOf(picked("nested/dir/Book.Epub", 5))))

        assertEquals(
            ExtensionUploadProblem.WrongType("a.pdf", listOf(".epub", ".txt")),
            ExtensionUploadPolicy.validate(spec, listOf(picked("a.pdf", 1))),
        )
        assertEquals(
            ExtensionUploadProblem.WrongType("txt", listOf(".epub", ".txt")),
            ExtensionUploadPolicy.validate(spec, listOf(picked("txt", 1))),
        )
        assertEquals(
            ExtensionUploadProblem.WrongType(".txt", listOf(".epub", ".txt")),
            ExtensionUploadPolicy.validate(spec, listOf(picked(".txt", 1))),
        )
        assertEquals(
            ExtensionUploadProblem.Empty,
            ExtensionUploadPolicy.validate(spec, emptyList()),
        )
    }

    @Test fun enforcesMaxBytesAndMaxFilesLimits() {
        assertEquals(
            ExtensionUploadProblem.TooLarge("a.txt", 10L),
            ExtensionUploadPolicy.validate(spec, listOf(picked("a.txt", 11))),
        )
        assertEquals(
            ExtensionUploadProblem.TooManyFiles(2),
            ExtensionUploadPolicy.validate(spec, listOf(picked("a.txt", 1), picked("b.txt", 1), picked("c.txt", 1))),
        )
        val singleFileSpec = ExtensionUIUpload(accept = listOf(".txt"), maxBytes = 10, maxFiles = null)
        assertEquals(
            ExtensionUploadProblem.TooManyFiles(1),
            ExtensionUploadPolicy.validate(singleFileSpec, listOf(picked("a.txt", 1), picked("b.txt", 1))),
        )
        assertFalse(ExtensionUploadPolicy.usesMultiplePicker(singleFileSpec))
        assertTrue(ExtensionUploadPolicy.usesMultiplePicker(spec))
    }

    @Test fun supportsMimePatternsInAcceptAndSafMimeFilterMapping() {
        val mimeSpec = ExtensionUIUpload(accept = listOf("image/*", "application/pdf"), maxBytes = 1024, maxFiles = 3)
        assertNull(ExtensionUploadPolicy.validate(mimeSpec, listOf(picked("scan", 100, mime = "image/png"))))
        assertNull(ExtensionUploadPolicy.validate(mimeSpec, listOf(picked("doc", 100, mime = "application/pdf"))))
        assertTrue(ExtensionUploadPolicy.validate(mimeSpec, listOf(picked("doc", 100, mime = "text/plain"))) is ExtensionUploadProblem.WrongType)

        assertArrayEquals(arrayOf("image/*", "application/pdf"), ExtensionUploadPolicy.safMimeTypes(mimeSpec.accept))
        assertArrayEquals(arrayOf("*/*"), ExtensionUploadPolicy.safMimeTypes(listOf(".epub", ".txt")))
        assertArrayEquals(arrayOf("*/*"), ExtensionUploadPolicy.safMimeTypes(emptyList()))
    }

    @Test fun formatsSizeLimitsMatchingWebSizeText() {
        assertEquals(
            listOf("12 B", "2 KB", "200 MB", "1 GB"),
            listOf(12L, 2048L, 200L shl 20, 1L shl 30).map(ExtensionUploadPolicy::formatLimitSize),
        )
        assertEquals("0 B", ExtensionUploadPolicy.formatTransferSize(0L))
        assertEquals("64 KB", ExtensionUploadPolicy.formatTransferSize(64L * 1024L))
        assertEquals("1.5 MB", ExtensionUploadPolicy.formatTransferSize((1.5 * 1024 * 1024).toLong()))
        assertEquals("2 MB", ExtensionUploadPolicy.formatTransferSize(2L * 1024L * 1024L))
    }

    @Test fun spoolsUnknownLengthStreamsBoundedByMaxBytesAndCleansUpTempFiles() = runBlocking {
        val cache = Files.createTempDirectory("ext-upload-test").toFile()
        try {
            val okPayload = "hello world".encodeToByteArray()
            val unknownOk = picked("stream.txt", size = -1L, bytes = okPayload)
            var spooledDirFiles = 0
            ExtensionUploadPolicy.prepareInputs(listOf(unknownOk), maxBytes = 20L, cacheDir = cache).use { batch ->
                assertEquals(1, batch.inputs.size)
                assertEquals(okPayload.size.toLong(), batch.inputs.single().size)
                assertArrayEquals(okPayload, batch.inputs.single().openInput().use { it.readBytes() })
                spooledDirFiles = File(cache, "extension-upload-spool").listFiles()?.size ?: 0
            }
            assertEquals(1, spooledDirFiles)
            assertEquals(0, File(cache, "extension-upload-spool").listFiles()?.size ?: 0)

            val tooBig = picked("big.txt", size = -1L, bytes = ByteArray(25) { 0x41 })
            val err = runCatching {
                ExtensionUploadPolicy.prepareInputs(listOf(tooBig), maxBytes = 20L, cacheDir = cache)
            }.exceptionOrNull()
            assertTrue(err is ExtensionUploadTooLargeException)
            assertEquals("big.txt", (err as ExtensionUploadTooLargeException).fileName)
            assertEquals(20L, err.maxBytes)
            assertEquals(0, File(cache, "extension-upload-spool").listFiles()?.size ?: 0)
        } finally {
            cache.deleteRecursively()
        }
    }

    @Test fun decodesWireUploadFieldsOnPlaceAndAction() {
        val place = JsonCodec.decodeFromString(
            ExtensionUiPlace.serializer(),
            """{"extension":"bookshelf","id":"shelf","title":"Books","placement":"nav_page","upload":{"accept":[".epub",".txt"],"max_bytes":209715200,"max_files":10}}""",
        )
        assertEquals(listOf(".epub", ".txt"), place.upload?.accept)
        assertEquals(209715200, place.upload?.maxBytes)
        assertEquals(10, place.upload?.maxFiles)

        val uploadAction = JsonCodec.decodeFromString(ExtensionViewAction.serializer(), """{"id":"import","upload":true}""")
        assertTrue(uploadAction.upload)
        val plainAction = JsonCodec.decodeFromString(ExtensionViewAction.serializer(), """{"id":"refresh"}""")
        assertFalse(plainAction.upload)
    }
}
