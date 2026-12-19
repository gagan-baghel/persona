package persona.feature.files

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.MAX_TEXT_EDIT_BYTES
import persona.core.contracts.api.SessionFileContent

class FileTextEditEngineTest {
    @Test fun fileEditProblemEnforcesTextWholeAndOneMegabyteLimits() {
        assertEquals(FileEditProblem.NotText, fileEditProblem(null))
        assertEquals(FileEditProblem.NotText, fileEditProblem(SessionFileContent("/w/dir", "dir", isDir = true)))
        assertEquals(
            FileEditProblem.NotText,
            fileEditProblem(SessionFileContent("/w/photo.png", "photo.png", size = 512, mime = "image/png", stream = true)),
        )
        assertNull(fileEditProblem(SessionFileContent("/w/empty.txt", "empty.txt", size = 0, text = null)))
        assertNull(fileEditProblem(SessionFileContent("/w/ok.txt", "ok.txt", size = MAX_TEXT_EDIT_BYTES, text = "ok")))
        assertEquals(
            FileEditProblem.TooLarge,
            fileEditProblem(SessionFileContent("/w/big.txt", "big.txt", size = MAX_TEXT_EDIT_BYTES + 1, text = "x")),
        )
        assertEquals(
            FileEditProblem.Partial,
            fileEditProblem(SessionFileContent("/w/part.txt", "part.txt", size = 2048, text = "part", truncated = true)),
        )
    }

    @Test fun prepareAndRestorePreserveCrlfBomAndMixedEndings() {
        val lf = prepareEditText("a\nb\n")
        assertFalse(lf.format.crlf)
        assertFalse(lf.format.bom)
        assertEquals("a\nb\n", lf.body)
        assertEquals("a\nc\n", restoreFileText("a\nc\n", lf.format))

        val crlfBom = prepareEditText("\uFEFFline1\r\nline2\r\n")
        assertTrue(crlfBom.format.crlf)
        assertTrue(crlfBom.format.bom)
        assertEquals("line1\nline2\n", crlfBom.body)
        assertEquals("\uFEFFline1\r\nline3\r\n", restoreFileText("line1\nline3\n", crlfBom.format))

        // Mixed endings stay untouched so we never rewrite a file's intentional CRs silently.
        val mixed = prepareEditText("a\r\nb\nc")
        assertFalse(mixed.format.crlf)
        assertEquals("a\r\nb\nc", mixed.body)
        assertEquals("a\r\nb\nc", restoreFileText(mixed.body, mixed.format))
    }

    @Test fun sha256HexMatchesStandardUtf8Digests() {
        assertEquals(
            "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
            sha256Hex(""),
        )
        assertEquals(
            "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824",
            sha256Hex("hello"),
        )
    }

    @Test fun copyNameIncrementsBeforeLastExtension() {
        assertEquals("notes 2.txt", copyName("notes.txt", 2))
        assertEquals("archive.tar 3.gz", copyName("archive.tar.gz", 3))
        assertEquals("Makefile 2", copyName("Makefile", 2))
        assertEquals(".gitignore 2", copyName(".gitignore", 2))
    }

    @Test fun nameProblemRejectsEmptyDotsSlashAndBackslash() {
        assertEquals(NameProblem.Empty, nameProblem("   "))
        assertEquals(NameProblem.Dots, nameProblem("."))
        assertEquals(NameProblem.Dots, nameProblem(".."))
        assertEquals(NameProblem.Slash, nameProblem("a/b"))
        assertEquals(NameProblem.Slash, nameProblem("a\\b"))
        assertEquals(NameProblem.Slash, nameProblem("a\u0000b"))
        assertNull(nameProblem("notes.md"))
    }

    @Test fun undoHistoryTracksAndRewindsChanges() {
        val history = UndoHistory("v0", maxDepth = 3)
        assertFalse(history.canUndo)
        history.record("v0")
        assertFalse(history.canUndo)
        history.record("v1")
        history.record("v2")
        history.record("v3")
        history.record("v4") // evicts v0
        assertTrue(history.canUndo)
        assertEquals("v3", history.undo())
        assertEquals("v2", history.undo())
        assertEquals("v1", history.undo())
        assertFalse(history.canUndo)
        assertNull(history.undo())
    }

    @Test fun textSearchEngineFindsAndReplacesAccurately() {
        val sample = "Foo bar foo BAZ foo"
        assertEquals(listOf(0..2, 8..10, 16..18), TextSearchEngine.findMatches(sample, "foo", matchCase = false))
        assertEquals(listOf(8..10, 16..18), TextSearchEngine.findMatches(sample, "foo", matchCase = true))
        assertTrue(TextSearchEngine.findMatches(sample, "", matchCase = false).isEmpty())

        val (single, cursor) = TextSearchEngine.replaceOne(sample, 8..10, "qux")
        assertEquals("Foo bar qux BAZ foo", single)
        assertEquals(11, cursor)

        val (all, count) = TextSearchEngine.replaceAll(sample, "foo", "qux", matchCase = false)
        assertEquals(3, count)
        assertEquals("qux bar qux BAZ qux", all)
    }
}
