package persona.core.contracts.api

import java.net.URI
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

/**
 * Standalone Hub operations contract for Settings › Hub:
 * 1. Hub backup discovery, read-only scope/snapshot explorer, backup settings, and controlled program restore
 *    (`/api/v1/hub/update/backups*`, `/api/v1/hub/update/backup-scope`, `/api/v1/hub/update/settings`).
 * 2. Per-assistant extension download mirrors (`/api/v1/extensions/-/market-settings`).
 */
interface HubOpsApi {
    /** `GET /api/v1/hub/update/backups`. */
    suspend fun listBackups(): List<HubUpdateBackup>

    /** `GET /api/v1/hub/update/backup-scope` (optional `?path=`). */
    suspend fun backupScope(path: String? = null): HubBackupScopeResponse

    /** `GET /api/v1/hub/update/backups/{id}/entries` (optional `?path=`). */
    suspend fun backupEntries(id: String, path: String? = null): HubBackupEntriesResponse

    /** `POST /api/v1/hub/update/backups/{id}/apply`. */
    suspend fun applyBackup(id: String): HubUpdateStatus

    /** `PUT /api/v1/hub/update/settings` for development backup folder and retention count. */
    suspend fun saveBackupSettings(directory: String? = null, retain: Int? = null): HubUpdateStatus

    /** `GET /api/v1/extensions/-/market-settings?manager={manager}` with `X-Persona-Manager`. */
    suspend fun getExtensionMarketSettings(manager: String): ExtensionMarketSettings

    /** `PUT /api/v1/extensions/-/market-settings?manager={manager}` with `X-Persona-Manager`. */
    suspend fun setExtensionMarketSettings(manager: String, settings: ExtensionMarketSettings): ExtensionMarketSettings
}

/** One saved development backup snapshot (`GET /api/v1/hub/update/backups`). */
@Serializable
data class HubUpdateBackup(
    val id: String = "",
    val version: String = "",
    val build: Long = 0,
    val commit: String = "",
    @SerialName("updated_at") val updatedAt: String = "",
    @SerialName("created_at") val createdAt: String = "",
)

/** One breadcrumb segment in a backup scope or snapshot directory listing. */
@Serializable
data class HubBackupBreadcrumb(
    val name: String = "",
    val path: String = "",
)

/** One entry in the live declared backup scope or inside a saved snapshot. */
@Serializable
data class HubBackupBrowseEntry(
    val name: String = "",
    /** Logical path returned by the hub. Pass it back unchanged to open a directory. */
    val path: String = "",
    /** dir | file | symlink | program | database */
    val kind: String = "file",
    val size: Long? = null,
    @SerialName("file_count") val fileCount: Long? = null,
    val included: Boolean = false,
    @SerialName("hub_version_coupled") val hubVersionCoupled: Boolean = false,
    /** programs | databases | config | state | excluded */
    val category: String = "",
    @SerialName("purpose_key") val purposeKey: String = "",
    /** English fallback for the policy explanation identified by [purposeKey]. */
    val purpose: String = "",
    @SerialName("has_children") val hasChildren: Boolean = false,
    @SerialName("has_nested_exclusions") val hasNestedExclusions: Boolean = false,
)

/** Response from `GET /api/v1/hub/update/backup-scope`. */
@Serializable
data class HubBackupScopeResponse(
    val path: String = "",
    val parent: String = "",
    val breadcrumbs: List<HubBackupBreadcrumb> = emptyList(),
    val entries: List<HubBackupBrowseEntry> = emptyList(),
    @SerialName("policy_version") val policyVersion: Int = 1,
)

/** Backup metadata returned by `GET /api/v1/hub/update/backups/{id}/entries`. */
@Serializable
data class HubBackupSnapshotMeta(
    val id: String = "",
    val version: String = "",
    val build: Long = 0,
    val commit: String = "",
    @SerialName("updated_at") val updatedAt: String = "",
    @SerialName("created_at") val createdAt: String = "",
    @SerialName("policy_version") val policyVersion: Int? = null,
)

/** Response from `GET /api/v1/hub/update/backups/{id}/entries`. */
@Serializable
data class HubBackupEntriesResponse(
    val path: String = "",
    val parent: String = "",
    val breadcrumbs: List<HubBackupBreadcrumb> = emptyList(),
    val entries: List<HubBackupBrowseEntry> = emptyList(),
    val backup: HubBackupSnapshotMeta = HubBackupSnapshotMeta(),
)

/** Per-assistant extension download mirror preferences (`GET`/`PUT /api/v1/extensions/-/market-settings`). */
@Serializable
data class ExtensionMarketSettings(
    @SerialName("registry_mirror") val registryMirror: String = "",
    @SerialName("catalog_mirror") val catalogMirror: String = "",
)

/** Maximum mirror URL length enforced by `server/internal/extension/market_mirrors.go`. */
const val MAX_EXTENSION_MIRROR_URL_LENGTH = 2048

/**
 * Validates an extension download mirror URL matching `web/src/lib/extension-market-settings.ts`
 * (`validMirrorURL`) and `server/internal/extension/market_mirrors.go` (`ValidateMarketMirrors`).
 *
 * Empty strings are valid and explicitly clear the mirror. Non-empty URLs must be `https://`,
 * at most 2048 chars, with a non-empty host and no userinfo, query, fragment, percent-encoding,
 * or uncleaned path segments.
 */
fun validExtensionMirrorUrl(value: String): Boolean {
    if (value.isEmpty()) return true
    if (value.length > MAX_EXTENSION_MIRROR_URL_LENGTH) return false
    if (!value.startsWith("https://", ignoreCase = true)) return false
    val uri = runCatching { URI(value) }.getOrNull() ?: return false
    if (!"https".equals(uri.scheme, ignoreCase = true)) return false
    if (uri.isOpaque) return false
    if (uri.host.isNullOrBlank()) return false
    if (uri.rawUserInfo != null || uri.rawQuery != null || uri.rawFragment != null) return false
    val rawPath = uri.rawPath.orEmpty()
    if ('%' in rawPath) return false
    if (rawPath.isNotEmpty() && rawPath != "/") {
        val trimmed = rawPath.trimEnd('/')
        if (trimmed.contains("//") || trimmed.split('/').any { it == "." || it == ".." }) {
            return false
        }
    }
    return true
}
