package persona.core.hub

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.withContext
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.RequestBody.Companion.toRequestBody
import persona.core.contracts.api.NavigationFetchResult
import persona.core.contracts.api.NavigationPreferencesApi
import persona.core.contracts.api.NavigationSaveResult
import persona.core.contracts.api.NavigationWire
import persona.core.contracts.api.OverviewEntry
import persona.core.contracts.api.OverviewFetchResult
import persona.core.contracts.api.OverviewNavigationApi
import persona.core.contracts.api.OverviewNavigationWire
import persona.core.contracts.api.OverviewSaveResult
import persona.core.contracts.api.RequestManager
import persona.core.contracts.api.SidebarPrefs
import persona.core.contracts.api.canEditSidebarVisibility

/**
 * Hub HTTP transport for `GET`/`PUT /api/v1/navigation` (default manager, docs/protocol/protocol.md "Navigation").
 * Older hubs without the route (404/405) return Unsupported, and read-only devices (403) return ReadOnly without
 * breaking the session.
 */
class HttpNavigationApi(
    private val connection: OkHttpHubConnection,
    private val isCurrent: () -> Boolean = { true },
) : NavigationPreferencesApi, OverviewNavigationApi {

    override suspend fun readNavigation(): NavigationFetchResult = withContext(RequestManager("")) {
        if (!isCurrent()) throw CancellationException("Pairing changed")
        try {
            val raw = connection.request(PATH, "GET").use { response ->
                if (!isCurrent()) throw CancellationException("Pairing changed")
                response.body?.string().orEmpty()
            }
            val record = NavigationWire.decode(raw)
            NavigationFetchResult.Loaded(record.pages, record.sidebarOmitted)
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (failure: HubFailure) {
            if (failure.status == 404 || failure.status == 405) NavigationFetchResult.Unsupported
            else throw failure
        }
    }

    override suspend fun putSidebarPages(pages: SidebarPrefs): NavigationSaveResult =
        writeNavigation("PUT", NavigationWire.encodePagesUpdate(pages), pages)

    override suspend fun patchSidebarVisibility(page: String, omitted: Boolean): NavigationSaveResult {
        if (connection.currentHello.value?.hello?.canEditSidebarVisibility() != true) return NavigationSaveResult.Unsupported
        return writeNavigation("PATCH", NavigationWire.encodeSidebarVisibility(page, omitted), null)
    }

    private suspend fun writeNavigation(method: String, payload: String, pages: SidebarPrefs?) = withContext(RequestManager("")) {
        if (!isCurrent()) throw CancellationException("Pairing changed")
        try {
            val raw = connection.request(PATH, method, payload.toRequestBody(JsonMediaType)).use { response ->
                if (!isCurrent()) throw CancellationException("Pairing changed")
                response.body?.string().orEmpty()
            }
            val record = NavigationWire.decode(raw)
            NavigationSaveResult.Saved(record.pages ?: pages, record.sidebarOmitted)
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (failure: HubFailure) {
            when {
                failure.status == 404 || failure.status == 405 -> NavigationSaveResult.Unsupported
                failure.status == 403 || failure.code == "forbidden" -> NavigationSaveResult.ReadOnly
                else -> throw failure
            }
        }
    }

    override suspend fun readOverviewNavigation(): OverviewFetchResult = withContext(RequestManager("")) {
        if (!isCurrent()) throw CancellationException("Pairing changed")
        try {
            val raw = connection.request(PATH, "GET").use { response ->
                if (!isCurrent()) throw CancellationException("Pairing changed")
                response.body?.string().orEmpty()
            }
            OverviewFetchResult.Loaded(OverviewNavigationWire.decodeNavigationResponse(raw))
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (failure: HubFailure) {
            if (failure.status == 404 || failure.status == 405) OverviewFetchResult.Unsupported
            else throw failure
        }
    }

    override suspend fun putOverview(entries: List<OverviewEntry>): OverviewSaveResult = withContext(RequestManager("")) {
        if (!isCurrent()) throw CancellationException("Pairing changed")
        val payload = OverviewNavigationWire.encodeOverviewUpdate(entries)
        try {
            val raw = connection.request(PATH, "PUT", payload.toRequestBody(JsonMediaType)).use { response ->
                if (!isCurrent()) throw CancellationException("Pairing changed")
                response.body?.string().orEmpty()
            }
            OverviewSaveResult.Saved(OverviewNavigationWire.decodeNavigationResponse(raw))
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (failure: HubFailure) {
            val detail = listOfNotNull(failure.message, failure.detail, failure.original, failure.body).joinToString(" ")
            when {
                failure.status == 404 || failure.status == 405 -> OverviewSaveResult.Unsupported
                failure.status == 403 || failure.code == "forbidden" -> OverviewSaveResult.ReadOnly
                failure.status == 400 && isPreOverviewRefusal(detail) -> OverviewSaveResult.Unsupported
                failure.status == 400 && isPreSectionsRefusal(detail) -> OverviewSaveResult.SectionsUnsupported
                else -> throw failure
            }
        }
    }

    private companion object {
        const val PATH = "/api/v1/navigation"
        val JsonMediaType = "application/json".toMediaType()

        fun isPreOverviewRefusal(detail: String): Boolean =
            detail.contains("start is required", ignoreCase = true) ||
                detail.contains("start or pages is required", ignoreCase = true)

        fun isPreSectionsRefusal(detail: String): Boolean =
            detail.contains("is not an extension's card", ignoreCase = true)
    }
}
