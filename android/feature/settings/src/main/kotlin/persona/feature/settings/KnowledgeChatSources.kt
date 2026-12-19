package persona.feature.settings

import persona.core.contracts.api.HubConnector
import persona.core.contracts.api.KnowledgeSelectionSources

/**
 * The chat sources the Add-chat picker lists (K2b of #16266), the Android counterpart of the web
 * `selectChatSources`. The manager advertisement from `GET /api/v1/kb/selection/sources` is
 * authoritative when present: it names exactly the connectors whose older chat history the importer
 * can read, and `available=false` empties the list so the picker says the import is unavailable
 * instead of guessing. A null advertisement means an older hub (the route 404s) or a failed read;
 * the picker then keeps today's rule: connectors owned by the current assistant that declare the
 * `history` capability.
 */
internal fun selectKnowledgeChatSources(
    connectors: List<HubConnector>,
    ownsManager: (String?) -> Boolean,
    advertised: KnowledgeSelectionSources?,
): List<HubConnector> {
    val owned = connectors.filter { ownsManager(it.manager) }
    if (advertised == null) {
        return owned.filter { it.capabilities?.contains("history") == true }
    }
    if (!advertised.available) return emptyList()
    val ids = advertised.sources.mapTo(HashSet()) { it.id }
    return owned.filter { it.id in ids }
}
