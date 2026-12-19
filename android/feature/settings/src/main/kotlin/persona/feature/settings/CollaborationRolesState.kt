package persona.feature.settings

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import persona.core.contracts.api.AssistantManagement
import persona.core.contracts.api.MODEL_ROLE_LIMIT
import persona.core.contracts.api.ModelProfileTier
import persona.core.contracts.api.ModelProfileTierCandidate
import persona.core.contracts.api.ModelRole
import persona.core.contracts.api.ModelRoleSave
import persona.core.contracts.api.ModelRoleSaveInput
import persona.core.contracts.api.ModelRolesView
import persona.core.contracts.api.SUPERVISE_ROLE
import persona.core.designsystem.failureReasonText
import persona.core.domain.models.ModelPanel

internal const val MAX_ROLE_CANDIDATES = 6
private const val MAX_DISPLAY_NAME = 80
private const val MAX_DESCRIPTION = 500
private const val MAX_PROMPT = 2_000
private val roleHandle = Regex("^[a-z0-9_-]{1,24}$")

internal data class RoleEditorSession(
    val revision: Long,
    val id: String? = null,
    val role: ModelRole? = null,
    val configuredDefault: Boolean? = null,
) {
    val system: Boolean get() = id != null && role?.isSystem(id) == true
    val fixedHandle: Boolean get() = system || id == SUPERVISE_ROLE || role?.builtIn == true
    // Only the reserved role's save endpoint currently supports inheritance.
    val canInherit: Boolean get() = id == SUPERVISE_ROLE
    val canDelete: Boolean get() = id != null && !fixedHandle
    val savedCandidates: List<ModelProfileTierCandidate> get() =
        role?.tier?.let { it.candidates.ifEmpty { listOf(it.firstCandidate()) } }.orEmpty()
}

internal fun ModelRolesView.openEditor(id: String? = null): RoleEditorSession = RoleEditorSession(
    revision,
    id,
    id?.let(roles::get),
    configuredDefault = effectiveDefaultRole?.let { id != null && defaultRole == id },
)

internal fun ModelRolesView.canAddRole(): Boolean =
    roles.count { (id, role) -> !role.isSystem(id) } < MODEL_ROLE_LIMIT

/** Whether a fallback chain shares one point of failure: every candidate on one source, or one model. Advisory only. */
internal enum class FallbackDiversity { Source, Model }

internal fun fallbackDiversity(candidates: List<ModelProfileTierCandidate>): FallbackDiversity? {
    val filled = candidates.filter { it.launcher.isNotBlank() || !it.model.isNullOrBlank() }
    if (filled.size < 2) return null
    val launchers = filled.map { it.launcher }.filter(String::isNotBlank).toSet()
    if (launchers.size == 1) return FallbackDiversity.Source
    val models = filled.mapNotNull { it.model?.trim()?.takeIf(String::isNotEmpty) }
    return FallbackDiversity.Model.takeIf { models.size == filled.size && models.toSet().size == 1 }
}

/** The role's delegation behavior; an absent or unknown stored value is the default "prefer". */
internal fun roleDelegationMode(tier: ModelProfileTier?): String = if (tier?.delegationMode == "always") "always" else "prefer"

/** The fallback policy; an absent value is the default quota-aware "pace". */
internal fun roleFallbackPolicy(tier: ModelProfileTier?): String = if (tier?.candidatePolicy == "ordered") "ordered" else "pace"

internal data class RoleDraft(
    val handle: String,
    val name: String,
    val description: String,
    val prompt: String,
    val inherit: Boolean,
    val candidates: List<ModelProfileTierCandidate>,
    val makeDefault: Boolean,
    val candidatePolicy: String = "pace",
    val delegationMode: String = "prefer",
    val readonly: Boolean = false,
) {
    val id: String get() = handle.trim().removePrefix("@")

    fun canSetDefault(editor: RoleEditorSession): Boolean =
        editor.configuredDefault != null && !editor.fixedHandle && id != SUPERVISE_ROLE

    fun validation(view: ModelRolesView, editor: RoleEditorSession): ResText? = when {
        !roleHandle.matches(id) -> ResText.of(R.string.settings_roles_invalid_handle)
        id != editor.id && (id == SUPERVISE_ROLE || id in view.roles) -> ResText.of(R.string.settings_roles_duplicate_handle)
        editor.fixedHandle && id != editor.id -> ResText.of(R.string.settings_roles_duplicate_handle)
        editor.id == null && !view.canAddRole() -> ResText.of(R.string.settings_roles_limit, MODEL_ROLE_LIMIT)
        name.trim().runeCount() > MAX_DISPLAY_NAME -> ResText.of(R.string.settings_roles_text_limit, MAX_DISPLAY_NAME)
        description.any { it == '\n' || it == '\r' } -> ResText.of(R.string.settings_roles_description_line)
        description.trim().runeCount() > MAX_DESCRIPTION -> ResText.of(R.string.settings_roles_text_limit, MAX_DESCRIPTION)
        prompt.trim().runeCount() > MAX_PROMPT -> ResText.of(R.string.settings_roles_text_limit, MAX_PROMPT)
        !inherit && candidates.any { it.launcher.isBlank() && it.runtime.isNullOrBlank() && it.channel.isNullOrBlank() } ->
            ResText.of(R.string.settings_roles_choose_agent)
        !inherit && candidates.withIndex().any { (index, candidate) ->
            val model = candidate.model
            !model.isNullOrBlank() && model != editor.savedCandidates.getOrNull(index)?.model && ModelPanel.typedModelId(model) == null
        } ->
            ResText.of(R.string.settings_roles_invalid_model)
        else -> null
    }

    fun input(editor: RoleEditorSession): ModelRoleSaveInput {
        val bindings = if (inherit) emptyList() else candidates.mapIndexed { index, candidate ->
            val trimmed = if (candidate.model == editor.savedCandidates.getOrNull(index)?.model) candidate
            else candidate.copy(model = candidate.model?.trim()?.takeIf(String::isNotBlank))
            // A read-only role may only carry a read-only permission; a hidden write fallback would widen it.
            if (readonly) trimmed.copy(permissionMode = trimmed.permissionMode?.takeIf { it == "plan" || it == "readonly" })
            else trimmed
        }.let { adjusted ->
            if (!readonly || adjusted.isEmpty()) adjusted
            else adjusted.toMutableList().also { list ->
                list[0] = list[0].copy(permissionMode = list[0].permissionMode?.takeIf { it == "readonly" } ?: "plan")
            }
        }
        val first = bindings.firstOrNull() ?: ModelProfileTierCandidate()
        val previous = editor.role?.tier ?: ModelProfileTier()
        return ModelRoleSaveInput(
            revision = editor.revision,
            tier = previous.copy(
                launcher = first.launcher,
                runtime = first.runtime,
                channel = first.channel,
                model = first.model,
                effort = first.effort,
                speed = first.speed,
                permissionMode = first.permissionMode,
                orchestrator = first.orchestrator,
                displayName = name.trim(),
                description = description.trim(),
                prompt = prompt.trim(),
                candidates = bindings.takeIf { it.size > 1 }.orEmpty(),
                candidatePolicy = if (bindings.size > 1) candidatePolicy else previous.candidatePolicy,
                delegationMode = delegationMode,
                readonly = readonly,
            ),
            previousId = editor.id?.takeIf { it != id },
            inherit = inherit,
            default = makeDefault.takeIf { canSetDefault(editor) && it != editor.configuredDefault },
        )
    }

    companion object {
        fun from(editor: RoleEditorSession): RoleDraft {
            val tier = editor.role?.tier ?: ModelProfileTier()
            return RoleDraft(
                handle = editor.id.orEmpty(),
                name = tier.displayName.orEmpty(),
                description = tier.description.orEmpty(),
                prompt = tier.prompt.orEmpty(),
                inherit = editor.role?.inherit == true,
                makeDefault = editor.configuredDefault == true,
                candidates = editor.savedCandidates.ifEmpty { listOf(tier.firstCandidate()) },
                candidatePolicy = roleFallbackPolicy(tier),
                delegationMode = roleDelegationMode(tier),
                readonly = tier.readonly == true,
            )
        }
    }
}

private fun String.runeCount(): Int = codePointCount(0, length)

internal data class CollaborationRolesState(
    val view: ModelRolesView? = null,
    val loading: Boolean = false,
    val working: Boolean = false,
    val error: ResText? = null,
)

/** The editor carries the revision it opened on. A refresh must never rebase its draft silently. */
internal class CollaborationRolesModel(private val api: AssistantManagement) {
    private val mutable = MutableStateFlow(CollaborationRolesState())
    val state = mutable.asStateFlow()
    private val requests = Mutex()

    suspend fun load(): ModelRolesView? = requests.withLock {
        mutable.update { it.copy(loading = true, error = null) }
        try {
            api.modelRoles().also { result -> mutable.update { it.copy(view = result) } }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            mutable.update { it.copy(error = ResText.of(R.string.settings_roles_load_failed, failureReasonText(error))) }
            null
        } finally {
            mutable.update { it.copy(loading = false) }
        }
    }

    fun clearError() = mutable.update { it.copy(error = null) }

    suspend fun save(editor: RoleEditorSession, draft: RoleDraft): Boolean {
        val view = state.value.view ?: return false
        draft.validation(view, editor)?.let { problem ->
            mutable.update { it.copy(error = problem) }
            return false
        }
        return edit(editor) { api.saveModelRole(draft.id, draft.input(editor)) }
    }

    suspend fun delete(editor: RoleEditorSession): Boolean {
        val id = editor.id ?: return false
        val saved = state.value.view?.roles?.get(id) ?: return false
        if (!editor.canDelete || saved.builtIn || saved.isSystem(id)) return false
        return edit(editor) { api.deleteModelRole(id, editor.revision) }
    }

    private suspend fun edit(editor: RoleEditorSession, mutate: suspend () -> ModelRoleSave): Boolean = requests.withLock {
        if (state.value.view?.revision != editor.revision) {
            mutable.update { it.copy(error = ResText.of(R.string.settings_roles_conflict)) }
            return@withLock false
        }
        mutable.update { it.copy(working = true, error = null) }
        try {
            when (val result = mutate()) {
                is ModelRoleSave.Saved -> {
                    mutable.update { it.copy(view = result.view) }
                    true
                }
                ModelRoleSave.Conflict -> {
                    mutable.update { it.copy(error = ResText.of(R.string.settings_roles_conflict)) }
                    false
                }
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            mutable.update { it.copy(error = ResText.of(R.string.settings_roles_save_failed, failureReasonText(error))) }
            false
        } finally {
            mutable.update { it.copy(working = false) }
        }
    }
}
