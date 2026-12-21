package persona.core.domain.models

import persona.core.contracts.ModelNames
import persona.core.contracts.ModelPick
import persona.core.contracts.ProtocolCompatibility
import persona.core.contracts.Session
import persona.core.contracts.api.AgentLauncher
import persona.core.contracts.api.AgentModel
import persona.core.contracts.api.AssistantLaunchers
import persona.core.contracts.api.ConversationSwitchRequest
import persona.core.contracts.api.ConversationSwitchState
import persona.core.contracts.api.LauncherDefault
import persona.core.contracts.api.LauncherModels
import persona.core.contracts.api.launcherExplicitModel

/**
 * The model pill and panel of a Persona chat (#5055, the web's `lib/assistant-models.ts` and `lib/assistant-panel.ts`
 * from #5033; docs/assistant/model-config.md "A conversation's own model"). A Persona chat switches models freely: its
 * own pick is kept on the hub (`model_pick`, [MODEL_PICK]) and holds from the next message on every device; without one
 * the main chat follows Model configuration › Main chat and another chat keeps what it started with. The providers are
 * what the assistant's computer lists for the main chat, then what can't run it there, off with the hub's reason. A chat
 * that already runs keeps its engine unless the hub supports explicit conversation switching ([SEGMENTS]). Every pickable
 * provider switches the same way, from the next message, so Recommended is the provider the chat runs on now.
 */
object PersonaModelPanel {
    /** The hub keeps a Persona chat's pick (`PUT` / `DELETE …/conversations/{id}/model`). */
    const val MODEL_PICK = "assistant_model_pick"
    /** The hub can pin a chat's pick so Switch all models never makes it follow the defaults (`PUT …/model {"pinned"}`). */
    const val PICK_PIN = "assistant_model_pick_pin"
    /** The hub takes a model id typed by hand for a Persona chat. */
    const val TYPED_MODELS = "typed_models"
    /** The hub supports explicit cross-engine / runtime conversation switching (`…/segments` and `…/switch`). */
    const val SEGMENTS = "assistant_segments"
    /** The hub accepts a native Codex `service_tier` when starting a new assistant conversation. */
    const val START_SERVICE_TIER = "assistant_start_service_tier"

    /** Where a chat's setup comes from: its own pick; the default (the main chat, the new-chat page); or what it started with. */
    enum class Source { Pick, Default, Own }

    /** What the chat's next message runs on: [model] null is the launcher's default entry, [effort] null the default's. */
    data class Setup(
        val provider: String,
        val model: String? = null,
        val effort: String? = null,
        val source: Source,
        /** Normalized speed (`standard`, `fast`, `ultrafast`, …) chosen on start or acknowledged on the running session. */
        val speed: String? = null,
    )

    /**
     * A Persona chat as its pill sees it: [session] null on the new-chat page; [kept] the hub has [MODEL_PICK];
     * [followsDefault] the chat follows the default without a pick (main chat, leaders, background supervisor, tasks).
     */
    data class Chat(
        val session: Session?,
        val isMain: Boolean,
        val kept: Boolean,
        val config: String? = null,
        val pagePick: ModelPick? = null,
        val followsDefault: Boolean = isMain,
        /** Draft speed selected on the new-chat starter (`fast`, `ultrafast`, …); ignored on older hubs. */
        val pageSpeed: String? = null,
        /** True when the hub advertises [START_SERVICE_TIER] and this starter can send `service_tier`. */
        val startSpeedSupported: Boolean = false,
    )

    /** Native wire `service_tier` to send when starting a new assistant conversation on [model] at [speed]. */
    fun startServiceTier(model: AgentModel?, speed: String?): String? =
        model?.let { SessionSpeed.startTier(it.serviceTiers, speed) }

    /** The chat's own pick: `model_pick` on a hub that keeps it, else this page's (an older hub, the new-chat page). */
    fun pick(chat: Chat): ModelPick? {
        val s = chat.session
        if (s != null && chat.kept) return s.modelPick?.takeIf { it.launcher.isNotEmpty() }
        return chat.pagePick?.takeIf { it.launcher.isNotEmpty() }
    }

    private val engineAliases = mapOf(
        "claudecode" to "claude",
        "codexcli" to "codex",
        "geminicli" to "gemini",
        "cursoragent" to "cursor",
        "piweb" to "pi",
        "traecli" to "trae",
    )

    private fun canonicalEngine(raw: String?): String {
        val id = AgentModelPanel.engineId(raw)
        val key = id.filter { !it.isWhitespace() && it != '.' && it != '_' && it != '-' }
        return engineAliases[key] ?: id
    }

    private fun isNativeSource(source: String?): Boolean =
        source.isNullOrEmpty() || source == "zshrc" || source == "path" || source == "builtin" ||
            ProtocolCompatibility.managedProvider(source)

    /**
     * A runtime connection cannot resume a native transcript of the same engine, nor another runtime's session.
     * Different engines or connection identities require an explicit conversation switch (web `assistantSwitchNeeded`).
     */
    fun switchNeeded(session: Session, target: AgentLauncher, engine: String): Boolean {
        if (session.launcher == target.name) return false
        if (canonicalEngine(AgentModelPanel.engine(session)) != canonicalEngine(engine)) return true
        if (session.launcher?.startsWith("persona_ext_") == true || target.name.startsWith("persona_ext_")) return true
        val runtimeTarget = !isNativeSource(target.source)
        if (session.sourceKind == "runtime") {
            if (!runtimeTarget || session.sourceInstanceId != target.source) return true
            val launcher = session.launcher?.trim().orEmpty()
            return session.sourceInstanceId == "agy" && launcher.isNotEmpty() && launcher != target.name
        }
        return runtimeTarget
    }

    /** Descriptive picker eligibility for supervising conversations; the hub re-attests before execution. */
    fun launcherSupervisionPolicy(target: AgentLauncher): Boolean {
        if (target.name.isEmpty() || target.name.startsWith("persona_ext_")) return false
        val native = isNativeSource(target.source)
        val agent = canonicalEngine(target.agentType)
        if (native && (agent == "claude" || agent == "codex")) return true
        return target.assistant && target.supervisionPolicy
    }

    /**
     * Builds an explicit logical-conversation switch request from [state] (web `prepareConversationSwitch`).
     * Returns null when segments are disabled, the epoch is invalid (< 1), or [operationId] is blank.
     */
    fun buildSwitchRequest(
        session: Session,
        pick: ModelPick,
        state: ConversationSwitchState,
        operationId: String,
    ): ConversationSwitchRequest? {
        if (!state.enabled || state.epoch < 1L || operationId.isBlank() || session.machineId.isBlank() || pick.launcher.isBlank()) {
            return null
        }
        return ConversationSwitchRequest(
            operationId = operationId,
            expectedEpoch = state.epoch,
            sourceMachineId = session.machineId,
            machineId = session.machineId,
            launcher = pick.launcher,
            model = pick.model?.takeIf(String::isNotBlank),
            effort = pick.effort?.takeIf(String::isNotBlank),
            permissionMode = session.permissionMode?.takeIf(String::isNotBlank),
        )
    }

    // Model configuration prefixes launcher providers; a session names the same launcher without that prefix.
    private fun canonicalLauncher(name: String): String = name.removePrefix("launcher.")

    private fun mainChatAgentMismatch(chat: Chat, info: AssistantLaunchers?): Boolean {
        val s = chat.session ?: return false
        val actualLauncher = s.launcher?.takeIf(String::isNotEmpty) ?: return false
        if (!chat.isMain || info == null || pick(chat) != null) return false
        val configuredLauncher = info.default?.provider?.takeIf(String::isNotEmpty) ?: chat.config?.takeIf(String::isNotEmpty) ?: return false
        if (canonicalLauncher(configuredLauncher) == canonicalLauncher(actualLauncher)) return false
        val configured = info.launchers.firstOrNull { it.name == configuredLauncher }
            ?: info.launchers.firstOrNull { canonicalLauncher(it.name) == canonicalLauncher(configuredLauncher) }
            ?: return false
        val configuredAgent = engineOf(configured)
        val actualAgent = AgentModelPanel.engine(s)
        return canonicalEngine(configuredAgent) != canonicalEngine(actualAgent) || switchNeeded(s, configured, configuredAgent)
    }

    /**
     * A kept pick naming a launcher the running conversation cannot reach without an explicit switch: the hub refuses
     * such a pick (`explicit_switch_required`), so it is not what the next message runs on, and the pill must not name
     * that runtime while another one runs (an Antigravity pick left behind after switching the main chat to Claude Code).
     */
    private fun pickNeedsSwitch(chat: Chat, pick: ModelPick, info: AssistantLaunchers?): Boolean {
        val s = chat.session ?: return false
        val running = s.launcher?.takeIf(String::isNotEmpty) ?: return false
        if (canonicalLauncher(pick.launcher) == canonicalLauncher(running)) return false
        val target = info?.launchers?.firstOrNull { it.name == pick.launcher }
            ?: info?.launchers?.firstOrNull { canonicalLauncher(it.name) == canonicalLauncher(pick.launcher) }
            ?: return false
        return switchNeeded(s, target, engineOf(target))
    }

    /**
     * Whether the conversation now runs on [target], the launcher of a switch this page asked for: until then the pill
     * draws the switch as waiting, so it changes the moment the switch is accepted, not when the next row arrives.
     */
    fun switchSettled(session: Session?, target: String): Boolean {
        val running = session?.launcher?.takeIf(String::isNotEmpty) ?: return false
        return canonicalLauncher(running) == canonicalLauncher(target)
    }

    /** What the pill draws for a requested switch to [target] while it waits ([switchSettled] false). */
    fun pendingPill(chat: Chat, target: ModelPick, info: AssistantLaunchers?, own: ModelList): PillSetup =
        pill(chat, Setup(target.launcher, target.model?.takeIf(String::isNotEmpty), target.effort?.takeIf(String::isNotEmpty), Source.Pick), info, own).setup

    /**
     * The model a chat's default ([def]) names on [launcher], which a pick of that launcher with no model runs too.
     * None where the default is another launcher's or names no model of its own (`model_source == "launcher"`).
     */
    fun followedModel(def: LauncherDefault?, launcher: String): String? =
        if (def != null && def.provider.isNotEmpty() && def.modelSource != "launcher" &&
            canonicalLauncher(def.provider) == canonicalLauncher(launcher)
        ) {
            def.model?.takeUnless { it.isBlank() || it == "默认" } // i18n-ignore: legacy wire value, never displayed
        } else null

    /** The requested model for [s]: [Session.requestedModel] when present (empty -> launcher default, never gateway echo), else [Session.model]. */
    private fun sessionRequestedOrModel(s: Session): String? {
        val requested = s.requestedModel
        return if (requested != null) requested.takeIf(String::isNotEmpty) else s.model
    }

    /** The setup the chat's next message runs on, as the hub decides it (assistant/start.go `sendModel`). */
    fun setup(chat: Chat, info: AssistantLaunchers?): Setup {
        val s = chat.session
        val speed = if (s != null) SessionSpeed.current(s)
            else chat.pageSpeed?.takeIf { chat.startSpeedSupported }?.let(SessionSpeed::speedId)?.takeIf(String::isNotEmpty)
        val isAgyLauncher: (String, String?) -> Boolean = { provider, runtime ->
            runtime.equals("agy", ignoreCase = true) ||
                canonicalLauncher(provider).equals("agy", ignoreCase = true) ||
                info?.launchers?.firstOrNull { canonicalLauncher(it.name) == canonicalLauncher(provider) }?.let(::engineOf) == "agy"
        }
        val sessionEffort = ModelPanel.normalizeEffort(s?.effort)
        pick(chat)?.takeUnless { s != null && pickNeedsSwitch(chat, it, info) }?.let {
            val isAgyPick = s?.agent == "agy" || isAgyLauncher(it.launcher, it.runtime)
            val pickModel = it.model?.takeIf(String::isNotEmpty)
            val pickEffort = ModelPanel.normalizeEffort(it.effort)
            val resolvedVariant = if (isAgyPick) ModelVariantGroups.resolveAgyEffortVariant(pickModel, pickEffort) else null
            val misaligned = resolvedVariant != null && pickModel != null && !resolvedVariant.equals(pickModel.trim(), ignoreCase = true)
            val effectiveModel = if (misaligned) resolvedVariant else pickModel
            val variantParts = if (isAgyPick) ModelVariantGroups.splitAgyEffortVariant(effectiveModel) else null
            val effectiveEffort = when {
                misaligned -> null
                pickEffort != null -> if (variantParts != null && pickEffort.equals(variantParts.effort, ignoreCase = true)) null else pickEffort
                variantParts != null -> null
                else -> sessionEffort
            }
            return Setup(
                it.launcher,
                effectiveModel,
                effectiveEffort,
                Source.Pick,
                speed = speed,
            )
        }
        if (s != null && (pick(chat) != null || mainChatAgentMismatch(chat, info))) {
            val provider = s.launcher.orEmpty()
            val model = sessionRequestedOrModel(s)
            val isAgy = s.agent == "agy" || isAgyLauncher(provider, null)
            val effectiveEffort = if (isAgy && ModelVariantGroups.splitAgyEffortVariant(model) != null) null else sessionEffort
            return Setup(provider, model, effectiveEffort, Source.Own, speed = speed)
        }
        val def = info?.default
        val defEffort = ModelPanel.normalizeEffort(def?.effort)
        if (s == null || chat.followsDefault) {
            val provider = def?.provider?.takeIf(String::isNotEmpty) ?: chat.config?.takeIf(String::isNotEmpty) ?: s?.launcher?.takeIf(String::isNotEmpty) ?: "claude"
            val rawModel = def?.model?.takeIf(String::isNotEmpty)
                ?: s?.takeIf { it.launcher == provider }?.let(::sessionRequestedOrModel)
            val isAgy = isAgyLauncher(provider, null) || (s?.agent == "agy" && s.launcher == provider)
            val resolvedVariant = if (isAgy) ModelVariantGroups.resolveAgyEffortVariant(rawModel, defEffort) else null
            val misaligned = resolvedVariant != null && rawModel != null && !resolvedVariant.equals(rawModel.trim(), ignoreCase = true)
            val model = if (misaligned) resolvedVariant else rawModel
            val variantParts = if (isAgy) ModelVariantGroups.splitAgyEffortVariant(model) else null
            val rawEffort = if (chat.isMain) defEffort ?: sessionEffort else sessionEffort ?: defEffort
            val effort = when {
                misaligned -> null
                variantParts != null -> null
                else -> rawEffort
            }
            return Setup(
                provider,
                model,
                effort,
                Source.Default,
                speed = speed,
            )
        }
        // a launcher the list no longer offers is not what the next message runs on: the hub moves the chat to the assistant's
        val own = s.launcher?.takeIf { l -> l.isNotEmpty() && (info == null || info.launchers.any { it.name == l }) }
        val provider = own ?: chat.config?.takeIf(String::isNotEmpty) ?: "claude"
        val model = if (own != null) sessionRequestedOrModel(s) else null
        val isAgy = s.agent == "agy" || isAgyLauncher(provider, null)
        val effectiveEffort = if (isAgy && ModelVariantGroups.splitAgyEffortVariant(model) != null) null else sessionEffort
        return Setup(
            provider,
            model,
            effectiveEffort,
            Source.Own,
            speed = speed,
        )
    }

    private fun engineOf(l: AgentLauncher) = canonicalEngine(AgentModelPanel.launcherEngine(l.name, l.agentType))

    private fun panelModel(
        m: AgentModel,
        engine: String,
        starting: Boolean = false,
        list: LauncherModels? = null,
        fixed: String? = null,
        followed: String? = null,
    ): PanelModel {
        val defaultEntry = m.id == AgentModelPanel.LAUNCHER_DEFAULT_MODEL_ID && !m.custom
        val runs = if (defaultEntry) {
            AgentModelPanel.defaultRunsName(list, fixed = fixed, followed = followed).takeIf(String::isNotEmpty)
        } else null
        return PanelModel(
            id = m.id,
            name = m.label,
            description = m.description?.takeIf(String::isNotBlank),
            resolved = m.resolved?.takeIf(String::isNotBlank),
            aliases = m.aliases,
            efforts = if (engine == "agy" && ModelVariantGroups.effortVariantBase(m.id, m.defaultEffort) != null) {
                emptyList()
            } else {
                m.selectableEfforts.ifEmpty { if (m.custom && engine == "claude") AgentModelPanel.CLAUDE_EFFORTS else emptyList() }
            },
            defaultEffort = m.defaultEffort?.takeIf(String::isNotBlank),
            speeds = if (starting && engine == "codex") SessionSpeed.startOptions(m.serviceTiers) else emptyList(),
            custom = m.custom,
            providerDefault = m.isDefault || defaultEntry,
            contextSize = ModelNames.contextSize(m.id).ifEmpty { ModelNames.withoutContextQualifier(m.name).second },
            runs = runs,
            runsFromSettings = defaultEntry && !followed.isNullOrBlank(),
        )
    }

    /**
     * The panel's providers and state for a chat running [setup]: [info] the computer's launchers for the main chat (null
     * before they are read), [listFor] each launcher's list as read; [typed] the hub takes typed ids; [engine] the engine
     * the chat runs, [running] it already runs on it (another engine's providers are off unless [switching] is true;
     * not on the new-chat page); [supervision] restricts choices to launchers with supervision support; [session] carries
     * live speed options for a running assistant chat; [starting] exposes Codex catalog start speeds on the new-chat page.
     */
    fun panel(
        setup: Setup,
        info: AssistantLaunchers?,
        listFor: (String) -> ModelList,
        typed: Boolean,
        engine: String = "claude",
        running: Boolean = false,
        switching: Boolean = false,
        supervision: Boolean = false,
        session: Session? = null,
        starting: Boolean = false,
    ): PanelData {
        val runs = canonicalEngine(engine)
        val launchers = info?.launchers.orEmpty()
        val liveSpeeds = if (SessionSpeed.canSwitchAssistant(session)) SessionSpeed.options(session) else emptyList()
        val providers = launchers.map { l ->
            val kind = engineOf(l)
            val e = listFor(l.name)
            val configuredModel = launcherExplicitModel(l)
            var models: List<PanelModel>? = null
            if (e.read) {
                val followed = followedModel(info?.default, l.name)
                var list = e.list?.models.orEmpty().map {
                    panelModel(it, kind, starting, list = e.list, fixed = configuredModel, followed = followed)
                }
                // a launcher that fixes its own --model takes no model with a pick: what it runs by default, only
                if (e.list?.locked != null) list = list.filter { it.id == AgentModelPanel.defaultModel(e.list.models)?.id }
                // no list to read (a direct API the computer can't ask, an older hub): the model it is set up with
                if (list.isEmpty() && configuredModel != null)
                    list = listOf(PanelModel(configuredModel, AgentModelPanel.modelLabel(configuredModel), efforts = if (kind == "claude") AgentModelPanel.CLAUDE_EFFORTS else emptyList()))
                models = list
            }
            // the provider it runs on stays as it is, whatever its kind: it is what the panel says the chat runs
            val unavailable = when {
                running && !switching && kind != runs && l.name != setup.provider -> PanelReason.OtherEngine(runs, kind)
                supervision && !launcherSupervisionPolicy(l) -> PanelReason.SupervisionUnavailable
                else -> null
            }
            PanelProvider(l.name, l.title, kind, models, loading = !e.read && (e.loading || e.error == null),
                error = e.error?.takeIf { !e.read && !e.loading },
                unavailable = unavailable, typable = unavailable == null && typed && AgentModelPanel.typedModelOffered(kind, e.list),
                direct = AgentModelPanel.isDirectApiEngine(kind))
        }.toMutableList()
        for (u in info?.unavailable.orEmpty()) {
            if (providers.any { it.id == u.name }) continue
            val direct = u.kind.equals(AgentModelPanel.DIRECT_API_ENGINE, ignoreCase = true)
            providers += PanelProvider(
                id = u.name,
                name = u.title,
                engine = AgentModelPanel.unavailableEngine(u.name, u.kind, u.agent),
                models = null,
                unavailable = PanelReason.Hub(u.reason),
                direct = direct,
            )
        }
        // If neither hub list mentions the current provider, keep the legacy Claude fallback or show the missing pick.
        if (info != null && providers.none { it.id == setup.provider }) {
            val claude = setup.provider == "claude"
            val e = listFor(setup.provider)
            val models = when {
                e.read -> e.list?.models.orEmpty().map { panelModel(it, runs, starting) }
                claude -> null
                else -> listOfNotNull(setup.model?.let { PanelModel(it, AgentModelPanel.modelLabel(it)) })
            }
            providers.add(0, PanelProvider(setup.provider, setup.provider, runs, models,
                loading = claude && !e.read && (e.loading || e.error == null),
                error = e.error?.takeIf { claude && !e.read && !e.loading }, unavailable = if (claude) null else PanelReason.ProviderGone,
                direct = AgentModelPanel.isDirectApiEngine(runs)))
        }
        val ownIndex = providers.indexOfFirst { it.id == setup.provider }
        val own = providers.getOrNull(ownIndex)
        val row = if (own?.models != null) AgentModelPanel.currentModelRow(listFor(setup.provider).list?.models.orEmpty(), setup.model) else null
        val model = row?.id ?: setup.model ?: launchers.firstOrNull { it.name == setup.provider }?.let(::launcherExplicitModel)
        if (liveSpeeds.isNotEmpty() && model != null && own != null && own.models != null) {
            val updatedModels = own.models.map { m ->
                if (ModelPanel.isCurrentModel(m.id, m.resolved, model, m.aliases)) m.copy(speeds = liveSpeeds) else m
            }
            providers[ownIndex] = own.copy(models = updatedModels)
        }
        val currentOwn = providers.getOrNull(ownIndex)
        val startSpeeds = if (starting && model != null) {
            currentOwn?.models?.firstOrNull { ModelPanel.isCurrentModel(it.id, it.resolved, model, it.aliases) }?.speeds.orEmpty()
        } else emptyList()
        val speed = when {
            starting -> startSpeeds.takeIf { it.isNotEmpty() }?.let { opts ->
                setup.speed?.takeIf { s -> opts.any { it.id == s } } ?: SessionSpeed.STANDARD
            }
            else -> setup.speed
        }
        val currentEffort = ModelVariantGroups.effortOfModel(row, setup.model) ?: setup.effort
        val state = PanelState(
            current = model?.takeIf(String::isNotEmpty)?.let { PanelConfig(setup.provider, it, currentEffort, speed = speed).clean() },
            recommended = if (currentOwn != null && currentOwn.unavailable == null) listOf(setup.provider) else emptyList(),
            starting = starting,
        )
        return PanelData(providers, state)
    }

    /**
     * What a pick of [config] keeps for the chat: the launcher, the model unless it is the launcher's default entry, the
     * effort when the setup has one. null: nothing to keep (an id the hub would refuse, or the setup the chat runs now).
     */
    fun pickOf(config: PanelConfig, list: LauncherModels?, current: PanelConfig?): ModelPick? {
        val models = list?.models.orEmpty()
        val normalizedEffort = ModelPanel.normalizeEffort(config.effort)
        val isAgy = list?.agent.equals("agy", ignoreCase = true) || canonicalLauncher(config.provider).equals("agy", ignoreCase = true)
        val resolvedVariant = if (isAgy && normalizedEffort != null) {
            ModelVariantGroups.resolveAgyEffortVariant(config.model, normalizedEffort)
        } else null
        val targetModel = if (resolvedVariant != null && (models.isEmpty() || models.any { it.id.equals(resolvedVariant, ignoreCase = true) })) {
            resolvedVariant
        } else {
            config.model
        }
        val row = models.firstOrNull { it.id.equals(targetModel, ignoreCase = true) }
        val targetEffort = when {
            resolvedVariant != null && targetModel == resolvedVariant -> null
            row != null && normalizedEffort != null &&
                ModelVariantGroups.effortVariantBase(row.id, row.defaultEffort) != null &&
                normalizedEffort.equals(row.defaultEffort, ignoreCase = true) -> null
            else -> normalizedEffort
        }
        if (row == null && ModelPanel.typedModelId(targetModel) == null) return null
        val canonicalModel = row?.id ?: targetModel
        if (current != null && current.provider == config.provider &&
            current.model == canonicalModel &&
            ModelPanel.normalizeEffort(current.effort).orEmpty() == targetEffort.orEmpty()
        ) return null
        return ModelPick(
            config.provider,
            canonicalModel.takeUnless { row?.isDefault == true },
            targetEffort?.takeIf(String::isNotEmpty),
        )
    }

    /**
     * What the pill draws (#26575 / #26534): the launcher as people read it, the requested model as its list names it
     * (never a gateway echo in `Session.model` when `requested_model` is present; none set -> the default entry's
     * resolved model name), the effort (ignoring `"auto"`), and speed.
     */
    fun pill(chat: Chat, setup: Setup, info: AssistantLaunchers?, own: ModelList): PillView {
        val launcher = info?.launchers?.firstOrNull { it.name == setup.provider }
        val unavailable = if (launcher == null) info?.unavailable?.firstOrNull { it.name == setup.provider } else null
        val activeModel = setup.model ?: (if (setup.source == Source.Pick) followedModel(info?.default, setup.provider) else null)
        val id = activeModel ?: launcher?.let(::launcherExplicitModel)
        val models = own.list?.models.orEmpty()
        val row = AgentModelPanel.currentModelRow(models, activeModel)
            ?: if (id != activeModel) AgentModelPanel.currentModelRow(models, id) else null
        val engine = launcher?.let(::engineOf)
            ?: unavailable?.let { AgentModelPanel.unavailableEngine(it.name, it.kind, it.agent) }
            ?: own.list?.agent?.takeIf(String::isNotEmpty)?.let(::canonicalEngine)
            ?: chat.session?.let(AgentModelPanel::engine) ?: "claude"
        val runs = if (activeModel == null && row?.id == AgentModelPanel.LAUNCHER_DEFAULT_MODEL_ID) {
            AgentModelPanel.defaultRunsName(own.list, fixed = id).takeIf(String::isNotEmpty)
        } else null
        val (rawModel, variantEffort) = when {
            runs != null -> runs to null
            row != null -> ModelVariantGroups.pillModel(row, activeModel, id)
            id != null && id.isNotEmpty() -> {
                val agyParts = if (engine == "agy") ModelVariantGroups.splitAgyEffortVariant(id) else null
                if (agyParts != null) {
                    AgentModelPanel.modelLabel(agyParts.base + agyParts.window) to agyParts.effort
                } else {
                    AgentModelPanel.modelLabel(id) to null
                }
            }
            activeModel == null && chat.session?.requestedModel == "" && !chat.session.model.isNullOrEmpty() -> {
                AgentModelPanel.modelLabel(chat.session.model!!) to null
            }
            else -> null to null
        }
        val explicitEffort = ModelPanel.normalizeEffort(setup.effort)
            ?.takeUnless { ModelVariantGroups.effortOfModel(row, activeModel) != null }
        val effort = explicitEffort ?: variantEffort
        val model = ModelVariantGroups.pillDisplayName(rawModel, effort, engine)
        val speed = when {
            chat.session != null -> SessionSpeed.badge(chat.session)
            chat.startSpeedSupported -> startServiceTier(row, setup.speed)?.let(SessionSpeed::speedId)
            else -> null
        }
        return PillView(
            PillSetup(engine, launcher?.title ?: unavailable?.title ?: setup.provider, model, effort, speed = speed),
            loading = !own.read && own.loading && model == null,
            failed = !own.read && own.error != null && model == null,
        )
    }
}
