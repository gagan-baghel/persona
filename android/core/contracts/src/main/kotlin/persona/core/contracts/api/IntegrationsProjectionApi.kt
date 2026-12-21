package persona.core.contracts.api

import persona.core.contracts.generated.IntegrationCatalog
import persona.core.contracts.generated.IntegrationCatalogItem
import persona.core.contracts.generated.IntegrationDetail
import persona.core.contracts.generated.IntegrationKind
import persona.core.contracts.generated.IntegrationRef
import persona.core.contracts.generated.IntegrationSourceAvailability
import persona.core.contracts.generated.TaskManagerID

/**
 * Thrown when an integrations projection payload carries a foreign or blank manager identity,
 * negative counts, or does not match the requested resource identity. Callers must show an
 * explicit error and never fall back across managers.
 */
class IntegrationsScopeUnverifiedException(
    message: String = "Assistant integrations projection scope could not be verified",
) : Exception(message)

/**
 * Per-manager assistant integrations projection (`GET /api/v1/assistant/integrations` and
 * `GET /api/v1/assistant/integrations/{kind}/{id}`). Used when a manager advertises
 * `integrations_projection_v1` without `capabilities_catalog_v1`.
 */
interface IntegrationsProjectionApi {
    suspend fun catalog(manager: TaskManagerID): IntegrationCatalog

    suspend fun detail(
        manager: TaskManagerID,
        kind: IntegrationKind,
        id: String,
    ): IntegrationDetail
}

/** Whether this manager advertises the `/api/v1/assistant/integrations` projection endpoint. */
fun HubManager?.supportsIntegrationsProjection(): Boolean = this?.integrationsProjectionV1 == true

/** Whether the exact target manager in [this] roster advertises `integrations_projection_v1`. */
fun ManagerRoster?.supportsIntegrationsProjection(managerId: String): Boolean =
    managerId.isNotBlank() && this?.manager(managerId)?.integrationsProjectionV1 == true

/**
 * Verifies exact manager ownership on every projected item and source availability entry,
 * validates non-negative server counts, and sanitizes invalid subscription alert counts.
 */
fun verifyAndNormalizeIntegrationCatalog(
    catalog: IntegrationCatalog,
    expectedManager: String,
): IntegrationCatalog {
    val owner = expectedManager.trim()
    if (owner.isEmpty()) throw IntegrationsScopeUnverifiedException("Expected manager id is blank")
    val counts = catalog.counts
    if (counts.all < 0 || counts.channels < 0 || counts.data < 0 || counts.tools < 0) {
        throw IntegrationsScopeUnverifiedException("Integration projection counts cannot be negative")
    }
    val verifiedAvailability = verifySourceAvailability(catalog.availability, owner)
    val verifiedItems = catalog.items.map { item -> verifyAndNormalizeItem(item, owner) }
    return catalog.copy(
        items = verifiedItems,
        availability = verifiedAvailability,
    )
}

/**
 * Verifies exact manager ownership on the target item, all sections, and source availability,
 * and confirms the response resolves the requested `(kind, id)` directly or via a section.
 */
fun verifyAndNormalizeIntegrationDetail(
    detail: IntegrationDetail,
    expectedManager: String,
    requestedKind: IntegrationKind,
    requestedId: String,
): IntegrationDetail {
    val owner = expectedManager.trim()
    if (owner.isEmpty()) throw IntegrationsScopeUnverifiedException("Expected manager id is blank")
    val verifiedItem = verifyAndNormalizeItem(detail.item, owner)
    val verifiedAvailability = verifySourceAvailability(detail.availability, owner)
    detail.sections.forEach { section -> verifyIntegrationRef(section.ref, owner) }
    val matchesRequested: (IntegrationRef) -> Boolean = { ref ->
        ref.kind.raw == requestedKind.raw && ref.id.raw == requestedId
    }
    if (!matchesRequested(verifiedItem.ref) && detail.sections.none { matchesRequested(it.ref) }) {
        throw IntegrationsScopeUnverifiedException(
            "Integration detail ${verifiedItem.ref.kind.raw}:${verifiedItem.ref.id.raw} does not match requested ${requestedKind.raw}:$requestedId",
        )
    }
    return detail.copy(
        item = verifiedItem,
        availability = verifiedAvailability,
    )
}

private fun verifyAndNormalizeItem(
    item: IntegrationCatalogItem,
    expectedManager: String,
): IntegrationCatalogItem {
    verifyIntegrationRef(item.ref, expectedManager)
    val sanitizedAlert = item.subscriptionAlert?.takeIf { it.count >= 1 }
    return if (sanitizedAlert === item.subscriptionAlert) item else item.copy(subscriptionAlert = sanitizedAlert)
}

private fun verifySourceAvailability(
    sources: List<IntegrationSourceAvailability>,
    expectedManager: String,
): List<IntegrationSourceAvailability> {
    sources.forEach { entry ->
        entry.ref?.let { ref -> verifyIntegrationRef(ref, expectedManager) }
    }
    return sources
}

private fun verifyIntegrationRef(ref: IntegrationRef, expectedManager: String) {
    val actualManager = ref.manager.raw.trim()
    if (actualManager.isEmpty() || actualManager != expectedManager) {
        throw IntegrationsScopeUnverifiedException(
            "Integration ref owned by '$actualManager', expected '$expectedManager'",
        )
    }
    if (ref.kind.raw.isBlank() || ref.id.raw.isBlank()) {
        throw IntegrationsScopeUnverifiedException("Integration ref is missing kind or id")
    }
}
