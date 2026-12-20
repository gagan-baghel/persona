package persona.core.domain.models

import persona.core.contracts.AgentState
import persona.core.contracts.DriverDescriptorWire
import persona.core.contracts.DriverFamily
import persona.core.contracts.ModelNames
import persona.core.contracts.PaseoAgent
import persona.core.contracts.Session
import persona.core.contracts.api.AgentLauncher
import persona.core.contracts.api.AgentModel
import persona.core.contracts.api.LauncherModels
import persona.core.contracts.api.launcherExplicitModel
import persona.core.contracts.generated.ReasonBackground
import persona.core.domain.sort.canChangeEffortOnly
import persona.core.domain.sort.canChangeModes
import persona.core.domain.sort.canConfigureStoppedClaudeModes
import persona.core.domain.sort.canSend
import persona.core.domain.sort.hasSource
import persona.core.domain.sort.isStoppedAgent
import persona.core.domain.sort.stoppedClaudeModes
import java.util.Locale

/** One launcher's model list as read: [read] once an answer came ([list] null from an older hub without lists). */
data class ModelList(
    val read: Boolean = false,
    val list: LauncherModels? = null,
    /** A read is on its way. */
    val loading: Boolean = false,
    /** The last read failed and there is no list to show. */
    val error: String? = null,
)

/** One setup as the pill draws it. */
data class PillSetup(
    /** The engine (claude, codex…). */
    val engine: String,
    /** The provider (launcher) as people read it: its letter tile and words. */
    val provider: String,
    /** The model's name; null while not known. */
    val model: String? = null,
    val effort: String? = null,
    /** Non-standard acknowledged live speed (`fast`, `ultrafast`, …); null for Standard or unreported. */
    val speed: String? = null,
)

/** What the pill says: what runs ([setup]), and while the list is read the first time ([loading]) or that failed ([failed]). */
data class PillView(val setup: PillSetup, val loading: Boolean = false, val failed: Boolean = false)

/** A panel's providers and state. */
data class PanelData(val providers: List<PanelProvider>, val state: PanelState)

/** One `POST …/modes` of a pick, in the order [AgentModelPanel.pickPlan] gives. */
sealed interface ModeStep {
    data class Model(val model: String) : ModeStep
    data class Effort(val effort: String) : ModeStep
    /** A standalone `POST …/modes {service_tier}` request (`session.speed`, #14495). */
    data class Speed(val serviceTier: String) : ModeStep
    /** A switch to another launcher with the user's next message, or the session's own to drop one that waits. */
    data class Launcher(val launcher: String, val from: String, val model: String? = null, val effort: String? = null, val agent: String? = null) : ModeStep
}

/**
 * The model pill and panel of an Agent's chat (#5055, the web's `lib/session-models.ts` and `lib/session-panel.ts`):
 * the computer's launchers are the providers, each with the models its agent lists in its own /model menu, and the setup
 * the session runs now; and what a pick sends. The session's own launcher switches its model at once. On a hub that
 * switches a running Agent to another launcher ([LAUNCHER_SWITCH]), a Claude Code Agent in a terminal may also pick
 * another launcher of its engine: the pick is recorded and the user's next message from the chat carries it out (the agent
 * restarts on that launcher and keeps the conversation). With [ENGINE_SWITCH], eligible terminal Agents can hand off
 * between Claude Code and Codex in the same terminal.
 */
object AgentModelPanel {
    /** The hub switches a running Agent to another launcher (docs/protocol/protocol.md "Switching a running Agent to another provider"). */
    const val LAUNCHER_SWITCH = "launcher_switch"
    const val ENGINE_SWITCH = "engine_switch"

    /** Claude Code's efforts (lib/session-actions.ts `EFFORTS`): what a model nobody describes may take. */
    val CLAUDE_EFFORTS = listOf("low", "medium", "high", "xhigh", "max")

    /** The launcher the session runs on, or the built-in launcher for its engine when none was named. */
    fun launcher(s: Session): String = s.effectiveLauncher

    /** Catalog host for a session owned by the AGY companion runtime; null for terminal sessions (#14889). */
    fun modelHost(s: Session): String? = "agy".takeIf { s.sourceKind == "runtime" && s.sourceInstanceId == "agy" }

    /** Whether [s] advertises live speed switching right now (#14495). */
    fun canSwitchSpeed(s: Session): Boolean = SessionSpeed.canSwitch(s)

    /** The engine a session runs, as the marks name it: Paseo keeps each provider its own, else descriptor wins, then built-in fallback. */
    fun engine(s: Session): String {
        // Paseo's catch-all agent is not an engine: every provider (grok, …) is its own engine by launcher id, even
        // when the descriptor shares a runtime_id such as "paseo" (#8143); otherwise the panel merges providers.
        if (engineId(s.agent) == PaseoAgent) return launcherEngine(s.launcher.orEmpty(), s.agent)
        s.driver?.let { d ->
            return when {
                d.family.known -> d.family.raw
                else -> d.runtimeId?.takeIf(String::isNotBlank)
                    ?: d.family.raw.takeIf(String::isNotBlank)
                    ?: launcherEngine(s.launcher.orEmpty(), s.agent)
            }
        }
        return when {
            s.isCodex -> "codex"
            s.isClaude -> "claude"
            else -> launcherEngine(s.launcher.orEmpty(), s.agent)
        }
    }

    /** Resolves a launcher's engine from its descriptor when supplied, else [launcherEngine]. */
    internal fun launcherEngine(name: String, agent: String?, driver: DriverDescriptorWire?): String {
        // A Paseo launcher is one provider engine by its own name; the descriptor's shared runtime id must not fold
        // distinct providers together (#8143).
        if (engineId(agent) == PaseoAgent) return launcherEngine(name, agent)
        driver?.let { d ->
            return when {
                d.family.known -> d.family.raw
                else -> d.runtimeId?.takeIf(String::isNotBlank)
                    ?: d.family.raw.takeIf(String::isNotBlank)
                    ?: launcherEngine(name, agent)
            }
        }
        return launcherEngine(name, agent)
    }

    /** Engine identifier used for direct API providers (`kind == "api"`) that have no Agent runtime. */
    const val DIRECT_API_ENGINE = "api"

    /** Whether [engine] or [direct] represents a direct API provider rather than an Agent runtime launcher. */
    fun isDirectApiEngine(engine: String?, direct: Boolean = false): Boolean =
        direct || engine?.trim()?.equals(DIRECT_API_ENGINE, ignoreCase = true) == true

    /**
     * Resolves the raw agent type for an unavailable provider where launchers are grouped by
     * [AgentLauncher.agentType] (e.g. New Agent): direct API providers (`kind == "api"`) stay on
     * [DIRECT_API_ENGINE] when [agent] is blank instead of falling back to `"claude"`, while Paseo
     * providers keep `"paseo"` instead of expanding to their launcher name.
     */
    fun unavailableAgentType(kind: String?, agent: String?): String =
        if (kind?.trim().equals(DIRECT_API_ENGINE, ignoreCase = true)) {
            agent?.trim()?.lowercase()?.takeIf(String::isNotEmpty) ?: DIRECT_API_ENGINE
        } else {
            engineId(agent)
        }

    /**
     * Resolves the engine ID for an unavailable provider: direct API providers (`kind == "api"`) stay on
     * [DIRECT_API_ENGINE] instead of falling back to `"claude"` when [agent] is blank; explicit runtime
     * agents still route through [launcherEngine] so gateway and Paseo providers keep their own identity.
     */
    fun unavailableEngine(name: String, kind: String?, agent: String?): String =
        if (kind?.trim().equals(DIRECT_API_ENGINE, ignoreCase = true)) {
            val explicit = agent?.trim()?.takeIf(String::isNotEmpty)
            if (explicit != null) launcherEngine(name, explicit) else DIRECT_API_ENGINE
        } else {
            launcherEngine(name, agent)
        }

    /** An agent name as an engine id: "" (an older hub) is Claude Code. */
    fun engineId(agent: String?): String = agent?.trim()?.lowercase()?.takeIf(String::isNotEmpty) ?: "claude"

    /**
     * The engine launcher [name] runs, from the agent it starts ([agent]): Paseo's catch-all [PaseoAgent] (every provider
     * but Claude Code and Codex) is no engine of its own, so each of its providers is one, by its launcher's name (#8143).
     * The marks and the panel's words then name that provider, never Paseo, and moving to another needs a new
     * conversation, as moving to another engine does.
     */
    fun launcherEngine(name: String, agent: String?): String =
        engineId(agent).let { kind -> if (kind == PaseoAgent && name.isNotEmpty()) name else kind }

    /**
     * What the pill and the panel call the engines that are a provider of their own ([launcherEngine]): the session's
     * own by its agent's name (the provider's label, [Session.agentLabel]), the computer's other ones by their launcher's.
     */
    fun engineNames(s: Session, launchers: List<AgentLauncher>?): Map<String, String> = buildMap {
        launchers.orEmpty().filter { engineId(it.agentType) == PaseoAgent && it.name.isNotEmpty() }.forEach { put(it.name, it.title) }
        if (engineId(s.agent) == PaseoAgent && !s.launcher.isNullOrEmpty()) put(engine(s), s.agentLabel)
    }

    /**
     * Its model can be switched while it runs and takes messages. The node's capabilities.model wins where it says (a
     * runtime that takes a model through `POST …/modes`, #6294; the web's `canSwitchModel`); without it, Claude Code of
     * the user's own (the node types `/model`).
     */
    fun canSwitchModel(s: Session): Boolean {
        if (s.assistant) return false
        if (s.stoppedClaudeModes) return s.capabilities?.model != false
        if (!s.canSend || s.agentState == AgentState.Offline || !s.isLive) return false
        return s.capabilities?.model ?: (!s.hasSource && s.isClaude)
    }

    /** What the pill and the panel can change now: its model, its effort. Neither: the pill is a label. */
    fun switches(s: Session): Pair<Boolean, Boolean> {
        if (s.stoppedClaudeModes) return canSwitchModel(s) to s.canConfigureStoppedClaudeModes
        return canSwitchModel(s) to (s.isLive && (s.canChangeModes || s.canChangeEffortOnly))
    }

    /**
     * Working only because background commands wait (aligned with Web `backgroundWaiting` in `web/src/lib/format.ts`):
     * honors `view.reason` when present; otherwise treats `background_waiting: true` as waiting even when
     * `background_working` is omitted (e.g. node/runtime rows), while explicit `background_working: false` stays busy.
     */
    private fun isBackgroundWaiting(s: Session): Boolean {
        if (s.agentState != AgentState.Working) return false
        val view = s.view
        if (view != null) {
            val reason = view.reason
            return reason is ReasonBackground && reason.waiting == true
        }
        return s.backgroundWaiting && s.backgroundWorking != false
    }

    /** Why the model can't be switched right now: active foreground work or waiting on the user (#14889 allows background-waiting). */
    fun busy(s: Session): PanelReason? = PanelReason.Busy.takeIf {
        (s.agentState == AgentState.Working && !isBackgroundWaiting(s)) ||
            s.agentState == AgentState.NeedsYou
    }

    /**
     * Whether [s] may move to another launcher of its engine: on a hub that does it, a Claude Code Agent whose model the app
     * switches. Not a session with a source: the node moves no runtime's session to another launcher; it only picks a model
     * of its own.
     */
    fun switchesLauncher(s: Session, features: Set<String>): Boolean =
        LAUNCHER_SWITCH in features && !s.hasSource && engine(s) == "claude" && s.isLive &&
            s.agentState != AgentState.Offline && !s.isStoppedAgent && canSwitchModel(s)

    /** The handoff needs a live terminal the node drives, excluding assistant, runtime and app-server sessions. */
    fun switchesEngine(s: Session, features: Set<String>): Boolean =
        ENGINE_SWITCH in features && !s.assistant && !s.archived && !s.awaitingFirstMessage && !s.hasSource && s.isLive &&
            !s.isStoppedAgent && s.spaceKind != "codex_app" && s.agentState != AgentState.Offline && !s.paneId.isNullOrBlank() && s.canSend &&
            s.capabilities?.send != false && when (engine(s)) {
                "claude" -> canSwitchModel(s)
                "codex" -> true
                else -> false
            }

    private fun canPickProvider(s: Session, kind: String, features: Set<String>): Boolean =
        if (kind == engine(s)) switchesLauncher(s, features)
        else (kind == "claude" || kind == "codex") && switchesEngine(s, features)

    /** A new model of the already-confirmed target engine is a refinement of the same pending handoff. */
    fun needsEngineConfirmation(s: Session, step: ModeStep.Launcher): Boolean =
        step.agent != null && step.agent != pendingEngine(s)

    fun pendingEngine(s: Session): String? = s.pendingSwitch
        ?.takeIf { it.launcher.isNotEmpty() && it.launcher != launcher(s) }
        ?.agent?.takeIf { it.isNotBlank() && engineId(it) != engine(s) }?.let(::engineId)

    /** The synthetic catalog entry that stands for following the launcher's own default (e.g. Claude Code's `default`). */
    const val LAUNCHER_DEFAULT_MODEL_ID = "default"

    /**
     * The model an Agent's pill and panel name (#26575 / #26534 / #27373): the one requested/picked, never what a
     * gateway echoed in [Session.model]. `requestedModel` is authoritative when non-null (`""` means launcher default);
     * null means an older node or observed session, falling back to [Session.model].
     */
    fun sessionDisplayModel(s: Session): String? =
        if (s.requestedModel != null) s.requestedModel else s.model

    /** The model a launcher runs given none ([AgentModel.isDefault]). */
    fun defaultModel(models: List<AgentModel>): AgentModel? = models.firstOrNull { it.isDefault }

    /**
     * The row of [models] the session runs: exact match (any case) first across id/resolved/aliases,
     * else [ModelPanel.isCurrentModel]; the default entry only when no other row matches; empty/null selects default.
     */
    fun currentModelRow(models: List<AgentModel>, model: String?): AgentModel? {
        if (model.isNullOrEmpty()) return defaultModel(models)
        val c = model.lowercase(Locale.ROOT)
        val exact = models.filter { m ->
            m.id.lowercase(Locale.ROOT) == c ||
                m.resolved?.lowercase(Locale.ROOT) == c ||
                m.aliases.any { it.lowercase(Locale.ROOT) == c }
        }
        val hits = exact.ifEmpty { models.filter { ModelPanel.isCurrentModel(it.id, it.resolved, model, it.aliases) } }
        return hits.firstOrNull { !it.isDefault } ?: hits.firstOrNull()
    }

    /** A model id said briefly where no list names it (#26575 / #26534): friendly display name via [ModelNames.display]. */
    fun modelLabel(id: String): String {
        val trimmed = id.trim()
        return ModelNames.display(trimmed).ifEmpty { trimmed }
    }

    private fun listedName(list: LauncherModels?, id: String): String {
        val concrete = list?.models.orEmpty().filterNot { it.id == LAUNCHER_DEFAULT_MODEL_ID }
        return currentModelRow(concrete, id)?.label ?: modelLabel(id)
    }

    /**
     * What a launcher runs when no model is given, by friendly name (`""` when unknown), mirroring
     * `web/src/lib/session-models.ts` `defaultRunsName`.
     */
    fun defaultRunsName(list: LauncherModels?, fixed: String? = null, followed: String? = null): String {
        if (list?.locked != null) return fixed?.takeIf(String::isNotBlank)?.let(::modelLabel).orEmpty()
        if (!followed.isNullOrBlank()) return listedName(list, followed)
        val d = list?.let { defaultModel(it.models) } ?: return fixed?.takeIf(String::isNotBlank)?.let(::modelLabel).orEmpty()
        val resolved = d.resolved
        if (!resolved.isNullOrBlank()) return listedName(list, resolved)
        return if (d.id == LAUNCHER_DEFAULT_MODEL_ID) "" else d.label
    }

    /** A model of a list as a panel row ([listed] false: the model that runs, which its list doesn't name). */
    private fun panelModel(
        m: AgentModel,
        engine: String,
        current: Boolean,
        s: Session,
        listed: Boolean = true,
        list: LauncherModels? = null,
        fixed: String? = null,
        driver: DriverDescriptorWire? = null,
    ): PanelModel {
        val defaultEntry = m.id == LAUNCHER_DEFAULT_MODEL_ID && !m.custom
        val runs = if (defaultEntry) defaultRunsName(list, fixed = fixed).takeIf(String::isNotEmpty) else null
        return PanelModel(
            id = m.id,
            name = m.label,
            description = m.description?.takeIf(String::isNotBlank),
            resolved = m.resolved?.takeIf(String::isNotBlank),
            aliases = m.aliases,
            efforts = when {
                engine == "agy" && ModelVariantGroups.effortVariantBase(m.id, m.defaultEffort) != null -> emptyList()
                current && s.efforts.isNotEmpty() -> s.efforts
                listed && !m.custom -> m.selectableEfforts
                driver != null -> driver.knownEffortLevels.map { it.raw }
                    .ifEmpty { if (driver.family == DriverFamily.Claude) CLAUDE_EFFORTS else emptyList() }
                engine == "claude" -> CLAUDE_EFFORTS
                else -> emptyList()
            },
            sessionEffortOnly = current && s.sourceKind == "claude_desktop",
            defaultEffort = m.defaultEffort?.takeIf(String::isNotBlank),
            custom = m.custom,
            providerDefault = m.isDefault || defaultEntry,
            speeds = if (current && SessionSpeed.canSwitch(s)) SessionSpeed.options(s) else emptyList(),
            contextSize = ModelNames.contextSize(m.id).ifEmpty { ModelNames.withoutContextQualifier(m.name).second },
            runs = runs,
        )
    }

    /** A typed id reaches the agent: descriptor-aware when [driver] is supplied, else Claude Code or Codex. */
    fun typedModelOffered(engine: String, list: LauncherModels?): Boolean = typedModelOffered(engine, list, driver = null)

    fun typedModelOffered(engine: String, list: LauncherModels?, driver: DriverDescriptorWire?): Boolean {
        if (list?.locked != null) return false
        if (driver != null) {
            return when (driver.family) {
                DriverFamily.Claude, DriverFamily.Codex -> true
                DriverFamily.Agy, DriverFamily.Traex -> false
                is DriverFamily.Unknown -> driver.runtime?.managed == true && driver.behaviors?.modelCatalog == true
            }
        }
        return engine == "claude" || engine == "codex"
    }

    /**
     * The panel's providers and state for [s]: [launchers] the computer's (null before they are read), [listOf] what was
     * read for each, [features] the hub's. The session's own launcher is always there, at its place in the list or first.
     */
    fun panel(s: Session, launchers: List<AgentLauncher>?, listFor: (String) -> ModelList, features: Set<String>): PanelData {
        val own = launcher(s)
        val engine = engine(s)
        val modelSwitch = canSwitchModel(s)
        val switching = switchesLauncher(s, features) || switchesEngine(s, features)
        val all = launchers.orEmpty()
        val names = if (all.any { it.name == own }) all.map { it.name } else listOf(own) + all.map { it.name }
        val ownList = listFor(own).list
        val active = sessionDisplayModel(s)
        val row = if (active == null) null else currentModelRow(ownList?.models.orEmpty(), active)
        val fallbackModel = active?.takeIf(String::isNotEmpty) ?: s.model?.takeIf(String::isNotEmpty)
        val providers = names.map { name ->
            val e = listFor(name)
            val mine = name == own
            val launcherEntry = all.firstOrNull { it.name == name }
            val fixed = launcherEntry?.let(::launcherExplicitModel)
            val entryDriver = launcherEntry?.driver ?: if (mine) s.driver else null
            val kind = if (mine) engine else launcherEngine(name, e.list?.agent?.takeIf(String::isNotEmpty) ?: launcherEntry?.agentType, launcherEntry?.driver)
            val other = !mine && canPickProvider(s, kind, features)
            var models: List<PanelModel>? = null
            var loading = false
            var error: String? = null
            if (!e.read) {
                if (e.error != null) error = e.error else loading = true
                // the model it runs stays there while its list is read or couldn't be: its Customize still works
                if (mine && fallbackModel != null) {
                    models = listOf(panelModel(AgentModel(fallbackModel, modelLabel(fallbackModel)), kind, true, s, listed = false, driver = entryDriver))
                }
            } else {
                var list = e.list?.models.orEmpty().map { panelModel(it, kind, mine && it == row, s, list = e.list, fixed = fixed, driver = entryDriver) }
                // a launcher that fixes its own --model takes no model with a switch: its default entry, only
                if (other && e.list?.locked != null) list = list.filter { it.id == defaultModel(e.list.models)?.id }
                // the model it runs, when the list doesn't name it
                if (mine && row == null && fallbackModel != null) {
                    list = list + panelModel(AgentModel(fallbackModel, modelLabel(fallbackModel)), kind, true, s, listed = false, driver = entryDriver)
                }
                models = list
            }
            val unavailable = when {
                other -> null
                !mine -> if (kind == engine) PanelReason.OtherProvider else PanelReason.OtherEngine(engine, kind)
                !modelSwitch -> PanelReason.ModelFixed(engine)
                else -> null
            }
            PanelProvider(id = name, name = launcherEntry?.title ?: name, engine = kind, models = models, loading = loading, error = error,
                locked = mine && modelSwitch && e.list?.locked != null, unavailable = unavailable,
                typable = (other || (mine && modelSwitch)) && typedModelOffered(kind, e.list, entryDriver),
                direct = isDirectApiEngine(kind))
        }
        val model = row?.id ?: fallbackModel
        val currentEffort = if (engine == "agy" && ModelVariantGroups.splitAgyEffortVariant(model) != null) {
            null
        } else {
            ModelVariantGroups.effortOfModel(row, active) ?: ModelPanel.normalizeEffort(s.effort)
        }
        val ps = s.pendingSwitch?.takeIf { it.launcher.isNotEmpty() && it.launcher != own }
        val state = PanelState(
            current = model?.takeIf(String::isNotEmpty)?.let {
                PanelConfig(own, it, currentEffort, speed = SessionSpeed.current(s)).clean()
            },
            pending = ps?.let { PanelConfig(it.launcher, it.model?.takeIf(String::isNotEmpty) ?: defaultModel(listFor(it.launcher).list?.models.orEmpty())?.id.orEmpty(), it.effort).clean() },
            // the models that switch at once: the session's own launcher's
            recommended = if (modelSwitch) listOf(own) else emptyList(),
            busy = if (modelSwitch || switching) busy(s) else null,
            note = ps?.let { if (!it.agent.isNullOrEmpty() && engineId(it.agent) != engine) PanelNote.Engine else PanelNote.Pending(providerName(it.launcher, all)) }
                ?: PanelNote.NextStart.takeIf { s.stoppedClaudeModes },
        )
        return PanelData(providers, state)
    }

    private fun providerName(name: String, launchers: List<AgentLauncher>) = launchers.firstOrNull { it.name == name }?.title ?: name

    /**
     * What applying [config] sends, in order. On the session's own launcher: a switch that waits is dropped first, then
     * the model, then the effort, each only when it differs from the session's. On another launcher of the engine (a hub
     * with [LAUNCHER_SWITCH], or the other engine with [ENGINE_SWITCH]): one request recording the switch, with the model
     * unless it is that launcher's default entry
     * and the effort when the setup has one; nothing when that very switch waits already. null: it can't be applied here.
     */
    fun pickPlan(
        s: Session, config: PanelConfig, listFor: (String) -> LauncherModels?, features: Set<String>,
        providers: List<AgentLauncher>? = null,
    ): List<ModeStep>? {
        val own = launcher(s)
        if (config.provider != own) {
            val entry = providers?.firstOrNull { it.name == config.provider }
            if (providers != null && entry == null) return null
            return switchPlan(s, config, listFor(config.provider), entry, features)
        }
        val models = listFor(own)?.models.orEmpty()
        val requestedEffort = ModelPanel.normalizeEffort(config.effort)
        val isAgy = engine(s) == "agy"
        val resolvedVariant = if (isAgy && requestedEffort != null) {
            ModelVariantGroups.resolveAgyEffortVariant(config.model, requestedEffort)
        } else null
        val effectiveModel = if (resolvedVariant != null && (models.isEmpty() || models.any { it.id.equals(resolvedVariant, ignoreCase = true) })) {
            resolvedVariant
        } else {
            config.model
        }
        val effectiveEffort = if (resolvedVariant != null && effectiveModel == resolvedVariant) null else requestedEffort
        val row = models.firstOrNull { it.id.equals(effectiveModel, ignoreCase = true) }
        val active = sessionDisplayModel(s)
        val current = if (active == null) null else currentModelRow(models, active)
        val same = if (row != null) {
            row == current || (!active.isNullOrEmpty() && ModelPanel.isCurrentModel(row.id, row.resolved, active, row.aliases))
        } else {
            effectiveModel == active
        }
        if (!same && (!canSwitchModel(s) || (row == null && ModelPanel.typedModelId(effectiveModel) == null))) return null
        val currentEffort = ModelPanel.normalizeEffort(s.effort)
        val effortAfterModel = (if (!same && isAgy) row?.defaultEffort else null) ?: currentEffort
        return buildList {
            if (s.pendingSwitch?.launcher?.let { it.isNotEmpty() && it != own } == true) add(ModeStep.Launcher(own, own))
            if (!same) add(ModeStep.Model(row?.id ?: effectiveModel))
            effectiveEffort?.takeIf { it != effortAfterModel }?.let { add(ModeStep.Effort(it)) }
            if (same) SessionSpeed.step(s, config.effectiveSpeed)?.let { add(it) }
        }
    }

    private fun switchPlan(
        s: Session, config: PanelConfig, list: LauncherModels?, entry: AgentLauncher?, features: Set<String>,
    ): List<ModeStep>? {
        val declared = list?.agent?.takeIf(String::isNotEmpty) ?: entry?.agentType
        val entryDriver = entry?.driver
        val kind = if (entryDriver != null) launcherEngine(config.provider, declared, entryDriver)
            else declared?.let { launcherEngine(config.provider, it) } ?: return null
        if (!canPickProvider(s, kind, features) || busy(s) != null) return null
        val row = list?.models?.firstOrNull { it.id == config.model }
        if (row == null && ModelPanel.typedModelId(config.model) == null) return null
        val model = config.model.takeUnless { row?.isDefault == true }
        if (model != null && list?.locked != null) return null
        val step = ModeStep.Launcher(config.provider, launcher(s), model, config.effort, kind.takeUnless { it == engine(s) })
        val ps = s.pendingSwitch
        if (ps != null && ps.launcher == step.launcher && ps.agent?.takeIf(String::isNotEmpty) == step.agent && ps.model?.takeIf(String::isNotEmpty) == step.model &&
            ps.effort?.takeIf(String::isNotEmpty) == step.effort) return emptyList()
        return listOf(step)
    }

    /** What the pill says: the engine, the launcher and the requested/running model (never a gateway echo), the effort. */
    fun pill(s: Session, own: ModelList, launchers: List<AgentLauncher>?): PillView {
        val active = sessionDisplayModel(s)
        val row = if (active == null) null else currentModelRow(own.list?.models.orEmpty(), active)
        val fixed = launchers.orEmpty().firstOrNull { it.name == launcher(s) }?.let(::launcherExplicitModel)
        val runs = if (active == "" && row?.id == LAUNCHER_DEFAULT_MODEL_ID) {
            defaultRunsName(own.list, fixed = fixed).takeIf(String::isNotEmpty)
        } else null
        val eng = engine(s)
        val (rawModel, variantEffort) = when {
            runs != null -> runs to null
            active == "" && row == null && !s.model.isNullOrEmpty() -> modelLabel(s.model!!) to null
            row != null -> ModelVariantGroups.pillModel(row, active)
            !active.isNullOrEmpty() -> {
                val agyParts = if (eng == "agy") ModelVariantGroups.splitAgyEffortVariant(active) else null
                if (agyParts != null) {
                    modelLabel(agyParts.base + agyParts.window) to agyParts.effort
                } else {
                    modelLabel(active) to null
                }
            }
            else -> null to null
        }
        val sessionEffort = ModelPanel.normalizeEffort(s.effort)
            ?.takeUnless { ModelVariantGroups.effortOfModel(row, active) != null }
        val effort = if (variantEffort != null && (eng == "agy" || sessionEffort == null)) variantEffort else sessionEffort
        val model = ModelVariantGroups.pillDisplayName(rawModel, effort, eng)
        return PillView(
            PillSetup(
                eng,
                providerName(launcher(s), launchers.orEmpty()),
                model,
                effort,
                SessionSpeed.badge(s),
            ),
            loading = !own.read && own.loading && model == null,
            failed = !own.read && own.error != null && model == null,
        )
    }

    /**
     * The switch waiting for the next message, as the pill draws it: that launcher, the model picked (its list's name once
     * read; none picked: what its default runs), the effort picked or the one it runs with now. null: none waits.
     */
    fun pendingPill(s: Session, listFor: (String) -> ModelList, launchers: List<AgentLauncher>?, defaultModelName: String): PillSetup? {
        val ps = s.pendingSwitch?.takeIf { it.launcher.isNotEmpty() && it.launcher != launcher(s) } ?: return null
        val list = listFor(ps.launcher).list
        val models = list?.models.orEmpty()
        val row = currentModelRow(models, ps.model)
        val engine = ps.agent?.takeIf(String::isNotEmpty)?.let(::engineId) ?: engine(s)
        val fixed = launchers.orEmpty().firstOrNull { it.name == ps.launcher }?.let(::launcherExplicitModel)
        val defaultRuns = if (ps.model.isNullOrEmpty()) defaultRunsName(list, fixed = fixed).takeIf(String::isNotEmpty) else null
        val psModel = ps.model
        val (rawModel, variantEffort) = when {
            defaultRuns != null -> defaultRuns to null
            row != null -> ModelVariantGroups.pillModel(row, psModel)
            !psModel.isNullOrEmpty() -> {
                val agyParts = if (engine == "agy") ModelVariantGroups.splitAgyEffortVariant(psModel) else null
                if (agyParts != null) {
                    modelLabel(agyParts.base + agyParts.window) to agyParts.effort
                } else {
                    modelLabel(psModel) to null
                }
            }
            else -> defaultModelName to null
        }
        val effort = ModelPanel.normalizeEffort(ps.effort)
            ?: variantEffort
            ?: ModelPanel.normalizeEffort(if (engine != engine(s)) row?.defaultEffort else s.effort)
        val model = ModelVariantGroups.pillDisplayName(rawModel, effort, engine)
        return PillSetup(engine, providerName(ps.launcher, launchers.orEmpty()), model, effort)
    }

    /** A message refused because the switch it was to carry out first could not be (409 with a `switch_*` code): the switch is dropped. */
    fun switchRefused(status: Int?, code: String?): Boolean = status == 409 && code?.startsWith("switch_") == true
}
