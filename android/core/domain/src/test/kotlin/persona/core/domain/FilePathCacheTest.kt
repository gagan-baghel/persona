package persona.core.domain

import org.junit.Assert.assertEquals
import org.junit.Test

class FilePathCacheTest {
    @Test fun veryLongSourceTextIsNotRetained() {
        var scans = 0
        val cache = FilePathCache(maxTextChars = 4, maxTotalChars = 100) {
            scans++
            emptyList()
        }
        cache.find("12345")
        cache.find("12345")
        assertEquals(2, scans)
    }

    @Test fun totalCharactersEvictTheLeastRecentlyUsedSource() {
        var scans = 0
        val cache = FilePathCache(maxTextChars = 10, maxTotalChars = 10) {
            scans++
            emptyList()
        }
        cache.find("aaaaa")
        cache.find("bbbbb")
        cache.find("cc") // 12 chars: evict aaaaa, leaving bbbbb + cc.
        cache.find("bbbbb")
        assertEquals(3, scans)

        cache.find("aaaaa")
        assertEquals(4, scans)
    }
}
