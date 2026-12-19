package persona.core.domain.tasks

import org.junit.Assert.*
import org.junit.Test
import persona.core.contracts.generated.TodoCardLink

class TodoCardLinksTest {
    @Test fun everySafeLabelKeepsItsOwnOrderedDestination() {
        val links = listOf(TodoCardLink("Search", "https://example.com/search"), TodoCardLink("API", "https://example.com/api"))
        assertEquals(links, cardLinkTargets(links, "https://example.com/legacy"))
    }

    @Test fun oldHubsAndEmptyListsRetainTheSingleUrl() {
        val expected = listOf(TodoCardLink("example.com", "https://example.com/legacy"))
        assertEquals(expected, cardLinkTargets(null, "https://example.com/legacy"))
        assertEquals(expected, cardLinkTargets(emptyList(), "https://example.com/legacy"))
    }

    @Test fun unsafeStructuredLinksAreDroppedWithoutRevivingAnOldTarget() {
        for (url in listOf("javascript:alert(1)", "file:///tmp/report", "https://user:pass@example.com/report", "https://")) {
            assertTrue(cardLinkTargets(listOf(TodoCardLink("Unsafe", url)), "https://example.com/legacy").isEmpty())
        }
        assertEquals("example.com", cardLinkTargets(listOf(TodoCardLink("  ", "https://example.com/report"))).single().label)
    }
}
