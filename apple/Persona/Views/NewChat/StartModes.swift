import Foundation

/// What New Agent offers for a start's permission mode and thinking effort, by the launcher that will run (#8144, #8261).
/// Claude Code's launchers take its five modes, and the efforts its model lists. A provider of another agent that Paseo
/// runs (Grok, OpenCode, Paseo's Codex…) takes none of Claude Code's modes: the bridge refuses Plan Only for it
/// (`readonly_unsupported`) and drops Ask First, Auto-Edit and Auto. Its launcher lists the modes a start on it takes
/// (`Launcher.permissionModes`): its own approval (Use Launcher's, sent as no mode) and, where it has one, Allow
/// Everything (Paseo's Auto Accept or full access, docs/integrations/paseo.md "Capabilities"); and it takes only the
/// efforts its model lists. Both are picked on the sheet and never remembered, the same rule as the web and Android
/// (docs/design/DESIGN_SYSTEM.md "Permission modes a provider lists (#8261)"). A computer older than that list says
/// nothing: there a Paseo provider that is neither Claude Code nor Codex is told by its agent instead (#8144). A native
/// omp start takes neither (`Launcher.startsOmp`): omp's own config decides, and the node refuses a start that sets
/// them. A registered omp runtime keeps its own listed modes and efforts (#12173).
nonisolated enum StartModes {
    /// The permission modes a start on it takes when they are not Claude Code's (the node's `permission_modes`, #8261);
    /// nil for Claude Code's launchers, for the others, which take none, and from an older computer.
    static func listed(_ launcher: Launcher?) -> [String]? {
        // A native omp start always uses the launcher's own approval. It does not advertise Claude's controls.
        if launcher?.startsOmp == true { return [SessionModes.ModeID.launcherDefault] }
        guard let modes = launcher?.permissionModes, !modes.isEmpty else { return nil }
        return modes
    }

    /// A known terminal Traex, discovered in the shell or explicitly typed without another runtime source. It takes no
    /// Claude Code start choices; Paseo, desktop and unknown runtime sources keep their own paths (#1842).
    static func terminalTraex(_ launcher: Launcher?) -> Bool {
        guard let launcher, launcher.isTraex else { return false }
        return launcher.source == "zshrc" || launcher.source?.isEmpty != false
    }

    /// Whether a launcher refuses Persona start permission modes: descriptor-declared `refusesStartPermissionModes`
    /// first (when not overridden by runtime-listed modes such as Paseo), else legacy `terminalTraex` / `startsOmp`.
    static func refusesStartModes(_ launcher: Launcher?) -> Bool {
        if launcher?.startsOmp == true { return true }
        if listed(launcher) != nil { return false }
        if launcher?.driver?.refusesStartPermissionModes == true { return true }
        return terminalTraex(launcher)
    }

    /// It takes its own modes, not Claude Code's: it lists them (`listed`), or, from a computer older than that list, it
    /// is a launcher of the Paseo engine (`source` "paseo") whose agent is neither Claude Code nor Codex, which the node
    /// reports with an agent of its own ("paseo", #8144).
    static func limited(_ launcher: Launcher?) -> Bool {
        if listed(launcher) != nil { return true }
        guard let launcher, launcher.source == MachineEngine.paseo.rawValue else { return false }
        let agent = launcher.agent ?? ""
        return !agent.isEmpty && !launcher.isClaude && !launcher.isCodex
    }

    /// The permission modes offered besides the launcher's own (Use Launcher's): runtime-listed modes first; else the
    /// driver descriptor's declared vocabulary (empty when `refusesStartPermissionModes`); else Claude Code's five or
    /// Allow Everything for a limited launcher from an older computer. Empty: no choice to make.
    static func modes(for launcher: Launcher?) -> [SessionModes.Option] {
        if launcher?.startsOmp == true { return [] }
        if let listed = listed(launcher) {
            return listed.filter { $0 != SessionModes.ModeID.launcherDefault }.map { SessionModes.listedOption($0) }
        }
        if refusesStartModes(launcher) { return [] }
        if let driver = launcher?.driver, let known = driver.knownPermissionModes, !known.isEmpty {
            return SessionModes.permissionOptions(for: driver)
        }
        guard limited(launcher) else { return SessionModes.permissionModes }
        return SessionModes.permissionModes.filter { $0.id == SessionModes.ModeID.bypass }
    }

    /// The mode a start sends: the pick when the launcher runs it; nil for the launcher's own, or a mode it can't run.
    static func sent(_ mode: String, for launcher: Launcher?) -> String? {
        guard !mode.isEmpty, modes(for: launcher).contains(where: { $0.id == mode }) else { return nil }
        return mode
    }

    /// What a picked mode does, as the launcher runs it (the section's footer); nil for the launcher's own.
    static func detail(_ mode: String, for launcher: Launcher?) -> String? {
        modes(for: launcher).first { $0.id == mode }?.detail
    }

    /// The efforts offered: when the server supplies `effort_options` or `effort_rule`, those options are rendered
    /// directly without per-agent derivation; otherwise prefers the driver descriptor's known effort vocabulary, falling
    /// back to the legacy launcher rule (all start levels when unknown, or none for a limited launcher). None for native
    /// omp or launchers that refuse start modes.
    static func efforts(
        known: [String]?,
        for launcher: Launcher?,
        rule: String? = nil,
        serverSupplied: Bool = false
    ) -> [SessionModes.Option] {
        if refusesStartModes(launcher) { return [] }
        if rule == "none" { return [] }
        guard let known else {
            if rule == "listed" { return [] }
            if rule == "any" { return SessionModes.startEffortLevels }
            if limited(launcher) { return [] }
            if let driverEfforts = SessionModes.effortOptions(for: launcher?.driver, includeAuto: false) {
                return driverEfforts
            }
            return SessionModes.startEffortLevels
        }
        if serverSupplied || rule != nil {
            return known.map { SessionModes.startEffortOption($0) }
        }
        if let driverEfforts = launcher?.driver?.knownEffortLevels, !driverEfforts.isEmpty {
            return driverEfforts
                .filter { known.contains($0.rawValue) }
                .map { SessionModes.startEffortOption($0.rawValue) }
        }
        return SessionModes.startEffortLevels.filter { known.contains($0.id) }
    }
}
