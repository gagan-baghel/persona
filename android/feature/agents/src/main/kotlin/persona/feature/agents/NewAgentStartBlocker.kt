package persona.feature.agents

import persona.core.contracts.Machine

/**
 * Unified start-blocker resolution for Android New Agent (#21341, mirroring Web's `firstStartBlocker` from #21299 / #21310).
 * Every condition that disables Start flows through here so `NewAgentFooter`, `startable`, and `NewAgentViewModel.submit()`
 * always agree and never silently disable Start without an explanation.
 */
internal enum class NewAgentStartBlockerCode {
    HubOffline,
    Initializing,
    LoadingOptions,
    LoadingHostLaunchers,
    PresetNeedsModels,
    NoOnlineMachine,
    MachineMissing,
    MachineOffline,
    DirectoryMissing,
    DirectoryInvalid,
    NoLaunchers,
    LauncherMissing,
    OrchestratorInvalid,
    AttachmentsUnsupported,
    AttachmentsUploading,
    AttachmentsFailed,
    PromptRequired,
}

internal enum class NewAgentStartBlockerTone {
    Busy,
    Info,
    Error,
}

/** Form section responsible for an actionable start blocker, used to reveal or scroll to the field. */
internal enum class NewAgentBlockerTarget {
    Machine,
    Directory,
    Launcher,
    Model,
    Orchestrator,
    Attachments,
    Prompt,
}

internal fun NewAgentBlockerTarget.itemKey(state: NewAgentState): String = when (this) {
    NewAgentBlockerTarget.Machine -> if (state.space != null) "space" else "machines"
    NewAgentBlockerTarget.Directory -> if (state.space != null) "space" else "directory"
    NewAgentBlockerTarget.Launcher -> "launcher-search"
    NewAgentBlockerTarget.Model -> "model"
    NewAgentBlockerTarget.Orchestrator -> "orchestrator"
    NewAgentBlockerTarget.Attachments -> "attachments"
    NewAgentBlockerTarget.Prompt -> "prompt"
}

internal data class NewAgentStartBlocker(
    val code: NewAgentStartBlockerCode,
    val message: AgentText,
    val tone: NewAgentStartBlockerTone,
    val target: NewAgentBlockerTarget? = null,
    /** True while an async request is settling (shows a spinner and avoids auto-scrolling). */
    val transient: Boolean = false,
    /** True when the responsible configuration/validation field should auto-scroll into view if off-screen. */
    val autoLocate: Boolean = false,
    /** Existing test tag preserved for compatibility with older UI tests. */
    val legacyTag: String? = null,
)

/**
 * Whether [path] is syntactically usable for starting an Agent: an absolute POSIX path (`/...`), a home-relative
 * tilde path (`~` or `~/...`), an absolute Windows drive path (`C:\...` or `C:/...`), or a UNC path (`\\host\share`
 * or `//host/share`), without control characters or Windows device namespaces.
 */
internal fun isValidStartDirectory(path: String): Boolean {
    val trimmed = path.trim()
    if (trimmed.isEmpty() || trimmed.any { it.isISOControl() }) return false
    val slashed = trimmed.replace('\\', '/')
    if (slashed == "//?" || slashed == "//." || slashed == "/??" ||
        slashed.startsWith("//?/") || slashed.startsWith("//./") || slashed.startsWith("/??/")
    ) return false
    if (trimmed == "~" || trimmed.startsWith("~/")) return true
    if (trimmed.length >= 2 && (trimmed[0] in 'a'..'z' || trimmed[0] in 'A'..'Z') && trimmed[1] == ':') {
        return trimmed.length >= 3 && (trimmed[2] == '/' || trimmed[2] == '\\')
    }
    if (trimmed.startsWith("\\\\") || trimmed.startsWith("//")) {
        val parts = trimmed.drop(2).replace('\\', '/').split('/')
        if (parts.size < 2) return false
        val host = parts[0]
        val share = parts[1]
        if (host.isEmpty() || share.isEmpty() || host == "." || host == ".." || host == "?" || share == "." || share == "..") {
            return false
        }
        return true
    }
    return trimmed.startsWith("/")
}

/**
 * Resolves the first form/machine condition preventing a fresh start, in user-facing priority order.
 * Returns null if and only if [startable] is true.
 */
internal fun firstStartBlocker(state: NewAgentState, machines: List<Machine>): NewAgentStartBlocker? {
    if (state.presetNeedsModels) {
        return NewAgentStartBlocker(
            code = NewAgentStartBlockerCode.PresetNeedsModels,
            message = AgentText(R.string.agents_new_preset_loading),
            tone = NewAgentStartBlockerTone.Busy,
            target = NewAgentBlockerTarget.Model,
            transient = true,
            legacyTag = "newAgent.presetLoading",
        )
    }
    val space = state.space
    if (space != null) {
        if (space.machineId != state.machineId || machines.none { it.id == space.machineId && it.online }) {
            return NewAgentStartBlocker(
                code = NewAgentStartBlockerCode.MachineOffline,
                message = AgentText(R.string.agents_new_blocked_machine_offline),
                tone = NewAgentStartBlockerTone.Info,
                target = NewAgentBlockerTarget.Machine,
                autoLocate = true,
            )
        }
    } else if (state.machineId.isBlank()) {
        val noneOnline = machines.none { it.online }
        return NewAgentStartBlocker(
            code = if (noneOnline) NewAgentStartBlockerCode.NoOnlineMachine else NewAgentStartBlockerCode.MachineMissing,
            message = AgentText(if (noneOnline) R.string.agents_new_blocked_no_online_machine else R.string.agents_new_blocked_machine_missing),
            tone = NewAgentStartBlockerTone.Info,
            target = NewAgentBlockerTarget.Machine,
            autoLocate = true,
        )
    } else if (machines.none { it.id == state.machineId && it.online }) {
        return NewAgentStartBlocker(
            code = NewAgentStartBlockerCode.MachineOffline,
            message = AgentText(R.string.agents_new_blocked_machine_offline),
            tone = NewAgentStartBlockerTone.Info,
            target = NewAgentBlockerTarget.Machine,
            autoLocate = true,
        )
    }
    if (state.selection.cwd.isBlank()) {
        return NewAgentStartBlocker(
            code = NewAgentStartBlockerCode.DirectoryMissing,
            message = AgentText(R.string.agents_new_blocked_directory_missing),
            tone = NewAgentStartBlockerTone.Info,
            target = NewAgentBlockerTarget.Directory,
            autoLocate = true,
        )
    }
    if (!isValidStartDirectory(state.selection.cwd)) {
        return NewAgentStartBlocker(
            code = NewAgentStartBlockerCode.DirectoryInvalid,
            message = AgentText(R.string.agents_new_blocked_directory_invalid),
            tone = NewAgentStartBlockerTone.Error,
            target = NewAgentBlockerTarget.Directory,
            autoLocate = true,
        )
    }
    if (state.selection.launcher.isBlank() && !state.following) {
        val empty = state.launchers.isEmpty()
        return NewAgentStartBlocker(
            code = if (empty) NewAgentStartBlockerCode.NoLaunchers else NewAgentStartBlockerCode.LauncherMissing,
            message = AgentText(if (empty) R.string.agents_new_blocked_no_launchers else R.string.agents_new_blocked_launcher_missing),
            tone = if (empty) NewAgentStartBlockerTone.Error else NewAgentStartBlockerTone.Info,
            target = NewAgentBlockerTarget.Launcher,
            autoLocate = true,
        )
    }
    if (state.orchestratorProblem) {
        return NewAgentStartBlocker(
            code = NewAgentStartBlockerCode.OrchestratorInvalid,
            message = AgentText(R.string.agents_new_blocked_orchestrator),
            tone = NewAgentStartBlockerTone.Error,
            target = NewAgentBlockerTarget.Orchestrator,
            autoLocate = true,
        )
    }
    if (state.attachmentsHold != null) {
        return when {
            !state.takesAttachments -> NewAgentStartBlocker(
                code = NewAgentStartBlockerCode.AttachmentsUnsupported,
                message = AgentText(R.string.agents_attach_launcher_hold, state.agentType.agentLabel()),
                tone = NewAgentStartBlockerTone.Error,
                target = NewAgentBlockerTarget.Attachments,
                legacyTag = "newAgent.attachHold",
            )
            state.attachments.any { it.path == null && it.error == null } -> NewAgentStartBlocker(
                code = NewAgentStartBlockerCode.AttachmentsUploading,
                message = AgentText(R.string.agents_attach_uploading_hold),
                tone = NewAgentStartBlockerTone.Busy,
                target = NewAgentBlockerTarget.Attachments,
                transient = true,
                legacyTag = "newAgent.attachHold",
            )
            else -> NewAgentStartBlocker(
                code = NewAgentStartBlockerCode.AttachmentsFailed,
                message = AgentText(R.string.agents_new_blocked_attachment_failed),
                tone = NewAgentStartBlockerTone.Error,
                target = NewAgentBlockerTarget.Attachments,
                autoLocate = true,
                legacyTag = "newAgent.attachHold",
            )
        }
    }
    if (state.promptRequired && state.prompt.isBlank() && usableForward(state.context) == null) {
        return NewAgentStartBlocker(
            code = NewAgentStartBlockerCode.PromptRequired,
            message = AgentText(R.string.agents_new_blocked_prompt_required),
            tone = NewAgentStartBlockerTone.Info,
            target = NewAgentBlockerTarget.Prompt,
        )
    }
    return null
}

/**
 * Resolves the first condition disabling the Start / Check button in [NewAgentFooter] (outside [NewAgentState.browsing]
 * and [NewAgentState.starting], where the button itself shows its spinner).
 * Returns null if and only if Start / Check is enabled when `!state.browsing && !state.starting`.
 */
internal fun firstFooterStartBlocker(
    state: NewAgentState,
    machines: List<Machine>,
    online: Boolean,
): NewAgentStartBlocker? {
    if (!online) {
        return NewAgentStartBlocker(
            code = NewAgentStartBlockerCode.HubOffline,
            message = AgentText(R.string.agents_new_offline_footer),
            tone = NewAgentStartBlockerTone.Info,
        )
    }
    if (!state.initialized) {
        return NewAgentStartBlocker(
            code = NewAgentStartBlockerCode.Initializing,
            message = AgentText(R.string.agents_new_blocked_loading),
            tone = NewAgentStartBlockerTone.Busy,
            transient = true,
        )
    }
    if (state.loading) {
        return NewAgentStartBlocker(
            code = NewAgentStartBlockerCode.LoadingOptions,
            message = AgentText(R.string.agents_new_blocked_loading),
            tone = NewAgentStartBlockerTone.Busy,
            transient = true,
        )
    }
    if (state.hostLoading) {
        return NewAgentStartBlocker(
            code = NewAgentStartBlockerCode.LoadingHostLaunchers,
            message = AgentText(R.string.agents_new_blocked_loading_launchers),
            tone = NewAgentStartBlockerTone.Busy,
            transient = true,
        )
    }
    if (state.presetNeedsModels) {
        return NewAgentStartBlocker(
            code = NewAgentStartBlockerCode.PresetNeedsModels,
            message = AgentText(R.string.agents_new_preset_loading),
            tone = NewAgentStartBlockerTone.Busy,
            target = NewAgentBlockerTarget.Model,
            transient = true,
            legacyTag = "newAgent.presetLoading",
        )
    }
    if (state.pending != null) return null
    return firstStartBlocker(state, machines)
}
