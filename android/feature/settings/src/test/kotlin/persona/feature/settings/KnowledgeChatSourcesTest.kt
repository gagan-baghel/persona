package persona.feature.settings

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.HubConnector
import persona.core.contracts.api.KnowledgeSelectionSource
import persona.core.contracts.api.KnowledgeSelectionSources

class KnowledgeChatSourcesTest {
    private val connectors = listOf(
        HubConnector(id = "chat", name = "Chat", manager = "assistant", capabilities = listOf("history", "archive")),
        HubConnector(id = "anchors", name = "Anchors", manager = "assistant", capabilities = listOf("history", "history_anchors")),
        HubConnector(id = "archive-only", name = "Archive only", manager = "assistant", capabilities = listOf("archive")),
        HubConnector(id = "other-manager", name = "Other", manager = "m-work", capabilities = listOf("history")),
        HubConnector(id = "unstamped", name = "Unstamped", capabilities = listOf("history")),
    )

    private val ownsAssistant: (String?) -> Boolean = { it == null || it == "assistant" }
    private val ownsMWork: (String?) -> Boolean = { it == "m-work" }

    @Test fun noAdvertisementKeepsTheHistoryCapabilityFilterAndManagerOwnership() {
        val got = selectKnowledgeChatSources(connectors, ownsAssistant, null).map { it.id }
        assertEquals(listOf("chat", "anchors", "unstamped"), got)
        assertEquals(listOf("other-manager"), selectKnowledgeChatSources(connectors, ownsMWork, null).map { it.id })
    }

    @Test fun advertisementIsAuthoritativeOverTheCapabilityFlag() {
        val advertised = KnowledgeSelectionSources(
            available = true,
            sources = listOf(KnowledgeSelectionSource("chat"), KnowledgeSelectionSource("archive-only")),
        )
        val got = selectKnowledgeChatSources(connectors, ownsAssistant, advertised).map { it.id }
        // archive-only lacks the history capability but the manager advertises it; the other-manager
        // and unstamped rows are excluded by ownership/advertisement.
        assertEquals(listOf("chat", "archive-only"), got)
    }

    @Test fun unavailableAdvertisementEmptiesTheList() {
        val advertised = KnowledgeSelectionSources(available = false, reason = "history_unavailable")
        assertTrue(selectKnowledgeChatSources(connectors, ownsAssistant, advertised).isEmpty())
    }

    @Test fun advertisedIdWithoutARosterRowIsNotListed() {
        val advertised = KnowledgeSelectionSources(
            available = true,
            sources = listOf(KnowledgeSelectionSource("ghost"), KnowledgeSelectionSource("chat")),
        )
        assertEquals(listOf("chat"), selectKnowledgeChatSources(connectors, ownsAssistant, advertised).map { it.id })
    }
}
