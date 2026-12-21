package persona.feature.assistant.settings

import android.content.res.Resources
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import persona.core.contracts.api.AssistantManagement
import persona.core.contracts.api.CapabilityForbiddenException
import persona.core.contracts.api.CapabilityPin
import persona.core.contracts.api.CapabilityPinMode
import persona.core.contracts.api.CapabilityPinScene
import persona.core.contracts.api.CapabilityPinUpdate
import persona.core.contracts.api.CapabilityPinning
import persona.core.contracts.api.CapabilityScene
import persona.core.contracts.api.CapabilitySensitiveLockedException
import persona.core.contracts.api.CapabilityUnsupportedException
import persona.core.contracts.api.CapabilityUsage
import persona.core.contracts.api.CapabilityUsageEntry
import persona.core.contracts.api.CapabilityUsageKind
import persona.core.contracts.api.CapabilityWindow
import persona.core.contracts.api.CustomMcpFormInput
import persona.core.contracts.api.ManagedMcpServer
import persona.core.contracts.api.ManagedMcpServers
import persona.core.contracts.api.McpServerUpdate
import persona.core.contracts.api.McpTransport
import persona.core.contracts.api.ToolSurfaceConflictException
import persona.core.contracts.api.ToolSurfaceMode
import persona.core.contracts.api.ToolSurfaceStatus
import persona.core.contracts.api.ToolVisibilityPolicies
import persona.core.contracts.api.applyToolVisibilityToggle
import persona.core.contracts.api.buildPinUpdatePayload
import persona.core.contracts.api.isValidMcpEnvKey
import persona.core.contracts.api.isValidMcpHttpUrl
import persona.core.contracts.api.isValidMcpServerName
import persona.feature.assistant.R

/** Narrow capabilities API surface over [AssistantManagement] so controller logic is cleanly testable. */
internal interface SkillsCapabilitiesApi {
    suspend fun capabilityUsage(window: CapabilityWindow, scene: CapabilityScene): CapabilityUsage =
        throw CapabilityUnsupportedException()

    suspend fun capabilityPinning(): CapabilityPinning = throw CapabilityUnsupportedException()

    suspend fun updateCapabilityPinning(update: CapabilityPinUpdate): CapabilityPinning =
        throw CapabilityUnsupportedException()

    suspend fun toolVisibility(): ToolVisibilityPolicies = throw CapabilityUnsupportedException()

    suspend fun updateToolVisibility(policies: ToolVisibilityPolicies): ToolVisibilityPolicies =
        throw CapabilityUnsupportedException()

    suspend fun toolSurface(): ToolSurfaceStatus = throw CapabilityUnsupportedException()

    suspend fun updateToolSurface(mode: ToolSurfaceMode, expectedMode: ToolSurfaceMode): ToolSurfaceStatus =
        throw CapabilityUnsupportedException()

    suspend fun managedMcpServers(): ManagedMcpServers = throw CapabilityUnsupportedException()

    suspend fun updateManagedMcpServer(update: McpServerUpdate): ManagedMcpServers =
        throw CapabilityUnsupportedException()
}

internal fun AssistantManagement.skillsCapabilitiesApi(): SkillsCapabilitiesApi {
    val management = this
    return object : SkillsCapabilitiesApi {
        override suspend fun capabilityUsage(window: CapabilityWindow, scene: CapabilityScene) =
            management.capabilityUsage(window, scene)

        override suspend fun capabilityPinning() = management.capabilityPinning()

        override suspend fun updateCapabilityPinning(update: CapabilityPinUpdate) =
            management.updateCapabilityPinning(update)

        override suspend fun toolVisibility() = management.toolVisibility()

        override suspend fun updateToolVisibility(policies: ToolVisibilityPolicies) =
            management.updateToolVisibility(policies)

        override suspend fun toolSurface() = management.toolSurface()

        override suspend fun updateToolSurface(mode: ToolSurfaceMode, expectedMode: ToolSurfaceMode) =
            management.updateToolSurface(mode, expectedMode)

        override suspend fun managedMcpServers() = management.managedMcpServers()

        override suspend fun updateManagedMcpServer(update: McpServerUpdate) =
            management.updateManagedMcpServer(update)
    }
}

internal sealed class CustomMcpFormError {
    data object InvalidName : CustomMcpFormError()
    data object MissingCommand : CustomMcpFormError()
    data object InvalidUrl : CustomMcpFormError()
    data class InvalidEnvKey(val key: String) : CustomMcpFormError()

    fun resolve(resources: Resources): String = when (this) {
        InvalidName -> resources.getString(R.string.assistant_cap_mcp_err_name)
        MissingCommand -> resources.getString(R.string.assistant_cap_mcp_err_command)
        InvalidUrl -> resources.getString(R.string.assistant_cap_mcp_err_url)
        is InvalidEnvKey -> resources.getString(R.string.assistant_cap_mcp_err_env_key, key.ifBlank { "(empty)" })
    }
}

/** Validates custom MCP create/edit inputs against the exact server rules before submitting. */
internal fun validateCustomMcpForm(
    input: CustomMcpFormInput,
    existing: ManagedMcpServer? = null,
): CustomMcpFormError? {
    val isEdit = existing != null
    val trimmedName = (existing?.name ?: input.name).trim()
    if (!isEdit && !isValidMcpServerName(trimmedName)) {
        return CustomMcpFormError.InvalidName
    }
    val transportChanged = existing != null && existing.transport != input.transport
    if (input.transport == McpTransport.STDIO) {
        if ((!isEdit || transportChanged) && input.command.trim().isEmpty()) {
            return CustomMcpFormError.MissingCommand
        }
        for (row in input.envEntries) {
            val k = row.key.trim()
            if (k.isEmpty() && row.value.isEmpty()) continue
            if (!isValidMcpEnvKey(k)) {
                return CustomMcpFormError.InvalidEnvKey(k)
            }
        }
    } else if (input.transport == McpTransport.HTTP) {
        val url = input.url.trim()
        if ((!isEdit || transportChanged) && url.isEmpty()) {
            return CustomMcpFormError.InvalidUrl
        }
        if (url.isNotEmpty() && !isValidMcpHttpUrl(url)) {
            return CustomMcpFormError.InvalidUrl
        }
    } else {
        return CustomMcpFormError.InvalidName
    }
    return null
}

internal data class SkillsCapabilitiesUiState(
    val manager: String = "",
    val window: CapabilityWindow = CapabilityWindow.DAYS_7,
    val scene: CapabilityScene = CapabilityScene.MAIN,
    val usage: CapabilityUsage? = null,
    val overrides: List<CapabilityPin> = emptyList(),
    val usageLoading: Boolean = false,
    val usageError: String? = null,
    val usageUnsupported: Boolean = false,
    val usageForbidden: Boolean = false,
    val toolSurface: ToolSurfaceStatus? = null,
    val surfaceLoading: Boolean = false,
    val surfaceSaving: Boolean = false,
    val surfaceError: String? = null,
    val surfaceUnsupported: Boolean = false,
    val surfaceForbidden: Boolean = false,
    val mcpServers: ManagedMcpServers? = null,
    val mcpLoading: Boolean = false,
    val mcpError: String? = null,
    val mcpUnsupported: Boolean = false,
    val mcpForbidden: Boolean = false,
    val busyKey: String? = null,
    val resetting: Boolean = false,
    val notice: SettingsNotice? = null,
) {
    val isReadOnly: Boolean get() = scene.isReadOnly

    /** True when the connected hub does not expose any of the new capability endpoints (legacy hub). */
    val isLegacyHub: Boolean
        get() = usageUnsupported && mcpUnsupported && surfaceUnsupported

    val toolEntries: List<CapabilityUsageEntry>
        get() = usage?.items.orEmpty().filter { it.kind == CapabilityUsageKind.TOOL }

    val mcpUsageByName: Map<String, CapabilityUsageEntry>
        get() = usage?.items.orEmpty()
            .filter { it.kind == CapabilityUsageKind.MCP_SERVER }
            .associateBy(CapabilityUsageEntry::name)

    val overrideCount: Int
        get() {
            if (overrides.isNotEmpty()) return overrides.size
            return usage?.items.orEmpty().count {
                it.pinOverride != CapabilityPinMode.DEFAULT && it.pinOverride != CapabilityPinMode.UNKNOWN
            }
        }
}

/**
 * State controller for Settings › Skills capabilities management:
 * - Guards concurrent assistant/scene/window switches with monotonic generations so stale replies never overwrite.
 * - Handles optimistic-lock 409 conflicts on Tool Surface by reloading latest status + usage and notifying the user.
 * - Rejects pinning `sensitive_locked` tools locally and on server 422.
 * - Degrades cleanly on older hubs (404 / 405 / 501) without crashing or showing error banners.
 */
internal class SkillsCapabilitiesController(
    private val api: SkillsCapabilitiesApi,
    private val manager: String,
) {
    private val mutable = MutableStateFlow(SkillsCapabilitiesUiState(manager = manager))
    val state: StateFlow<SkillsCapabilitiesUiState> = mutable.asStateFlow()

    private var usageGeneration = 0L
    private var surfaceGeneration = 0L
    private var mcpGeneration = 0L

    private fun set(change: SkillsCapabilitiesUiState.() -> SkillsCapabilitiesUiState) =
        mutable.update(change)

    fun clearNotice() = set { copy(notice = null) }

    suspend fun loadAll() {
        loadToolSurface()
        loadUsage()
        loadMcpServers()
    }

    suspend fun selectWindow(window: CapabilityWindow) {
        if (window == CapabilityWindow.UNKNOWN || window == state.value.window) return
        usageGeneration++
        set { copy(window = window, usageError = null) }
        loadUsage()
    }

    /** Clears previous scene's usage immediately so stale budget/pin states never flash across scenes. */
    suspend fun selectScene(scene: CapabilityScene) {
        if (scene == CapabilityScene.UNKNOWN || scene == state.value.scene) return
        usageGeneration++
        set { copy(scene = scene, usage = null, usageError = null) }
        loadUsage()
    }

    suspend fun loadUsage() {
        val gen = ++usageGeneration
        val targetWindow = state.value.window
        val targetScene = state.value.scene
        set { copy(usageLoading = true, usageError = null) }
        try {
            val report = api.capabilityUsage(targetWindow, targetScene)
            currentCoroutineContext().ensureActive()
            if (gen != usageGeneration) return
            val pins = try {
                api.capabilityPinning().overrides
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: Exception) {
                emptyList()
            }
            currentCoroutineContext().ensureActive()
            if (gen != usageGeneration) return
            set {
                copy(
                    usage = report,
                    overrides = pins,
                    usageLoading = false,
                    usageError = null,
                    usageUnsupported = false,
                    usageForbidden = false,
                )
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: CapabilityUnsupportedException) {
            if (gen != usageGeneration) return
            set {
                copy(
                    usage = null,
                    overrides = emptyList(),
                    usageLoading = false,
                    usageError = null,
                    usageUnsupported = true,
                    usageForbidden = false,
                )
            }
        } catch (_: CapabilityForbiddenException) {
            if (gen != usageGeneration) return
            set {
                copy(
                    usage = null,
                    overrides = emptyList(),
                    usageLoading = false,
                    usageError = null,
                    usageUnsupported = false,
                    usageForbidden = true,
                )
            }
        } catch (error: Exception) {
            if (gen != usageGeneration) return
            set {
                copy(
                    usageLoading = false,
                    usageError = error.message?.trim()?.ifEmpty { null } ?: "",
                )
            }
        }
    }

    suspend fun loadToolSurface() {
        val gen = ++surfaceGeneration
        set { copy(surfaceLoading = true, surfaceError = null) }
        try {
            val status = api.toolSurface()
            currentCoroutineContext().ensureActive()
            if (gen != surfaceGeneration) return
            set {
                copy(
                    toolSurface = status,
                    surfaceLoading = false,
                    surfaceError = null,
                    surfaceUnsupported = false,
                    surfaceForbidden = false,
                )
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: CapabilityUnsupportedException) {
            if (gen != surfaceGeneration) return
            set {
                copy(
                    toolSurface = null,
                    surfaceLoading = false,
                    surfaceError = null,
                    surfaceUnsupported = true,
                    surfaceForbidden = false,
                )
            }
        } catch (_: CapabilityForbiddenException) {
            if (gen != surfaceGeneration) return
            set {
                copy(
                    toolSurface = null,
                    surfaceLoading = false,
                    surfaceError = null,
                    surfaceUnsupported = false,
                    surfaceForbidden = true,
                )
            }
        } catch (error: Exception) {
            if (gen != surfaceGeneration) return
            set {
                copy(
                    surfaceLoading = false,
                    surfaceError = error.message?.trim()?.ifEmpty { null } ?: "",
                )
            }
        }
    }

    suspend fun loadMcpServers() {
        val gen = ++mcpGeneration
        set { copy(mcpLoading = true, mcpError = null) }
        try {
            val servers = api.managedMcpServers()
            currentCoroutineContext().ensureActive()
            if (gen != mcpGeneration) return
            set {
                copy(
                    mcpServers = servers,
                    mcpLoading = false,
                    mcpError = null,
                    mcpUnsupported = false,
                    mcpForbidden = false,
                )
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: CapabilityUnsupportedException) {
            if (gen != mcpGeneration) return
            set {
                copy(
                    mcpServers = null,
                    mcpLoading = false,
                    mcpError = null,
                    mcpUnsupported = true,
                    mcpForbidden = false,
                )
            }
        } catch (_: CapabilityForbiddenException) {
            if (gen != mcpGeneration) return
            set {
                copy(
                    mcpServers = null,
                    mcpLoading = false,
                    mcpError = null,
                    mcpUnsupported = false,
                    mcpForbidden = true,
                )
            }
        } catch (error: Exception) {
            if (gen != mcpGeneration) return
            set {
                copy(
                    mcpLoading = false,
                    mcpError = error.message?.trim()?.ifEmpty { null } ?: "",
                )
            }
        }
    }

    suspend fun setToolSurfaceMode(targetMode: ToolSurfaceMode) {
        val current = state.value.toolSurface ?: return
        if (state.value.surfaceSaving || current.isLockedByFile || targetMode == ToolSurfaceMode.UNKNOWN) return
        if (current.configuredMode == ToolSurfaceMode.UNKNOWN) return
        set { copy(surfaceSaving = true, surfaceError = null, notice = null) }
        try {
            val updated = api.updateToolSurface(mode = targetMode, expectedMode = current.configuredMode)
            currentCoroutineContext().ensureActive()
            set { copy(toolSurface = updated, surfaceSaving = false, surfaceError = null) }
            loadUsage()
        } catch (cancelled: CancellationException) {
            set { copy(surfaceSaving = false) }
            throw cancelled
        } catch (_: ToolSurfaceConflictException) {
            set {
                copy(
                    surfaceSaving = false,
                    notice = SettingsNotice(SettingsText(R.string.assistant_cap_surface_conflict), error = true),
                )
            }
            loadToolSurface()
            loadUsage()
        } catch (error: Exception) {
            val msg = error.message?.trim()?.ifEmpty { null }
            set {
                copy(
                    surfaceSaving = false,
                    notice = SettingsNotice(
                        msg?.let(SettingsText::plain) ?: SettingsText(R.string.assistant_cap_surface_save_failed),
                        error = true,
                    ),
                )
            }
        }
    }

    suspend fun setToolPin(entry: CapabilityUsageEntry, mode: CapabilityPinMode) {
        val current = state.value
        if (current.isReadOnly || current.busyKey != null || mode == CapabilityPinMode.UNKNOWN) return
        if (entry.sensitiveLocked && mode == CapabilityPinMode.PINNED) {
            set {
                copy(notice = SettingsNotice(SettingsText(R.string.assistant_cap_sensitive_locked_hint), error = true))
            }
            return
        }
        val key = "pin:tool:${entry.name}"
        val sceneAtStart = current.scene
        set { copy(busyKey = key, notice = null) }
        try {
            val payload = buildPinUpdatePayload(
                kind = CapabilityUsageKind.TOOL,
                name = entry.name,
                scene = sceneAtStart,
                mode = mode,
                overrides = current.overrides,
            )
            val updated = api.updateCapabilityPinning(payload)
            currentCoroutineContext().ensureActive()
            set { copy(overrides = updated.overrides, busyKey = null) }
            loadUsage()
        } catch (cancelled: CancellationException) {
            set { copy(busyKey = null) }
            throw cancelled
        } catch (_: CapabilitySensitiveLockedException) {
            set {
                copy(
                    busyKey = null,
                    notice = SettingsNotice(SettingsText(R.string.assistant_cap_sensitive_locked_hint), error = true),
                )
            }
        } catch (error: Exception) {
            val msg = error.message?.trim()?.ifEmpty { null }
            set {
                copy(
                    busyKey = null,
                    notice = SettingsNotice(
                        msg?.let(SettingsText::plain) ?: SettingsText(R.string.assistant_settings_save_failed),
                        error = true,
                    ),
                )
            }
        }
    }

    suspend fun toggleToolVisibility(toolName: String, enabled: Boolean) {
        val current = state.value
        val role = current.scene.toVisibilityRole() ?: return
        if (current.busyKey != null) return
        val key = "vis:$toolName"
        set { copy(busyKey = key, notice = null) }
        try {
            val existing = api.toolVisibility()
            val next = applyToolVisibilityToggle(existing, role, toolName, enabled)
            api.updateToolVisibility(next)
            currentCoroutineContext().ensureActive()
            set { copy(busyKey = null) }
            loadUsage()
        } catch (cancelled: CancellationException) {
            set { copy(busyKey = null) }
            throw cancelled
        } catch (error: Exception) {
            val msg = error.message?.trim()?.ifEmpty { null }
            set {
                copy(
                    busyKey = null,
                    notice = SettingsNotice(
                        msg?.let(SettingsText::plain) ?: SettingsText(R.string.assistant_settings_save_failed),
                        error = true,
                    ),
                )
            }
        }
    }

    suspend fun resetAllPins() {
        val current = state.value
        if (current.resetting || current.isReadOnly) return
        set { copy(resetting = true, notice = null) }
        try {
            val updated = api.updateCapabilityPinning(CapabilityPinUpdate.ResetAll)
            currentCoroutineContext().ensureActive()
            set {
                copy(
                    overrides = updated.overrides,
                    resetting = false,
                    notice = SettingsNotice(SettingsText(R.string.assistant_cap_reset_done), error = false),
                )
            }
            loadUsage()
            loadMcpServers()
        } catch (cancelled: CancellationException) {
            set { copy(resetting = false) }
            throw cancelled
        } catch (error: Exception) {
            val msg = error.message?.trim()?.ifEmpty { null }
            set {
                copy(
                    resetting = false,
                    notice = SettingsNotice(
                        msg?.let(SettingsText::plain) ?: SettingsText(R.string.assistant_settings_save_failed),
                        error = true,
                    ),
                )
            }
        }
    }

    /**
     * Applies a managed MCP server create/edit/pin/toggle/delete mutation.
     * Returns `null` on success, or an error string (possibly empty if no hub text) on failure so
     * modal forms can surface inline errors without dismissing.
     */
    suspend fun saveMcpServer(update: McpServerUpdate, clearPinOverride: Boolean = false): String? {
        if (state.value.busyKey != null) return ""
        val key = "mcp:${update.source.wire}:${update.name}"
        set { copy(busyKey = key, notice = null) }
        return try {
            val next = api.updateManagedMcpServer(update)
            currentCoroutineContext().ensureActive()
            set { copy(mcpServers = next) }
            if (clearPinOverride) {
                try {
                    api.updateCapabilityPinning(
                        CapabilityPinUpdate.Single(
                            CapabilityPin(
                                kind = CapabilityUsageKind.MCP_SERVER,
                                name = update.name,
                                scene = CapabilityPinScene.WILDCARD,
                                mode = CapabilityPinMode.DEFAULT,
                            ),
                        ),
                    )
                } catch (cancelled: CancellationException) {
                    throw cancelled
                } catch (_: Exception) {
                    // Clearing stale wildcard override is best-effort after MCP server update succeeds.
                }
            }
            set { copy(busyKey = null) }
            loadUsage()
            null
        } catch (cancelled: CancellationException) {
            set { copy(busyKey = null) }
            throw cancelled
        } catch (error: Exception) {
            val msg = error.message?.trim()?.ifEmpty { null }
            set {
                copy(
                    busyKey = null,
                    notice = SettingsNotice(
                        msg?.let(SettingsText::plain) ?: SettingsText(R.string.assistant_cap_mcp_save_failed),
                        error = true,
                    ),
                )
            }
            msg ?: ""
        }
    }
}
