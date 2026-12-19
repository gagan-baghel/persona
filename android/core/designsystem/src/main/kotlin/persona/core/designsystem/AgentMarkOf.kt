package persona.core.designsystem

import persona.core.contracts.DriverDescriptorWire
import persona.core.contracts.DriverIconKind
import persona.core.contracts.Session
import persona.core.contracts.isTraeCliId

/**
 * Resolves a built-in [AgentMarkKind] from a driver descriptor's icon/family, returning null when the driver
 * uses an extension/unrecognized icon or unknown family so callers degrade cleanly to a letter-tile badge.
 */
fun driverMarkKind(driver: DriverDescriptorWire?): AgentMarkKind? {
    if (driver == null) return null
    val icon = driver.icon
    if (icon != null) {
        return when (icon.kind) {
            DriverIconKind.Builtin -> knownAgentMark(icon.key)
            DriverIconKind.Extension, DriverIconKind.Url, is DriverIconKind.Unknown -> null
        }
    }
    return if (driver.family.known) knownAgentMark(driver.family.raw) else null
}

/**
 * Builds an [AgentMarkSpec] from a [DriverDescriptorWire], consuming its icon, display name and optional brand
 * glyph first and degrading unknown drivers to a letter-tile badge (`kind == null`).
 */
fun agentMarkForDriver(
    driver: DriverDescriptorWire,
    fallbackName: String = "",
    surface: AgentSurface? = null,
    hostingEngine: HostingEngine? = null,
): AgentMarkSpec {
    val kind = driverMarkKind(driver)
    val name = driver.displayName?.trim()?.takeIf(String::isNotEmpty)
        ?: fallbackName.trim().takeIf(String::isNotEmpty)
        ?: driver.family.raw.ifBlank { "?" }
    val glyph = driver.brand?.glyph?.trim()?.takeIf(String::isNotEmpty)
    return AgentMarkSpec(kind, name, surface, hostingEngine, glyph = glyph)
}

/**
 * The mark of a session's agent (#6390), matching Web `resolveCodingAgentAvatar` and Apple `CodingAgentIdentity`:
 * a hub-supplied [Session.driver] descriptor wins (built-in icon key or letter-tile degradation for unknown
 * drivers). When absent (older hub), known Agents (`claude`, `codex`, `trae`, `agy`, `gemini`, `opencode`,
 * `cursor`, `pi`, `grok`, `kimi`, `dsh`, `copilot`, and Paseo providers whose launcher/label names a known Agent)
 * ALWAYS keep their own mark and name regardless of `session.model` (Principle 5). Only unrecognized Agents (or
 * bare Paseo without a branded launcher/label) fall back to resolving a model vendor mark from [Session.model],
 * and finally to an uppercase letter.
 */
val Session.agentMark: AgentMarkSpec?
    get() {
        if (assistant) return null
        val surface = when (agentSurface) {
            "desktop" -> AgentSurface.Desktop
            "cli" -> AgentSurface.Cli
            else -> null
        }
        val engine = HostingEngine.of(this)
        driver?.let { descriptor ->
            return agentMarkForDriver(descriptor, fallbackName = agentLabel, surface = surface, hostingEngine = engine)
        }
        return when {
            isCodex -> AgentMarkSpec(AgentMarkKind.Codex, "Codex", surface, engine)
            isTraeCliId(agent) -> AgentMarkSpec(AgentMarkKind.Trae, agentLabel, surface, engine)
            agent.equals("trae", ignoreCase = true) -> AgentMarkSpec(AgentMarkKind.Trae, "TRAE", surface, engine)
            isClaude -> AgentMarkSpec(AgentMarkKind.Claude, "Claude Code", surface, engine)
            else -> {
                val resolved = knownAgentMark(agent) ?: knownAgentMark(launcher) ?: knownAgentMark(agentLabelHint)
                if (resolved != null) {
                    AgentMarkSpec(resolved, agentLabel, surface, engine)
                } else {
                    val vendor = resolveModelVendorMark(model)
                    if (vendor != null) {
                        AgentMarkSpec(vendor.first, vendor.second, surface, engine)
                    } else {
                        AgentMarkSpec(null, agentLabel, surface, engine)
                    }
                }
            }
        }
    }

/**
 * Fallback-only model vendor mark lookup for unrecognized Agents or bare Paseo sessions without a branded launcher/label.
 */
internal fun resolveModelVendorMark(model: String?): Pair<AgentMarkKind, String>? {
    val raw = model?.trim()?.lowercase()?.takeIf { it.isNotEmpty() } ?: return null
    val withoutContext = if (raw.endsWith("]") && '[' in raw) raw.substringBeforeLast('[') else raw
    val base = withoutContext.substringBefore(':').trim()
    return MODEL_VENDORS.firstOrNull { (regex, _) -> regex.containsMatchIn(base) }?.second
}

private val MODEL_VENDORS: List<Pair<Regex, Pair<AgentMarkKind, String>>> = listOf(
    Regex("(?:^|/)(?:anthropic/|claude[^/]*$)") to (AgentMarkKind.Claude to "Claude"),
    Regex("(?:^|/)(?:openai/|(?:gpt|chatgpt|codex|o[134](?:$|-|\\.))[^/]*$)") to (AgentMarkKind.Codex to "OpenAI"),
    Regex("(?:^|/)gemini") to (AgentMarkKind.Gemini to "Gemini"),
    Regex("(?:^|/)deepseek") to (AgentMarkKind.Dsh to "DeepSeek"),
    Regex("(?:^|/)(?:moonshot/|kimi)") to (AgentMarkKind.Kimi to "Kimi"),
    Regex("(?:^|/)(?:xai/|grok)") to (AgentMarkKind.Grok to "Grok"),
)

/**
 * The mark the design system has for an agent named [name] (an agent's id, a launcher's name, a provider's label), by
 * its product name or an alias. Older labels such as "Claude Code (ACP)" keep their first-word lookup.
 */
fun knownAgentMark(name: String?): AgentMarkKind? {
    val product = name?.substringBefore('·')?.trim()?.lowercase() ?: return null
    if (product.firstOrNull()?.isLetterOrDigit() != true) return null
    val key = product.filterNot { it.isWhitespace() || it in ".-_" }
    return MARKS[key] ?: LEGACY_MARKS[product.takeWhile(Char::isLetterOrDigit)]
}

private val LEGACY_MARKS = mapOf(
    "claude" to AgentMarkKind.Claude, "claudecode" to AgentMarkKind.Claude,
    "codex" to AgentMarkKind.Codex,
    "trae" to AgentMarkKind.Trae, "traex" to AgentMarkKind.Trae, "traecli" to AgentMarkKind.Trae,
)

private val MARKS = LEGACY_MARKS + mapOf(
    "codexcli" to AgentMarkKind.Codex, "traeagent" to AgentMarkKind.Trae,
    "opencode" to AgentMarkKind.OpenCode,
    "pi" to AgentMarkKind.Pi, "piweb" to AgentMarkKind.Pi,
    "gemini" to AgentMarkKind.Gemini, "geminicli" to AgentMarkKind.Gemini,
    "cursor" to AgentMarkKind.Cursor, "cursoragent" to AgentMarkKind.Cursor,
    "grok" to AgentMarkKind.Grok, "grokbuild" to AgentMarkKind.Grok,
    "grokchat" to AgentMarkKind.Grok, "grokcli" to AgentMarkKind.Grok,
    "agy" to AgentMarkKind.Antigravity, "antigravity" to AgentMarkKind.Antigravity,
    "antigravitycli" to AgentMarkKind.Antigravity, "antigravitydesktop" to AgentMarkKind.Antigravity,
    "googleantigravity" to AgentMarkKind.Antigravity,
    "dsh" to AgentMarkKind.Dsh, "deepseekharness" to AgentMarkKind.Dsh,
    "kimi" to AgentMarkKind.Kimi, "kimicli" to AgentMarkKind.Kimi,
    "copilot" to AgentMarkKind.Copilot, "copilotcli" to AgentMarkKind.Copilot,
    "githubcopilot" to AgentMarkKind.Copilot, "githubcopilotcli" to AgentMarkKind.Copilot,
)
