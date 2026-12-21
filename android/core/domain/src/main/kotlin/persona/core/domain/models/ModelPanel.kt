package persona.core.domain.models

import persona.core.contracts.api.AgentModel
import java.util.Locale

/**
 * The unified model panel's data (#5055; the web's `lib/model-panel.ts` from #5032, after Cindy's model selector;
 * docs/web/web.md "Model pill and model panel"): the providers a chat can run on and their models, the setup that runs
 * now, and what the panel keeps on the phone (favorites, recent setups, per-model customizations). Each chat kind builds
 * them from its own sources ([AgentModelPanel], [PersonaModelPanel]); the design system's panel draws them.
 */

/** One model of a provider, as the panel shows and picks it. */
data class PanelModel(
    /** What a pick sends (Claude Code's aliases too: opus, sonnet…). */
    val id: String,
    val name: String,
    val description: String? = null,
    /** The concrete model an alias stands for under this provider. */
    val resolved: String? = null,
    /** Other spellings folded into this row; each still selects it. Empty on an older hub. */
    val aliases: List<String> = emptyList(),
    /** Thinking efforts it takes, weakest first; empty: no effort control. */
    val efforts: List<String> = emptyList(),
    /** The effort it runs with when none is set: the slider's "Recommended" stop. */
    val defaultEffort: String? = null,
    /** An id typed before for this provider: listed after its own models. */
    val custom: Boolean = false,
    /** It stands for whatever its provider runs when no model is given (a launcher's default entry). */
    val providerDefault: Boolean = false,
    /** The current Desktop model reports its session value independently of saved choices. */
    val sessionEffortOnly: Boolean = false,
    /** Ordered live speed choices offered for this model (#14495); empty on older hubs or when unsupported. */
    val speeds: List<SpeedOption> = emptyList(),
    /** Context window carried by the model id or list name (e.g. `"1M"`); empty when none. */
    val contextSize: String = "",
    /** For a provider's Default row: the friendly name of the model it currently runs; null for concrete rows. */
    val runs: String? = null,
    /** True when [runs] comes from Model settings rather than the launcher's own default. */
    val runsFromSettings: Boolean = false,
    /** Effort-suffixed sibling models folded into this row (#12315, #14392, #14436). */
    val variants: EffortVariants? = null,
) {
    /** Stable key for per-model preference overrides: the folded family base ID when folded, else [id]. */
    val overrideId: String get() = variants?.base ?: id
}

/** Why a provider's rows can't be picked here, in the words the UI gives each. */
sealed interface PanelReason {
    /** Another launcher of the engine in a running Agent, on a hub without `launcher_switch`. */
    data object OtherProvider : PanelReason
    /** Another engine: "Switching from [from] to [to] needs a new conversation" (engine ids: claude, codex…). */
    data class OtherEngine(val from: String, val to: String) : PanelReason
    /** The session's own launcher where its agent can't change the model while it runs (a Codex thread). */
    data class ModelFixed(val engine: String) : PanelReason
    /** The launcher fixes its own `--model`. */
    data object Locked : PanelReason
    /** The agent works or waits on the user: picks wait for the turn to end. */
    data object Busy : PanelReason
    /** The chat's provider is not on its computer any more. */
    data object ProviderGone : PanelReason
    /** This connection cannot receive separate task follow-up instructions. */
    data object SupervisionUnavailable : PanelReason
    /** The hub's own words (a provider that can't run Persona chats there). */
    data class Hub(val words: String) : PanelReason
}

/** One provider: a launcher (rc-file alias, PATH wrapper, built-in claude, Persona-managed) or a hosted provider. */
data class PanelProvider(
    /** Launcher name: what a pick sends as the provider. */
    val id: String,
    /** What the rail, the group header and the rows call it. */
    val name: String,
    /** The engine it runs (claude, codex, api…). */
    val engine: String,
    /** null: not read yet. */
    val models: List<PanelModel>? = null,
    val loading: Boolean = false,
    /** Reading the list failed: the group says so and offers Retry. */
    val error: String? = null,
    /** The launcher fixes its own model: its rows can't be picked. */
    val locked: Boolean = false,
    /** None of its models can be picked here, and why. */
    val unavailable: PanelReason? = null,
    /** It takes a model id typed into the search ("Use “…”"). */
    val typable: Boolean = false,
    /** True when this provider represents a direct API endpoint (`kind == "api"`) rather than an Agent runtime launcher. */
    val direct: Boolean = false,
) {
    /** Whether this provider represents a direct API endpoint rather than an Agent runtime launcher. */
    val isDirectApi: Boolean get() = AgentModelPanel.isDirectApiEngine(engine, direct)
}

/** A setup: what a pick applies, what a favorite or a recent entry keeps. */
data class PanelConfig(
    val provider: String,
    val model: String,
    val effort: String? = null,
    val fast: Boolean? = null,
    val speed: String? = null,
) {
    /** Canonical speed id (`standard`, `fast`, `ultrafast`, …), accepting legacy saved `fast = true`. */
    val effectiveSpeed: String? get() = speed?.takeIf(String::isNotEmpty)?.let(SessionSpeed::speedId)
        ?: if (fast == true) SessionSpeed.FAST else null

    /** Without empty parts: no effort rather than "" or "auto", no Fast rather than false, no empty speed. */
    fun clean(): PanelConfig = PanelConfig(
        provider, model, ModelPanel.normalizeEffort(effort), fast?.takeIf { it },
        speed?.takeIf(String::isNotEmpty)?.let(SessionSpeed::speedId),
    )

    /** The same setup: provider, model, effort and speed all alike (legacy unset speed equals `standard`). */
    fun same(other: PanelConfig?): Boolean = other != null && provider == other.provider && model == other.model &&
        ModelPanel.normalizeEffort(effort).orEmpty() == ModelPanel.normalizeEffort(other.effort).orEmpty() &&
        (effectiveSpeed ?: SessionSpeed.STANDARD) == (other.effectiveSpeed ?: SessionSpeed.STANDARD)
}

/** What the chat runs and may switch to right now. */
data class PanelState(
    /** What runs now; null while unknown. */
    val current: PanelConfig? = null,
    /** A switch accepted for the next message (a launcher switch). */
    val pending: PanelConfig? = null,
    /** Providers whose models switch without a restart: Recommended is the current model, then their other models. */
    val recommended: List<String> = emptyList(),
    /** Why no pick applies right now: rows are off and this is the note on top. */
    val busy: PanelReason? = null,
    /** A warning line on top of the list: a waiting switch's consequence ([PanelNote]). */
    val note: PanelNote? = null,
    /** The choice is for a chat that hasn't started yet: no Recommended group. */
    val starting: Boolean = false,
)

/** The panel's warning line. */
sealed interface PanelNote {
    /** "Switches on your next message: the Agent restarts on [provider] and keeps this conversation". */
    data class Pending(val provider: String) : PanelNote
    /** "Switching engines rebuilds context and may lose content". */
    data object Engine : PanelNote
    /** "Takes effect on next start" (stopped Claude Code terminal session, #28559). */
    data object NextStart : PanelNote
}

/** Where favorites, recent setups and customizations are kept apart: an Agent's providers are not a Persona chat's. */
enum class PanelScope(val key: String) { Agent("agent"), Assistant("assistant") }

/** A favorite: a copy of a whole setup, told apart by [uid]. */
data class PanelFavorite(val uid: String, val setup: PanelConfig)

/** A model's own setup, changed in its Customize page: what a pick of its row sends instead of the recommended one. */
data class PanelOverride(val effort: String? = null, val fast: Boolean? = null, val speed: String? = null) {
    val effectiveSpeed: String? get() = speed?.takeIf(String::isNotEmpty)?.let(SessionSpeed::speedId)
        ?: if (fast == true) SessionSpeed.FAST else null
}

/** What the panel keeps on the phone for one scope. */
data class PanelPrefs(
    val favorites: List<PanelFavorite> = emptyList(),
    val recent: List<PanelConfig> = emptyList(),
    val overrides: Map<String, PanelOverride> = emptyMap(),
) {
    /** [config] saved as a copy at the end; an identical setup already saved is not saved twice. */
    fun addFavorite(config: PanelConfig, uid: String): PanelPrefs =
        if (favorites.any { it.setup.same(config) }) this else copy(favorites = favorites + PanelFavorite(uid, config.clean()))

    fun removeFavorite(uid: String): PanelPrefs = copy(favorites = favorites.filterNot { it.uid == uid })

    /** A favorite's Customize edit: cleans [setup], and drops the edited favorite if it becomes identical to another. */
    fun updateFavorite(uid: String, setup: PanelConfig): PanelPrefs {
        if (favorites.none { it.uid == uid }) return this
        val next = PanelFavorite(uid, setup.clean())
        if (favorites.any { it.uid != uid && it.setup.same(next.setup) }) return removeFavorite(uid)
        return copy(favorites = favorites.map { if (it.uid == uid) next else it })
    }

    /** After [config] applied: it moves to the front of Recent (once), [RECENT_MAX] at most. */
    fun pushRecent(config: PanelConfig): PanelPrefs =
        copy(recent = (listOf(config.clean()) + recent.filterNot { it.same(config) }).take(RECENT_MAX))

    /** A Customize edit of [model]'s own setup (a part set to null is dropped; nothing left: no override). */
    fun setOverride(provider: String, model: String, patch: PanelOverride): PanelPrefs {
        val key = overrideKey(provider, model)
        val had = overrides[key]
        val merged = PanelOverride(patch.effort ?: had?.effort, patch.fast ?: had?.fast, patch.speed ?: had?.speed)
        val kept = PanelOverride(
            merged.effort?.takeIf(String::isNotEmpty),
            merged.fast,
            merged.speed?.takeIf(String::isNotEmpty)?.let(SessionSpeed::speedId),
        )
        return copy(overrides = if (kept.effort == null && kept.fast == null && kept.speed == null) overrides - key else overrides + (key to kept))
    }

    /** "Reset to recommended": the model's override goes. */
    fun resetOverride(provider: String, model: String): PanelPrefs = copy(overrides = overrides - overrideKey(provider, model))

    companion object {
        /** Recent keeps this many setups, most recent first. */
        const val RECENT_MAX = 5
        fun overrideKey(provider: String, model: String) = "$provider\n$model"
    }
}

/** What the list shows: one rail cell's view. A search shows All whatever cell is on. */
sealed interface PanelView {
    data object Recent : PanelView
    data object Favorites : PanelView
    data object All : PanelView
    data class Provider(val id: String) : PanelView
}

/** One row of the list. */
data class PanelRow(
    /** Unique in the list. */
    val key: String,
    val kind: Kind,
    val provider: PanelProvider,
    val model: PanelModel,
    /** What picking it sends. */
    val setup: PanelConfig,
    /** A favorite row's favorite. */
    val favorite: PanelFavorite? = null,
    /** The favorite with the same setup (a recent row's star). */
    val starredUid: String? = null,
    /** It runs now: the selected fill. */
    val current: Boolean = false,
    /** A model row with an override of its own. */
    val customized: Boolean = false,
) {
    /** A model of a provider's list (also in Recommended), a favorite's copy, a recent setup, or "Use “…”" for a typed id. */
    enum class Kind { Model, Favorite, Recent, Typed }

    enum class EffortEdit { ReadOnly, Live, Preference }

    fun effortEdit(live: Boolean): EffortEdit = when {
        model.sessionEffortOnly -> EffortEdit.ReadOnly
        live -> EffortEdit.Live
        else -> EffortEdit.Preference
    }

    val reportsSessionEffort: Boolean get() = current && kind == Kind.Model && model.sessionEffortOnly
    val shownEffort: String get() = if (reportsSessionEffort) setup.effort.orEmpty() else ModelPanel.shownEffort(setup, model)
}

data class PanelSection(
    val key: String,
    val kind: Kind,
    val provider: PanelProvider? = null,
    val rows: List<PanelRow>,
    /** The provider's list is still being read: its header and a spinner. */
    val loading: Boolean = false,
) {
    enum class Kind { Favorites, Recent, Recommended, Provider }
}

object ModelPanel {
    /**
     * The effort value a session reports when none is explicitly set (#26575 / #26534):
     * the model decides, never shown as an effort level of its own.
     */
    const val AUTO_EFFORT = "auto"

    /** Returns null for blank or [AUTO_EFFORT] values so "auto" is never treated as an explicit effort level. */
    fun normalizeEffort(effort: String?): String? =
        effort?.trim()?.takeIf { it.isNotEmpty() && !it.equals(AUTO_EFFORT, ignoreCase = true) }

    /**
     * Whether two launcher model ids name the same model: equal after trimming, ignoring case and a trailing `[1m]`,
     * or one is the other's `/` suffix at a boundary (gateway routing prefix). Mirrors `web/src/lib/model-switch.ts`
     * `sameLauncherModel`.
     */
    fun sameLauncherModel(a: String?, b: String?): Boolean {
        val x = a.orEmpty().trim().lowercase(Locale.ROOT).removeSuffix("[1m]")
        val y = b.orEmpty().trim().lowercase(Locale.ROOT).removeSuffix("[1m]")
        if (x.isEmpty() || y.isEmpty()) return false
        if (x == y) return true
        return ('/' in x && x.endsWith("/$y")) || ('/' in y && y.endsWith("/$x"))
    }

    /** Whether [model] of [provider] runs now ([current]): the row named exactly what runs when its list has one, else one an alias stands for. */
    fun runsNow(provider: PanelProvider, model: PanelModel, current: PanelConfig?): Boolean {
        if (current == null || current.provider != provider.id) return false
        val want = current.model.lowercase(Locale.ROOT)
        if (provider.models.orEmpty().any { it.id.lowercase(Locale.ROOT) == want }) return model.id.lowercase(Locale.ROOT) == want
        return isCurrentModel(model.id, model.resolved, current.model, model.aliases)
    }

    /** Whether a model ([id], the model it stands for [resolved], or a folded [aliases] spelling) is [current], in any case. */
    fun isCurrentModel(id: String, resolved: String?, current: String?, aliases: List<String> = emptyList()): Boolean {
        if (current.isNullOrBlank()) return false
        return sameLauncherModel(current, id) ||
            sameLauncherModel(current, resolved) ||
            aliases.any { sameLauncherModel(current, it) }
    }

    private fun takes(model: PanelModel, effort: String?): String? {
        val normalized = normalizeEffort(effort) ?: return null
        return normalized.takeIf { it in model.efforts }
    }
    private fun takesSpeed(model: PanelModel, speed: String?) = speed?.takeIf { s -> s.isNotEmpty() && model.speeds.any { it.id == s } }

    /**
     * The setup a model's row stands for, and what picking it sends. The model that runs now shows what runs (its
     * effort, else its override's unless the chat hasn't started); any other its override's effort, else in a running
     * chat the effort running now when it takes it (#26575 / #26534), else none (its own default). Speed only where
     * the model offers it: as it runs (defaulting to `standard` when unreported), or its override.
     */
    fun rowSetup(provider: PanelProvider, model: PanelModel, state: PanelState, override: PanelOverride?): PanelConfig {
        val current = state.current
        val now = runsNow(provider, model, current)
        val currentEffort = normalizeEffort(current?.effort)
        val kept = if (state.starting) null else currentEffort
        val effort = if (now && model.sessionEffortOnly) currentEffort
            else if (now) takes(model, currentEffort) ?: (if (state.starting) null else takes(model, override?.effort))
            else takes(model, override?.effort) ?: takes(model, kept)
        val fast = if (now) current?.fast else override?.fast
        val speed = if (now) takesSpeed(model, current?.effectiveSpeed ?: SessionSpeed.STANDARD)
            else takesSpeed(model, override?.effectiveSpeed)
        return PanelConfig(provider.id, model.id, effort, fast, speed).clean()
    }

    /**
     * True when picking [row] in a running chat switches models and drops the session's current thinking effort
     * because the target model does not support it (#26575 #5).
     */
    fun effortNotKept(row: PanelRow, state: PanelState, running: Boolean = !state.starting): Boolean {
        if (!running || row.current || state.starting) return false
        val was = normalizeEffort(state.current?.effort) ?: return false
        return normalizeEffort(row.setup.effort) == null && was !in row.model.efforts
    }

    /**
     * Returns `(modelDisplayName, droppedEffort)` when applying [config] in a running chat switches models and drops
     * the session's current thinking effort because the target model does not support it (#26575 #5). Returns `null`
     * for non-running / starting chats, same-model picks, kept/overridden efforts, or when the target supports it.
     */
    fun effortNotKept(
        config: PanelConfig,
        providers: List<PanelProvider>,
        state: PanelState,
        running: Boolean = !state.starting,
    ): Pair<String, String>? {
        if (!running || state.starting) return null
        val was = normalizeEffort(state.current?.effort) ?: return null
        if (normalizeEffort(config.effort) != null) return null
        val provider = providers.firstOrNull { it.id == config.provider } ?: return null
        val target = provider.models.orEmpty().firstOrNull {
            it.id == config.model || sameLauncherModel(it.id, config.model)
        } ?: return null
        if (runsNow(provider, target, state.current) || was in target.efforts) return null
        val targetBase = variantBase(target)
        if (targetBase != null) {
            val siblings = provider.models.orEmpty().filter { variantBase(it)?.equals(targetBase, ignoreCase = true) == true }
            if (siblings.size > 1) {
                if (siblings.any { runsNow(provider, it, state.current) }) return null
                if (siblings.any { it.defaultEffort.equals(was, ignoreCase = true) }) return null
                return ModelVariantGroups.variantName(siblings.map { it.name }, targetBase) to was
            }
        }
        return (target.runs ?: target.name) to was
    }

    /** A saved copy as it applies to the model now: an effort or speed it no longer takes is left out. A list not read yet keeps the copy. */
    fun copySetup(copy: PanelConfig, model: PanelModel, listed: Boolean): PanelConfig =
        if (!listed) copy.clean() else PanelConfig(
            copy.provider, model.id, if (model.variants != null) null else takes(model, copy.effort),
            copy.fast.takeIf { model.speeds.isEmpty() },
            takesSpeed(model, copy.effectiveSpeed ?: SessionSpeed.STANDARD),
        ).clean()

    /** The effort a setup runs at: its own, else the model's default (never "auto"). */
    fun shownEffort(setup: PanelConfig, model: PanelModel): String =
        normalizeEffort(setup.effort) ?: normalizeEffort(model.defaultEffort) ?: ""

    /**
     * Why a row of [provider] can't be picked now (null: it can): the chat is busy, the provider can't take a pick here,
     * the launcher fixes its own model, or its list is still being read ([Loading]). The model that runs now can always
     * be picked back while a switch waits, unless the chat is busy: that drops the switch.
     */
    fun rowBlock(provider: PanelProvider, state: PanelState, current: Boolean = false): PanelReason? {
        if (current && state.pending != null && state.busy == null) return null
        state.busy?.let { return it }
        provider.unavailable?.let { return it }
        if (provider.locked) return PanelReason.Locked
        if (provider.models == null) return Loading
        return null
    }

    /** [rowBlock]'s answer for a list not read yet: nothing to say, the group shows a spinner. */
    val Loading: PanelReason = PanelReason.Hub("")

    /**
     * Whether a row's Customize opens. Recent rows and "Use “…”" have none. The model that runs now has one whenever the
     * chat applies its edits at once ([live]), even while picks are off; any other row only while it can be picked.
     */
    fun rowCustomizable(row: PanelRow, state: PanelState, live: Boolean): Boolean = when {
        row.kind == PanelRow.Kind.Recent || row.kind == PanelRow.Kind.Typed -> false
        row.kind == PanelRow.Kind.Model && row.current && live -> true
        else -> rowBlock(row.provider, state) == null && (row.model.efforts.isNotEmpty() || row.model.speeds.isNotEmpty())
    }

    /** The search (every word, any case) over the model's names, folded aliases, description and provider's name. */
    fun matches(provider: PanelProvider, model: PanelModel, query: String): Boolean = matchesWords(
        listOfNotNull(model.name, model.id, model.resolved, model.description, provider.name) + model.aliases, query)

    private fun matchesWords(fields: List<String>, query: String): Boolean {
        val words = query.trim().lowercase().split(Regex("""\s+""")).filter(String::isNotEmpty)
        if (words.isEmpty()) return true
        val text = fields.joinToString(" ").lowercase()
        return words.all { it in text }
    }

    /**
     * The ID a model would have without its level suffix when it belongs to an effort-variant family
     * (e.g. `gemini-4-neon-high` with `defaultEffort = "high"` -> `gemini-4-neon`); null for other models.
     */
    private fun variantBase(m: PanelModel): String? {
        if (m.custom || m.providerDefault || m.variants != null) return null
        return ModelVariantGroups.effortVariantBase(m.id, m.defaultEffort)
    }

    /**
     * Groups a provider's models in catalog order, placing effort-suffixed siblings of the same base model
     * together at the position of their first variant. Standalone singletons remain alone.
     */
    fun variantGroups(models: List<PanelModel>): List<List<PanelModel>> =
        ModelVariantGroups.groupVariants(models, ::variantBase)

    /**
     * Folds a multi-variant sibling group (2+ models) into a single logical [PanelModel] standing for [chosen]:
     * strips the effort qualifier from the display name, orders available effort levels weakest-first, and records
     * the sibling mapping in [PanelModel.variants].
     */
    fun foldVariants(levels: List<PanelModel>, chosen: PanelModel): PanelModel {
        val base = variantBase(levels.first()) ?: chosen.id
        val name = ModelVariantGroups.variantName(levels.map { it.name }, base)
        val sorted = levels
            .map { EffortVariantLevel(effort = it.defaultEffort.orEmpty(), id = it.id) }
            .sortedBy { ModelVariantGroups.levelRank(it.effort) }
        val first = ModelVariantGroups.defaultVariant(levels) { it.defaultEffort }.defaultEffort.orEmpty()
        val aliases = (levels.flatMap { listOf(it.id) + it.aliases } + base).distinct()
        return chosen.copy(
            name = name,
            efforts = sorted.map { it.effort },
            aliases = aliases,
            variants = EffortVariants(base = base, levels = sorted, first = first),
        )
    }

    /**
     * What choosing [effort] on a folded variant [row] applies: that level's concrete model ID with no redundant
     * standalone effort field (preserving speed). Returns null for non-folded rows or unsupported levels.
     */
    fun levelSetup(row: PanelRow, effort: String): PanelConfig? {
        val level = row.model.variants?.levels?.firstOrNull { it.effort.equals(effort, ignoreCase = true) } ?: return null
        return row.setup.copy(provider = row.provider.id, model = level.id, effort = null).clean()
    }

    private fun chosenLevel(
        provider: PanelProvider,
        levels: List<PanelModel>,
        base: String,
        state: PanelState,
        override: PanelOverride?,
    ): PanelModel {
        val defaultPick = ModelVariantGroups.defaultVariant(levels) { it.defaultEffort }
        val current = state.current
        if (current != null && current.provider == provider.id) {
            val now = levels.firstOrNull { runsNow(provider, it, current) }
            val eff = normalizeEffort(current.effort)
            if (now != null) {
                if (eff != null && !eff.equals(now.defaultEffort, ignoreCase = true)) {
                    levels.firstOrNull { it.defaultEffort.equals(eff, ignoreCase = true) }?.let { return it }
                }
                return now
            }
            if (sameLauncherModel(base, current.model)) {
                return eff?.let { e -> levels.firstOrNull { it.defaultEffort.equals(e, ignoreCase = true) } } ?: defaultPick
            }
        }
        val pending = state.pending
        if (pending != null && pending.provider == provider.id) {
            val waiting = levels.firstOrNull { isCurrentModel(it.id, it.resolved, pending.model, it.aliases) }
            val eff = normalizeEffort(pending.effort)
            if (waiting != null) {
                if (eff != null && !eff.equals(waiting.defaultEffort, ignoreCase = true)) {
                    levels.firstOrNull { it.defaultEffort.equals(eff, ignoreCase = true) }?.let { return it }
                }
                return waiting
            }
            if (sameLauncherModel(base, pending.model)) {
                return eff?.let { e -> levels.firstOrNull { it.defaultEffort.equals(e, ignoreCase = true) } } ?: defaultPick
            }
        }
        override?.effort?.let { eff ->
            levels.firstOrNull { it.defaultEffort.equals(eff, ignoreCase = true) }?.let { return it }
        }
        return defaultPick
    }

    private class Resolved(val provider: PanelProvider, val model: PanelModel, val listed: Boolean)

    /** A saved copy's model among the providers: null when its provider is gone, or its read list lacks it (unless it takes typed ids). */
    private fun resolve(providers: List<PanelProvider>, copy: PanelConfig): Resolved? {
        val provider = providers.firstOrNull { it.id == copy.provider } ?: return null
        val models = provider.models ?: return Resolved(provider, PanelModel(copy.model, copy.model), false)
        val matched = models.firstOrNull { isCurrentModel(it.id, it.resolved, copy.model, it.aliases) }
        if (matched != null) {
            val base = variantBase(matched)
            if (base != null) {
                val siblings = models.filter { variantBase(it)?.equals(base, ignoreCase = true) == true }
                if (siblings.size > 1) {
                    val eff = normalizeEffort(copy.effort)
                    val chosen = if (eff != null && !eff.equals(matched.defaultEffort, ignoreCase = true)) {
                        siblings.firstOrNull { it.defaultEffort.equals(eff, ignoreCase = true) } ?: matched
                    } else matched
                    return Resolved(provider, foldVariants(siblings, chosen), true)
                }
            }
            return Resolved(provider, matched, true)
        }
        variantGroups(models).firstOrNull { group ->
            group.size > 1 && variantBase(group.first())?.let { sameLauncherModel(it, copy.model) } == true
        }?.let { siblings ->
            val eff = normalizeEffort(copy.effort)
            val chosen = eff?.let { e -> siblings.firstOrNull { it.defaultEffort.equals(e, ignoreCase = true) } }
                ?: ModelVariantGroups.defaultVariant(siblings) { it.defaultEffort }
            return Resolved(provider, foldVariants(siblings, chosen), true)
        }
        if (provider.typable) return Resolved(provider, PanelModel(copy.model, copy.model, custom = true), false)
        return null
    }

    /**
     * The list for a view (Cindy's buildUnifiedListSections). All: Favorites, Recommended (the model that runs now, then
     * the other models of the providers in [PanelState.recommended], which leave their own group; none for a chat not
     * started yet), then one group per provider (an emptied group is left out; one whose list is being read shows a
     * spinner). A provider's view: its favorites, then its models. Favorites: the favorites only. Recent: the last setups
     * applied. A search looks through every provider, and a typed model id none of whose models answers is offered as
     * "Use “…”" in each provider that takes a pick here and takes typed ids. A provider or a model listed twice (Claude
     * Code lists `default` twice when its settings name it, #9998) is one row, the first: a key used twice in the list
     * closes the app.
     */
    fun sections(providers: List<PanelProvider>, state: PanelState, chosen: PanelView, query: String, prefs: PanelPrefs): List<PanelSection> {
        val q = query.trim()
        val view = if (q.isNotEmpty()) PanelView.All else chosen
        fun inView(p: PanelProvider) = view !is PanelView.Provider || p.id == view.id
        val out = mutableListOf<PanelSection>()

        if (view == PanelView.Recent) {
            val rows = prefs.recent.withIndex().mapNotNull { (i, c) ->
                val r = resolve(providers, c) ?: return@mapNotNull null
                val setup = copySetup(c, r.model, r.listed)
                val starred = prefs.favorites.firstOrNull { f ->
                    f.setup.provider == setup.provider && isCurrentModel(r.model.id, r.model.resolved, f.setup.model, r.model.aliases) &&
                        copySetup(f.setup, r.model, r.listed).same(setup)
                }
                val now = state.current
                val current = now != null && runsNow(r.provider, r.model, now) && setup.effort.orEmpty() == now.effort.orEmpty() &&
                    (setup.effectiveSpeed ?: SessionSpeed.STANDARD) == (now.effectiveSpeed ?: SessionSpeed.STANDARD)
                PanelRow("recent:$i", PanelRow.Kind.Recent, r.provider, r.model, setup, starredUid = starred?.uid, current = current)
            }.take(PanelPrefs.RECENT_MAX)
            return if (rows.isEmpty()) emptyList() else listOf(PanelSection("recent", PanelSection.Kind.Recent, rows = rows))
        }

        val favorites = prefs.favorites.mapNotNull { f ->
            val r = resolve(providers, f.setup) ?: return@mapNotNull null
            if (!inView(r.provider) || !matches(r.provider, r.model, q)) return@mapNotNull null
            PanelRow("fav:${f.uid}", PanelRow.Kind.Favorite, r.provider, r.model, copySetup(f.setup, r.model, r.listed), favorite = f)
        }
        if (favorites.isNotEmpty()) out += PanelSection("favorites", PanelSection.Kind.Favorites, rows = favorites)
        if (view == PanelView.Favorites) return out

        val shown = providers.filter(::inView).distinctBy { it.id }
        val groups = LinkedHashMap<String, List<PanelRow>>()
        for (p in shown) {
            val models = p.models ?: continue
            val filtered = models.distinctBy { it.id }.filter { matches(p, it, q) }
            groups[p.id] = variantGroups(filtered).map { levels ->
                if (levels.size == 1) {
                    val m = levels[0]
                    val override = prefs.overrides[PanelPrefs.overrideKey(p.id, m.id)]
                    PanelRow("model:${p.id}\n${m.id}", PanelRow.Kind.Model, p, m, rowSetup(p, m, state, override),
                        current = runsNow(p, m, state.current), customized = override != null)
                } else {
                    val base = variantBase(levels[0])!!
                    val override = prefs.overrides[PanelPrefs.overrideKey(p.id, base)]
                    val chosen = chosenLevel(p, levels, base, state, override)
                    val model = foldVariants(levels, chosen)
                    val current = levels.any { runsNow(p, it, state.current) } ||
                        (state.current != null && state.current.provider == p.id && sameLauncherModel(base, state.current.model))
                    val setup = rowSetup(p, chosen.copy(efforts = emptyList()), state, override)
                    PanelRow("model:${p.id}\n$base", PanelRow.Kind.Model, p, model, setup,
                        current = current, customized = override != null)
                }
            }
        }

        if (view == PanelView.All && !state.starting) {
            val now = state.current?.let { c -> groups[c.provider]?.firstOrNull { it.current } }
            val promoted = listOfNotNull(now) + shown.filter { it.id in state.recommended }
                .flatMap { p -> groups[p.id].orEmpty().filter { it !== now } }
            if (promoted.isNotEmpty()) {
                out += PanelSection("recommended", PanelSection.Kind.Recommended, rows = promoted)
                val moved = promoted.toSet()
                groups.keys.toList().forEach { id -> groups[id] = groups[id].orEmpty().filterNot { it in moved } }
            }
        }

        val typed = typedModelId(q)
        for (p in shown) {
            if (p.models == null) {
                // a provider that can't take a pick here has no list to wait for; a list that failed says so (not under a search)
                val waiting = p.unavailable == null && !p.locked && (p.loading || p.error == null)
                if (waiting) out += PanelSection("provider:${p.id}", PanelSection.Kind.Provider, p, emptyList(), loading = true)
                else if (q.isEmpty()) out += PanelSection("provider:${p.id}", PanelSection.Kind.Provider, p, emptyList())
                continue
            }
            val rows = groups[p.id].orEmpty().toMutableList()
            // only in a provider that takes a pick here, and only when none of its models answers the search by its own words
            if (typed != null && p.typable && p.unavailable == null && !p.locked &&
                p.models.none { matchesWords(listOfNotNull(it.name, it.id, it.resolved, it.description) + it.aliases, q) }) {
                val model = PanelModel(typed, typed, custom = true)
                rows += PanelRow("typed:${p.id}\n$typed", PanelRow.Kind.Typed, p, model, PanelConfig(p.id, typed))
            }
            if (rows.isNotEmpty()) out += PanelSection("provider:${p.id}", PanelSection.Kind.Provider, p, rows, loading = p.loading)
        }
        return out
    }

    /**
     * What is typed in the search, as a model id: one word of letters, digits and `._:/@[]-` (the hub's
     * `proto.ValidModelID`, never a command or arguments); null for words, blanks and anything else.
     */
    fun typedModelId(query: String): String? = query.trim().takeIf { it.length <= MAX_MODEL_ID && modelId.matches(it) }

    /**
     * Suggests a valid model ID when [query] appears to be a display name or has outer whitespace, returning `null`
     * when [query] is blank, already valid without outer whitespace, or cannot form a valid model ID.
     */
    fun suggestModelId(query: String, models: List<AgentModel> = emptyList()): String? {
        val trimmed = query.trim()
        if (trimmed.isEmpty()) return null
        if (typedModelId(query) != null && trimmed == query) return null

        val hyphenKey = hyphenateSlugKey(trimmed)
        for (pass in 0..1) {
            for (model in models) {
                val id = model.id
                if (id.isEmpty() || typedModelId(id) == null) continue
                val name = model.name.trim()
                val label = model.label.trim()
                val matched = if (pass == 0) {
                    id.equals(trimmed, ignoreCase = true) ||
                        name.equals(trimmed, ignoreCase = true) ||
                        label.equals(trimmed, ignoreCase = true)
                } else {
                    hyphenKey.isNotEmpty() && (
                        hyphenKey == id.lowercase() ||
                            hyphenKey == hyphenateSlugKey(name) ||
                            hyphenKey == hyphenateSlugKey(label)
                        )
                }
                if (matched) return id
            }
        }
        if (typedModelId(trimmed) != null) return trimmed
        return hyphenKey.takeIf { it.isNotEmpty() && it != trimmed && typedModelId(it) != null }
    }

    private fun hyphenateSlugKey(raw: String): String =
        raw.trim().lowercase().split(whitespace).filter { it.isNotEmpty() }.joinToString("-")

    /** `proto.MaxModelIDLen`; the rule's characters are all one byte, so characters count as bytes. */
    private const val MAX_MODEL_ID = 256
    private val whitespace = Regex("""\s+""")
    // a letter or digit first (or `~` and then one: a gateway's "latest" alias), then letters, digits and `. _ - / : @ [ ]`
    private val modelId = Regex("""^(?:[A-Za-z0-9]|~[A-Za-z0-9])[A-Za-z0-9._:/@\[\]-]*$""")
}
