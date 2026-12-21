package persona.core.designsystem

import android.content.res.Resources
import persona.core.contracts.ModelNames
import persona.core.domain.models.PanelModel

/**
 * Localizes well-known English CLI boilerplate model names and descriptions for the model panel and
 * model sheet (#26575 / #26534, mirroring `web/src/lib/model-copy.ts`).
 */
object ModelCopy {
    private val defaultRecommendedRe = Regex("""^default\s*\(recommended\)$""", RegexOption.IGNORE_CASE)
    private val useDefaultCurrentlyRe = Regex("""^use the default model\s*\(currently\s+([^)]+)\)$""", RegexOption.IGNORE_CASE)
    private val useDefaultRe = Regex("""^use the default model$""", RegexOption.IGNORE_CASE)
    private val customTierModelRe = Regex("""^custom\s+([A-Za-z0-9._-]+)\s+model\s*\(([^)]+)\)$""", RegexOption.IGNORE_CASE)
    private val customModelRe = Regex("""^custom\s+model(?:\s*\(([^)]+)\))?$""", RegexOption.IGNORE_CASE)
    private val servedThroughGatewayRe = Regex("""^served through the\s+(.+?)\s+gateway\.?$""", RegexOption.IGNORE_CASE)
    private val pricePerMtokRe = Regex("""^(\$[0-9.,]+\s*/\s*\$[0-9.,]+)\s+per\s+mtok$""", RegexOption.IGNORE_CASE)
    private val fromGatewayRe = Regex("""^from (?:the )?gateway\.?$""", RegexOption.IGNORE_CASE)
    private val dotSepRe = Regex("""\s*·\s*""")
    private val wsRe = Regex("""\s+""")

    /** Localizes Claude Code's synthetic "Default (recommended)" name while leaving concrete model names untouched. */
    fun localizeModelName(name: String, id: String? = null, res: Resources): String {
        val trimmed = name.trim()
        if (defaultRecommendedRe.matches(trimmed) || (id == LauncherDefaultModelId && trimmed.equals("default (recommended)", ignoreCase = true))) {
            return res.getString(R.string.designsystem_modelpanel_default_recommended)
        }
        return name
    }

    private fun customDetail(detail: String, res: Resources): String {
        val trimmed = detail.trim()
        val size = ModelNames.withoutContextQualifier("x ($trimmed)").second
        return if (size.isNotEmpty()) res.getString(R.string.designsystem_modelpanel_context, size) else trimmed
    }

    private fun localizePart(part: String, res: Resources): String {
        val s = part.trim()
        if (s.isEmpty() || fromGatewayRe.matches(s)) return ""
        if (useDefaultRe.matches(s)) return res.getString(R.string.designsystem_modelpanel_desc_use_default)
        useDefaultCurrentlyRe.matchEntire(s)?.let { m ->
            return res.getString(R.string.designsystem_modelpanel_desc_use_default_currently, m.groupValues[1].trim())
        }
        customModelRe.matchEntire(s)?.let { m ->
            val detail = m.groupValues[1]
            return if (detail.isNotEmpty()) {
                res.getString(R.string.designsystem_modelpanel_desc_custom_model_detail, customDetail(detail, res))
            } else {
                res.getString(R.string.designsystem_modelpanel_desc_custom_model)
            }
        }
        customTierModelRe.matchEntire(s)?.let { m ->
            return res.getString(
                R.string.designsystem_modelpanel_desc_custom_tier_model,
                m.groupValues[1],
                customDetail(m.groupValues[2], res),
            )
        }
        servedThroughGatewayRe.matchEntire(s)?.let { m ->
            return res.getString(R.string.designsystem_modelpanel_desc_served_through_gateway, m.groupValues[1].trim())
        }
        pricePerMtokRe.matchEntire(s)?.let { m ->
            return res.getString(R.string.designsystem_modelpanel_desc_price_per_mtok, wsRe.replace(m.groupValues[1], ""))
        }
        return when (s) {
            "Best for everyday, complex tasks" -> res.getString(R.string.designsystem_modelpanel_desc_claude_opus)
            "Efficient for routine tasks" -> res.getString(R.string.designsystem_modelpanel_desc_claude_sonnet)
            "Fastest for quick answers" -> res.getString(R.string.designsystem_modelpanel_desc_claude_haiku)
            "Most capable for your hardest and longest-running tasks" -> res.getString(R.string.designsystem_modelpanel_desc_claude_fable)
            "Requires usage credits" -> res.getString(R.string.designsystem_modelpanel_desc_requires_credits)
            else -> s
        }
    }

    /**
     * Localizes known English CLI boilerplate segments in a `" · "`-separated description, stripping the
     * gateway catch-all `"From gateway"` / `"From the gateway"`. Returns null when nothing meaningful remains.
     */
    fun localizeDescription(description: String?, res: Resources): String? {
        if (description.isNullOrBlank()) return null
        val parts = description.split(dotSepRe)
        val localized = parts.map { localizePart(it, res) }.filter(String::isNotEmpty)
        if (localized.isEmpty() && parts.all { fromGatewayRe.matches(it.trim()) || it.isBlank() }) return null
        return localized.takeIf { it.isNotEmpty() }?.joinToString(" · ") ?: description
    }

    /**
     * A model row's single-line description (#26575 #2):
     * 1. For the default entry (`default`): `"Currently {model}"` or `"Set in Model settings: {model}"` plus any own note.
     * 2. Otherwise: list description (with `"From gateway"` stripped) and context window carried by id/name (`"1M context"`).
     * 3. If neither is present: thinking effort capability summary (`"Thinking effort: Low to Max"`, `"Thinking effort: High"`,
     *    or `"No thinking effort setting"`).
     */
    fun rowDescription(
        id: String,
        name: String,
        description: String?,
        contextSize: String,
        efforts: List<String>,
        providerDefault: Boolean,
        runs: String?,
        runsFromSettings: Boolean,
        effortLabel: (String) -> String,
        res: Resources,
    ): String? {
        if (providerDefault && id == LauncherDefaultModelId) {
            val first = if (!runs.isNullOrBlank()) {
                res.getString(
                    if (runsFromSettings) R.string.designsystem_modelpanel_default_row_setting
                    else R.string.designsystem_modelpanel_default_row_runs,
                    runs,
                )
            } else {
                res.getString(R.string.designsystem_modelpanel_desc_use_default)
            }
            var note = description?.trim().orEmpty()
            if (!runs.isNullOrBlank()) {
                if (note == runs) note = ""
                else if (note.startsWith("$runs · ")) note = note.removePrefix("$runs · ")
            }
            val localizedNote = localizeDescription(note, res)?.takeUnless { isDefaultBoilerplate(it, res) }
            return listOfNotNull(first, localizedNote).joinToString(" · ")
        }
        val own = localizeDescription(description, res)
        val size = contextSize.ifEmpty { ModelNames.contextSize(id).ifEmpty { ModelNames.withoutContextQualifier(name).second } }
        val context = if (size.isNotEmpty() && (own == null || !own.contains(size))) {
            res.getString(R.string.designsystem_modelpanel_context, size)
        } else null
        val combined = listOfNotNull(own, context).joinToString(" · ")
        if (combined.isNotEmpty()) return combined
        return effortSummary(efforts, effortLabel, res)
    }

    fun rowDescription(model: PanelModel, effortLabel: (String) -> String, res: Resources): String? =
        rowDescription(
            id = model.id,
            name = model.name,
            description = model.description,
            contextSize = model.contextSize,
            efforts = model.efforts,
            providerDefault = model.providerDefault,
            runs = model.runs,
            runsFromSettings = model.runsFromSettings,
            effortLabel = effortLabel,
            res = res,
        )

    fun effortSummary(efforts: List<String>, effortLabel: (String) -> String, res: Resources): String = when {
        efforts.size >= 2 -> res.getString(
            R.string.designsystem_modelpanel_desc_efforts,
            effortLabel(efforts.first()),
            effortLabel(efforts.last()),
        )
        efforts.size == 1 -> res.getString(
            R.string.designsystem_modelpanel_desc_effort,
            effortLabel(efforts.first()),
        )
        else -> res.getString(R.string.designsystem_modelpanel_desc_no_efforts)
    }

    private fun isDefaultBoilerplate(note: String, res: Resources): Boolean {
        if (note == res.getString(R.string.designsystem_modelpanel_desc_use_default)) return true
        val pattern = res.getString(R.string.designsystem_modelpanel_desc_use_default_currently, "\u0000")
        val parts = pattern.split("\u0000")
        val before = parts.firstOrNull().orEmpty()
        val after = parts.getOrNull(1).orEmpty()
        return before.isNotEmpty() && note.startsWith(before) && note.endsWith(after)
    }
}
