package persona.core.contracts.api

import persona.core.contracts.ClientLanguage
import persona.core.contracts.generated.CapabilityCatalog
import persona.core.contracts.generated.CapabilityCatalogItem
import persona.core.contracts.generated.CapabilityDetail
import persona.core.contracts.generated.CapabilityRef
import persona.core.contracts.generated.IntegrationCategoryID
import persona.core.contracts.generated.IntegrationCategoryMeta
import persona.core.contracts.generated.TaskManagerID

/**
 * Thrown when a capability catalog or detail payload carries a foreign or blank manager identity
 * or does not match the requested resource identity. Callers must present an explicit error and
 * must never fall back across managers.
 */
class CapabilityScopeUnverifiedException(
    message: String = "Assistant capability scope could not be verified",
) : Exception(message)

/**
 * Per-manager unified capabilities catalog (`GET /api/v1/assistant/capabilities` and
 * `GET /api/v1/assistant/capabilities/{kind}/{id}`). Every read names the target manager explicitly
 * and sends the caller's language so category labels and lifecycle hints match the UI locale.
 */
interface CapabilitiesCatalogApi {
    suspend fun catalog(
        manager: TaskManagerID,
        lang: String = ClientLanguage.tag,
    ): CapabilityCatalog

    suspend fun detail(
        manager: TaskManagerID,
        kind: String,
        id: String,
        lang: String = ClientLanguage.tag,
    ): CapabilityDetail
}

/** Whether this manager advertises the pure `/api/v1/assistant/capabilities` endpoint. */
fun HubManager?.supportsCapabilitiesCatalog(): Boolean = this?.capabilitiesCatalogV1 == true

/** Whether the exact target manager in [this] roster advertises `capabilities_catalog_v1`. */
fun ManagerRoster?.supportsCapabilitiesCatalog(managerId: String): Boolean =
    managerId.isNotBlank() && this?.manager(managerId)?.capabilitiesCatalogV1 == true

/**
 * Verifies exact manager ownership on every item and normalizes category ordering and deduplication.
 * Unknown `kind`, `origin`, `tier`, `state`, `reason`, `relationship_issue`, and custom category slugs
 * are preserved verbatim by the generated wire types.
 */
fun verifyAndNormalizeCapabilityCatalog(
    catalog: CapabilityCatalog,
    expectedManager: String,
): CapabilityCatalog {
    val owner = expectedManager.trim()
    if (owner.isEmpty()) throw CapabilityScopeUnverifiedException("Expected manager id is blank")
    val normalizedItems = catalog.items.map { item -> normalizeAndVerifyItem(item, owner) }
    val seenCategories = LinkedHashSet<IntegrationCategoryID>()
    val normalizedCategories = catalog.categories
        .filter { cat ->
            cat.id.raw.isNotBlank() &&
                cat.label.isNotBlank() &&
                cat.count >= 0 &&
                seenCategories.add(cat.id)
        }
        .sortedBy(IntegrationCategoryMeta::order)
    val total = if (catalog.total >= 0) catalog.total else normalizedItems.size
    return catalog.copy(
        categories = normalizedCategories,
        items = normalizedItems,
        total = total,
    )
}

/**
 * Verifies exact manager ownership on the target item and every section, plus target identity match.
 */
fun verifyAndNormalizeCapabilityDetail(
    detail: CapabilityDetail,
    expectedManager: String,
    requestedKind: String,
    requestedId: String,
): CapabilityDetail {
    val owner = expectedManager.trim()
    if (owner.isEmpty()) throw CapabilityScopeUnverifiedException("Expected manager id is blank")
    val item = normalizeAndVerifyItem(detail.item, owner)
    detail.sections.forEach { section -> verifyRef(section.ref, owner) }
    val matchesTarget: (CapabilityRef) -> Boolean = { ref ->
        ref.kind.raw == requestedKind && ref.id.raw == requestedId
    }
    if (!matchesTarget(item.ref) && detail.sections.none { matchesTarget(it.ref) }) {
        throw CapabilityScopeUnverifiedException(
            "Capability detail ${item.ref.kind.raw}:${item.ref.id.raw} does not match requested $requestedKind:$requestedId",
        )
    }
    return detail.copy(item = item)
}

private fun normalizeAndVerifyItem(item: CapabilityCatalogItem, expectedManager: String): CapabilityCatalogItem {
    verifyRef(item.ref, expectedManager)
    val dedupedCategories = LinkedHashSet<IntegrationCategoryID>()
    for (category in item.categories) {
        if (category.raw.isNotBlank()) dedupedCategories.add(category)
    }
    return item.copy(categories = dedupedCategories.toList())
}

private fun verifyRef(ref: CapabilityRef, expectedManager: String) {
    val actualManager = ref.manager.raw.trim()
    if (actualManager.isEmpty() || actualManager != expectedManager) {
        throw CapabilityScopeUnverifiedException(
            "Capability ref owned by '$actualManager', expected '$expectedManager'",
        )
    }
    if (ref.kind.raw.isBlank() || ref.id.raw.isBlank()) {
        throw CapabilityScopeUnverifiedException("Capability ref is missing kind or id")
    }
}
