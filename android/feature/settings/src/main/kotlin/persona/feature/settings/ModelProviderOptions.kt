package persona.feature.settings

import android.content.res.Resources
import persona.core.contracts.api.ModelProfileTierCandidate
import persona.core.contracts.api.ModelProvider
import persona.core.contracts.api.ModelRole
import persona.core.domain.models.AgentModelPanel

private const val LauncherPrefix = "launcher."

internal val ModelProfileTierCandidate.providerId: String
    get() = launcher.takeIf(String::isNotBlank)?.let { LauncherPrefix + it }.orEmpty()

private val ModelProvider.launcherId: String get() = id.removePrefix(LauncherPrefix)
private val ModelProvider.sourceTitle: String get() = name.trim().ifEmpty { launcherId }

internal val ModelProvider.agentId: String
    get() {
        val launcher = launcherId.lowercase()
        val reported = agent?.trim()?.takeIf(String::isNotEmpty)
        val raw = AgentModelPanel.launcherEngine(launcher, reported ?: when (launcher) {
            "codex", "agy", "omp", "traex", "pi", "cursor" -> launcher
            else -> null
        })
        return when (raw.filterNot { it.isWhitespace() || it in ".-_" }) {
            "claudecode" -> "claude"
            "codexcli" -> "codex"
            "antigravity", "antigravitycli" -> "agy"
            "geminicli" -> "gemini"
            "cursoragent" -> "cursor"
            "piweb" -> "pi"
            "traecli", "traex" -> "traex"
            else -> raw
        }
    }

internal fun bindingAgentName(agent: String): String = when (agent) {
    "opencode" -> "OpenCode"
    "gemini" -> "Gemini"
    "cursor" -> "Cursor"
    "grok" -> "Grok"
    "pi" -> "Pi"
    "trae" -> "TRAE"
    else -> harnessName(agent) ?: agent
}

/** Restrict new selections to launchers while keeping a saved source that is hidden or absent on this hub. */
internal fun roleLauncherSources(
    providers: List<ModelProvider>,
    selectedId: String,
    selectedName: String? = null,
): List<ModelProvider> {
    val visible = providers.filter {
        it.id.startsWith(LauncherPrefix) && (it.id == selectedId || (it.kind == "launcher" && !it.hidden))
    }
    if (!selectedId.startsWith(LauncherPrefix) || visible.any { it.id == selectedId }) return visible
    return visible + ModelProvider(id = selectedId, name = selectedName.orEmpty())
}

internal fun roleSourceLabels(res: Resources, sources: List<ModelProvider>): Map<String, String> =
    uniqueProviderLabels(res, sources, sources.map { source ->
        val builtIn = source.source == "builtin" || (source.source != "persona" && source.launcherId == source.agentId)
        if (builtIn) res.getString(R.string.settings_roles_built_in_source) else source.sourceTitle
    })

/** Flat purpose pickers use Agent names first, then launcher IDs for duplicate names of the same Agent. */
internal fun purposeProviderLabels(res: Resources, providers: List<ModelProvider>): Map<String, String> {
    val titles = providers.map { it.sourceTitle }
    val repeated = repeatedLabels(titles)
    val labels = providers.zip(titles).map { (provider, title) ->
        val label = if (title in repeated && (provider.kind == "launcher" || !provider.agent.isNullOrBlank())) {
            res.getString(R.string.settings_model_provider_agent_label, title, bindingAgentName(provider.agentId))
        } else title
        if (provider.hidden) res.getString(R.string.settings_src_model_provider_hidden, label) else label
    }
    return uniqueProviderLabels(res, providers, labels)
}

private fun repeatedLabels(labels: List<String>): Set<String> =
    labels.groupingBy { it }.eachCount().filterValues { it > 1 }.keys

private fun uniqueProviderLabels(
    res: Resources,
    providers: List<ModelProvider>,
    labels: List<String>,
): Map<String, String> {
    val repeated = repeatedLabels(labels)
    val used = labels.toMutableSet()
    return providers.zip(labels).associate { (provider, label) ->
        var choice = label
        if (label in repeated) {
            do {
                choice = res.getString(R.string.settings_model_provider_id_label, choice, provider.launcherId)
            } while (!used.add(choice))
        }
        provider.id to choice
    }
}

internal fun ModelProfileTierCandidate.choosingSource(provider: ModelProvider): ModelProfileTierCandidate =
    if (providerId == provider.id) this else ModelProfileTierCandidate(launcher = provider.launcherId)

internal fun roleBindingSummary(res: Resources, role: ModelRole, providers: List<ModelProvider>): String? {
    val primary = role.tier.candidates.firstOrNull() ?: role.tier.firstCandidate()
    return roleCandidateSummary(res, primary, providers, role.resolved)
}

internal fun roleCandidateSummary(
    res: Resources,
    primary: ModelProfileTierCandidate,
    providers: List<ModelProvider>,
    resolved: persona.core.contracts.api.ResolvedBinding? = null,
): String? {
    val id = resolved?.provider?.takeIf(String::isNotBlank) ?: primary.providerId
    val sources = roleLauncherSources(providers, id, resolved?.providerName)
    val provider = sources.firstOrNull { it.id == id }
    val agent = provider?.agentId ?: primary.runtime?.takeIf(String::isNotBlank)
    val source = if (provider != null) roleSourceLabels(res, sources.filter { it.agentId == agent })[id]
        else resolved?.providerName?.takeIf(String::isNotBlank) ?: primary.channel?.takeIf(String::isNotBlank)
    val model = resolved?.modelName?.takeIf(String::isNotBlank)
        ?: resolvedModelDisplay(resolved)
        ?: primary.model?.takeIf(String::isNotBlank)
        ?: provider?.model?.takeIf(String::isNotBlank)
        ?: provider?.let { res.getString(R.string.settings_src_model_provider_default) }
    return listOfNotNull(agent?.let(::bindingAgentName), source, model)
        .joinToString(res.getString(R.string.settings_src_model_summary_separator)).ifEmpty { null }
}
