package persona.feature.settings

import android.content.res.Resources
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import persona.core.contracts.api.AgentModel
import persona.core.contracts.api.ExtensionField
import persona.core.contracts.api.HubLauncher
import persona.core.contracts.api.LauncherModels
import persona.core.contracts.api.modelName

/** How a launcher channel treats model IDs outside its listed catalog (#26266 / #26304). */
internal enum class ExtensionModelPolicy { Fixed, Passthrough }

/** One selectable non-custom model row in an extension `format: "model"` picker. */
internal data class ModelChoiceOption(
    val id: String,
    val label: String,
    val row: AgentModel,
)

/** Cached fetch state for a `(launcher, machine)` model catalog. */
internal data class ModelCatalogEntry(
    val catalog: LauncherModels? = null,
    val loading: Boolean = false,
    val error: String? = null,
)

/** Unique `(launcher, machine)` catalog reference collected from a form and draft. */
internal data class ModelCatalogRef(
    val key: String,
    val launcher: String,
    val machine: String,
)

/** Evaluated state for a `format: "model"` field against its sibling launcher and loaded catalog. */
internal data class ModelFieldEvaluation(
    val policy: ExtensionModelPolicy,
    val choices: List<ModelChoiceOption>,
    val matched: AgentModel?,
    val warning: String?,
)

/** Evaluated state for a `format: "effort"` field against its sibling model and loaded catalog. */
internal data class EffortFieldEvaluation(
    val supported: List<String>,
    val defaultEffort: String?,
    val warning: String?,
    val knownModel: Boolean,
)

/**
 * Pure state, catalog lookup, policy evaluation, and cascading clear logic for extension configuration
 * fields with `format: "model"` and `format: "effort"` (aligned with `web/src/lib/extension-model-fields.ts`).
 */
internal object ExtensionModelFields {
    private val StandardEfforts = listOf("low", "medium", "high", "xhigh", "max")
    private val CodexEfforts = listOf("minimal", "low", "medium", "high", "xhigh", "max", "ultra")
    private val CanonicalEffortOrder = CodexEfforts
    private val TypedModelAgents = setOf("claude", "codex", "pi", "cursor", "agy")

    fun takesTypedModel(agent: String): Boolean = agent in TypedModelAgents

    /** Whether a launcher catalog restricts model selection strictly to its listed models. */
    fun isFixedModelPolicy(catalog: LauncherModels?): Boolean =
        catalog != null && (
            !catalog.locked.isNullOrBlank() ||
                catalog.modelPolicy == "fixed" ||
                (catalog.modelPolicy.isNullOrBlank() && !takesTypedModel(catalog.agent))
            )

    fun effortRule(agent: String, catalog: LauncherModels?): String {
        catalog?.effortRule?.takeIf { it.isNotBlank() }?.let { return it }
        return when (agent) {
            "claude", "agy" -> "any"
            "codex", "traex" -> "listed"
            else -> "none"
        }
    }

    fun takesEffort(agent: String, catalog: LauncherModels?): Boolean = effortRule(agent, catalog) != "none"

    fun modelCatalogKey(launcher: String, machine: String? = null): String {
        val l = launcher.trim()
        val m = machine?.trim().orEmpty()
        return if (m.isNotEmpty()) "$m\u0000$l" else "\u0000$l"
    }

    fun siblingPath(path: List<String>, siblingName: String): List<String> =
        if (path.isEmpty()) listOf(siblingName) else path.dropLast(1) + siblingName

    fun siblingStringValue(
        draft: JsonObject,
        path: List<String>,
        siblingName: String?,
        scopeFields: List<ExtensionField>? = null,
    ): String {
        if (siblingName.isNullOrBlank()) return ""
        val raw = ExtensionDraft.value(draft, siblingPath(path, siblingName))
        if (raw is JsonPrimitive && raw.isString) return raw.content.trim()
        val def = scopeFields?.firstOrNull { it.name == siblingName }?.fallback
        return if (def is JsonPrimitive && def.isString) def.content.trim() else ""
    }

    /** Display name alongside canonical ID (e.g. `Synth Alpha (synth-alpha)`), or ID alone when identical. */
    fun formatModelChoiceLabel(model: AgentModel): String {
        val display = modelName(model.id, model.name).trim()
        return if (display.isEmpty() || display.equals(model.id, ignoreCase = true)) model.id else "$display (${model.id})"
    }

    /** Selectable non-custom models from a launcher catalog, excluding synthetic `"default"` rows. */
    fun modelCatalogChoices(catalog: LauncherModels?): List<ModelChoiceOption> {
        val models = catalog?.models ?: return emptyList()
        val seen = mutableSetOf<String>()
        val out = mutableListOf<ModelChoiceOption>()
        for (model in models) {
            if (model.custom) continue
            val id = model.id.trim()
            if (id.isEmpty() || id.equals("default", ignoreCase = true) || !seen.add(id)) continue
            out += ModelChoiceOption(id = id, label = formatModelChoiceLabel(model), row = model)
        }
        return out
    }

    fun listedModel(models: List<AgentModel>, id: String): AgentModel? =
        models.firstOrNull { it.id == id } ?: models.firstOrNull { id in it.aliases }

    /** Finds the non-custom catalog row matching [modelId] by id, aliases, or resolved id. */
    fun findCatalogModel(catalog: LauncherModels?, modelId: String): AgentModel? {
        val id = modelId.trim()
        if (id.isEmpty() || catalog == null || catalog.models.isEmpty()) return null
        val official = catalog.models.filterNot { it.custom }
        return listedModel(official, id) ?: official.firstOrNull { it.resolved == id }
    }

    /** Resolves the catalog row for the launcher's default model (when the model field is left empty). */
    fun findDefaultCatalogModel(catalog: LauncherModels?): AgentModel? {
        if (catalog == null || catalog.models.isEmpty()) return null
        val official = catalog.models.filterNot { it.custom }
        val def = official.firstOrNull { it.isDefault }
            ?: official.firstOrNull { it.id.equals("default", ignoreCase = true) }
            ?: return null
        val resolved = def.resolved
        if (def.id.equals("default", ignoreCase = true) && !resolved.isNullOrBlank()) {
            return findCatalogModel(catalog, resolved) ?: def
        }
        return def
    }

    fun modelFieldState(
        res: Resources,
        launcher: String,
        model: String,
        launchers: List<HubLauncher>?,
        entry: ModelCatalogEntry?,
    ): ModelFieldEvaluation {
        val catalog = entry?.catalog
        val policy = if (isFixedModelPolicy(catalog)) ExtensionModelPolicy.Fixed else ExtensionModelPolicy.Passthrough
        val choices = modelCatalogChoices(catalog)
        val matched = if (model.isNotEmpty()) findCatalogModel(catalog, model) else null

        if (launcher.isEmpty()) {
            return ModelFieldEvaluation(
                policy = policy,
                choices = choices,
                matched = matched,
                warning = if (model.isNotEmpty()) res.getString(R.string.settings_ext_model_without_launcher_warning) else null,
            )
        }
        if (launchers != null && launchers.none { it.name == launcher }) {
            return ModelFieldEvaluation(
                policy = policy,
                choices = choices,
                matched = matched,
                warning = res.getString(R.string.settings_ext_model_launcher_missing_warning, launcher),
            )
        }
        if (!catalog?.locked.isNullOrBlank() && model.isNotEmpty()) {
            return ModelFieldEvaluation(
                policy = ExtensionModelPolicy.Fixed,
                choices = choices,
                matched = matched,
                warning = res.getString(R.string.settings_ext_model_locked_warning, launcher),
            )
        }
        if (model.isNotEmpty() && catalog != null && policy == ExtensionModelPolicy.Fixed && matched == null) {
            return ModelFieldEvaluation(
                policy = policy,
                choices = choices,
                matched = matched,
                warning = res.getString(R.string.settings_ext_model_not_offered_warning, model, launcher),
            )
        }
        if (entry?.error != null && !entry.loading && catalog == null) {
            return ModelFieldEvaluation(
                policy = policy,
                choices = choices,
                matched = matched,
                warning = res.getString(R.string.settings_ext_model_load_failed, launcher),
            )
        }
        return ModelFieldEvaluation(policy = policy, choices = choices, matched = matched, warning = null)
    }

    private fun unionCatalogEfforts(catalog: LauncherModels): List<String> {
        val seen = linkedSetOf<String>()
        val extra = mutableListOf<String>()
        for (model in catalog.models) {
            if (model.custom) continue
            val levels = model.selectableEfforts
            if (levels.isEmpty()) continue
            for (level in levels) {
                if (!seen.add(level)) continue
                if (level !in CanonicalEffortOrder) extra += level
            }
        }
        return CanonicalEffortOrder.filter { it in seen } + extra
    }

    fun effortFieldState(
        res: Resources,
        launcher: String,
        model: String,
        effort: String,
        entry: ModelCatalogEntry?,
    ): EffortFieldEvaluation {
        val catalog = entry?.catalog
        if (launcher.isEmpty() || catalog == null) {
            return EffortFieldEvaluation(supported = emptyList(), defaultEffort = null, warning = null, knownModel = false)
        }
        val matched = if (model.isNotEmpty()) findCatalogModel(catalog, model) else findDefaultCatalogModel(catalog)
        var supported: List<String> = emptyList()
        var knownModel = false

        when {
            matched != null -> {
                knownModel = true
                supported = matched.selectableEfforts
            }
            model.isEmpty() -> {
                val official = catalog.models.filterNot { it.custom }
                if (official.isNotEmpty()) {
                    knownModel = true
                    supported = unionCatalogEfforts(catalog)
                } else if (!isFixedModelPolicy(catalog) && takesEffort(catalog.agent, catalog)) {
                    supported = if (catalog.agent == "codex") CodexEfforts else StandardEfforts
                }
            }
            !isFixedModelPolicy(catalog) && takesEffort(catalog.agent, catalog) -> {
                supported = if (catalog.agent == "codex") CodexEfforts else StandardEfforts
            }
        }

        val warning = when {
            effort.isEmpty() -> null
            knownModel && supported.isEmpty() -> res.getString(R.string.settings_ext_effort_model_no_levels)
            supported.isNotEmpty() && effort !in supported ->
                res.getString(R.string.settings_ext_effort_not_supported_warning, effortDisplayLabel(res, effort))
            else -> null
        }
        return EffortFieldEvaluation(
            supported = supported,
            defaultEffort = matched?.defaultEffort,
            warning = warning,
            knownModel = knownModel,
        )
    }

    private fun stringProp(obj: JsonObject, key: String): String {
        val raw = obj[key]
        return if (raw is JsonPrimitive && raw.isString) raw.content.trim() else ""
    }

    /** Computes sibling field clears (`null` values) when the user interactively changes a launcher field. */
    fun cascadeAfterLauncherChange(
        res: Resources,
        scopeFields: List<ExtensionField>,
        rowValues: JsonObject,
        launcherFieldName: String,
        newLauncher: String,
        newCatalog: LauncherModels?,
    ): Map<String, JsonElement?> {
        val clears = linkedMapOf<String, JsonElement?>()
        val modelFields = scopeFields.filter { it.format == "model" && it.launcherField == launcherFieldName }
        for (mf in modelFields) {
            val curModel = stringProp(rowValues, mf.name)
            val effortFields = scopeFields.filter { it.format == "effort" && it.modelField == mf.name }

            if (newLauncher.isEmpty()) {
                if (curModel.isNotEmpty()) clears[mf.name] = null
                for (ef in effortFields) {
                    if (stringProp(rowValues, ef.name).isNotEmpty()) clears[ef.name] = null
                }
                continue
            }
            if (newCatalog == null) continue

            var effectiveModel = curModel
            var modelCleared = false
            if (curModel.isNotEmpty() && isFixedModelPolicy(newCatalog) && findCatalogModel(newCatalog, curModel) == null) {
                clears[mf.name] = null
                effectiveModel = ""
                modelCleared = true
            }
            for (ef in effortFields) {
                val curEffort = stringProp(rowValues, ef.name)
                if (curEffort.isEmpty()) continue
                val eval = effortFieldState(res, newLauncher, effectiveModel, curEffort, ModelCatalogEntry(catalog = newCatalog))
                if ((eval.knownModel && eval.supported.isEmpty()) ||
                    (eval.supported.isNotEmpty() && curEffort !in eval.supported) ||
                    (modelCleared && curEffort !in eval.supported)
                ) {
                    clears[ef.name] = null
                }
            }
        }
        return clears
    }

    /** Computes sibling effort clears when the user interactively changes a model field. */
    fun cascadeAfterModelChange(
        res: Resources,
        scopeFields: List<ExtensionField>,
        rowValues: JsonObject,
        modelFieldName: String,
        launcher: String,
        newModel: String,
        catalog: LauncherModels?,
    ): Map<String, JsonElement?> {
        if (catalog == null) return emptyMap()
        val clears = linkedMapOf<String, JsonElement?>()
        val effortFields = scopeFields.filter { it.format == "effort" && it.modelField == modelFieldName }
        for (ef in effortFields) {
            val curEffort = stringProp(rowValues, ef.name)
            if (curEffort.isEmpty()) continue
            val eval = effortFieldState(res, launcher, newModel, curEffort, ModelCatalogEntry(catalog = catalog))
            if ((eval.knownModel && eval.supported.isEmpty()) || (eval.supported.isNotEmpty() && curEffort !in eval.supported)) {
                clears[ef.name] = null
            }
        }
        return clears
    }

    /** Collects every unique `(launcher, machine)` pair referenced by `format: "model"` fields in the current draft. */
    fun referencedModelCatalogs(fields: List<ExtensionField>, draft: JsonObject): List<ModelCatalogRef> {
        if (fields.isEmpty()) return emptyList()
        val seen = linkedMapOf<String, ModelCatalogRef>()
        fun add(launcher: String, machine: String) {
            val l = launcher.trim()
            val m = machine.trim()
            if (l.isEmpty()) return
            val key = modelCatalogKey(l, m)
            if (key !in seen) seen[key] = ModelCatalogRef(key = key, launcher = l, machine = m)
        }
        fun inspectScope(scopeFields: List<ExtensionField>, scopeValues: JsonObject) {
            for (f in scopeFields) {
                val launcherField = f.launcherField
                if (f.format != "model" || launcherField.isNullOrBlank()) continue
                val launcher = resolveScopeString(scopeValues, scopeFields, launcherField)
                val machineField = f.machineField
                val machine = if (!machineField.isNullOrBlank()) resolveScopeString(scopeValues, scopeFields, machineField) else ""
                add(launcher, machine)
            }
        }
        inspectScope(fields, draft)
        for (f in fields) {
            when {
                f.type == "object" && !f.fields.isNullOrEmpty() -> {
                    val sub = draft[f.name] as? JsonObject ?: JsonObject(emptyMap())
                    inspectScope(f.fields.orEmpty(), sub)
                }
                f.type == "array" && f.items?.type == "object" && !f.items?.fields.isNullOrEmpty() -> {
                    val raw = draft[f.name]
                    val rows = when {
                        raw is JsonArray -> raw.mapNotNull { it as? JsonObject }
                        f.fallback is JsonArray -> (f.fallback as JsonArray).mapNotNull { it as? JsonObject }
                        else -> emptyList()
                    }
                    val itemFields = f.items?.fields.orEmpty()
                    for (row in rows) inspectScope(itemFields, row)
                }
            }
        }
        return seen.values.toList()
    }

    private fun resolveScopeString(scopeValues: JsonObject, scopeFields: List<ExtensionField>, fieldName: String): String {
        val raw = scopeValues[fieldName]
        if (raw is JsonPrimitive && raw.isString) return raw.content
        val def = scopeFields.firstOrNull { it.name == fieldName }?.fallback
        return if (def is JsonPrimitive && def.isString) def.content else ""
    }

    fun hasLauncherField(fields: List<ExtensionField>?): Boolean =
        fields.orEmpty().any {
            it.format == "launcher" || it.format == "model" || hasLauncherField(it.fields) || hasLauncherField(it.items?.fields)
        }

    fun hasModelField(fields: List<ExtensionField>?): Boolean =
        fields.orEmpty().any {
            it.format == "model" || it.format == "effort" || hasModelField(it.fields) || hasModelField(it.items?.fields)
        }
}
