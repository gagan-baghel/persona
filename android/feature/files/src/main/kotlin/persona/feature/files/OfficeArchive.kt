package persona.feature.files

import java.io.File
import java.io.InputStream
import java.util.zip.ZipException
import java.util.zip.ZipFile

internal class OfficeArchive(private val zip: ZipFile, private val budget: Xlsx.WorkbookBudget) {
    private var selected = 0
    private var remaining = budget.maxInflatedBytes

    init { if (zip.size() > budget.maxArchiveEntries) tooLarge() }

    fun <T> part(path: String, read: (InputStream) -> T): T? {
        val entry = zip.getEntry(path)?.takeUnless { it.isDirectory } ?: return null
        val limit = minOf(budget.maxEntryBytes, remaining)
        if (++selected > budget.maxSelectedEntries || entry.size > limit) tooLarge()
        val stream = zip.getInputStream(entry)
        var consumed = 0L
        val limited = object : InputStream() {
            override fun read(): Int = stream.read().also {
                if (it >= 0 && ++consumed > limit) tooLarge()
            }

            override fun read(bytes: ByteArray, offset: Int, length: Int): Int {
                val count = stream.read(bytes, offset, minOf(length.toLong(), limit - consumed + 1).toInt())
                if (count > 0) consumed += count
                if (consumed > limit) tooLarge()
                return count
            }
        }
        return stream.use {
            val result = read(limited)
            if (consumed > limit) tooLarge()
            remaining -= maxOf(entry.size, consumed)
            result
        }
    }

    fun parts(folder: String): Map<String, ByteArray> = buildMap {
        for (entry in zip.entries()) {
            val path = entry.name
            if (path.startsWith(folder) && (path.endsWith(".xml") || path.endsWith(".rels"))) {
                part(path) { put(path, it.readBytes()) }
            }
        }
    }

    companion object {
        private fun tooLarge(): Nothing = throw SheetFailure(R.string.files_sheet_too_big)

        fun <T> open(file: File, budget: Xlsx.WorkbookBudget, read: (OfficeArchive) -> T): T {
            if (file.length() > MaxDocumentBytes) tooLarge()
            return try {
                ZipFile(file).use { read(OfficeArchive(it, budget)) }
            } catch (_: ZipException) {
                throw SheetFailure(R.string.files_sheet_not_xlsx)
            }
        }

        fun <T> fromStream(input: InputStream, maxBytes: Long, read: (File) -> T): T {
            val temp = File.createTempFile("persona-office-", ".zip")
            try {
                temp.outputStream().use { output ->
                    val buffer = ByteArray(32 * 1024)
                    var remaining = maxBytes
                    while (true) {
                        val count = input.read(buffer, 0, minOf(buffer.size.toLong(), remaining + 1).toInt())
                        if (count < 0) break
                        if (count > remaining) tooLarge()
                        output.write(buffer, 0, count)
                        remaining -= count
                    }
                }
                return read(temp)
            } finally {
                temp.delete()
            }
        }
    }
}
