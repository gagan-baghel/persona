import Foundation
import PersonaWire

/// One launcher's model list as a form's model and effort pickers have it (#26266): being read, read (`catalog` nil: the
/// hub has no list for it), or failed.
nonisolated struct ExtensionModelCatalogEntry: Equatable, Sendable {
    var catalog: LauncherModels?
    var loading = false
    var error: String?
}

/// The launcher, and the computer when the form names one, whose model list a model or effort field reads (#26266).
nonisolated struct ExtensionModelCatalogRef: Hashable, Sendable {
    var launcher: String
    var machine: String

    init(launcher: String, machine: String = "") {
        self.launcher = launcher.trimmingCharacters(in: .whitespacesAndNewlines)
        self.machine = machine.trimmingCharacters(in: .whitespacesAndNewlines)
    }
}

/// The rules of an extension form's linked model (`format: model`) and thinking effort (`format: effort`) fields (#26266),
/// as the web's `lib/extension-model-fields.ts` has them, so every client offers, keeps and clears the same values.
/// A model field lists the models of the launcher its `launcher_field` sibling picks (on the computer its optional
/// `machine_field` sibling picks); an effort field lists the levels of the model its `model_field` sibling picks.
/// A value that no longer fits stays until the user changes the field it follows, with a warning.
nonisolated enum ExtensionModelFields {
    /// How the launcher's channel treats a model it does not list: refuse it, or pass it on.
    enum Policy: Equatable, Sendable { case fixed, passthrough }

    /// Why a model field's value may not run as saved.
    enum ModelWarning: Equatable, Sendable {
        /// A model is saved but no launcher is picked.
        case noLauncher
        /// The picked launcher is none of the hub's.
        case launcherMissing(launcher: String)
        /// The launcher passes its own model, so a picked one does not reach the agent.
        case locked(launcher: String)
        /// The channel is fixed and does not list the saved model.
        case notOffered(model: String, launcher: String)
        /// The launcher's list could not be read; the saved value stays.
        case loadFailed(launcher: String)

        var text: String {
            switch self {
            case .noLauncher:
                String(localized: "A model is set without a launcher. Choose a launcher so this model can be verified.")
            case .launcherMissing(let launcher):
                String(localized: "Launcher “\(launcher)” was not found. Pick an available launcher.")
            case .locked(let launcher):
                String(localized: "“\(launcher)” fixes its own model, so this model override will not take effect.")
            case .notOffered(let model, let launcher):
                String(localized: "Model “\(model)” is not offered by “\(launcher)”. Choose an available model or clear it to use the launcher default.")
            case .loadFailed(let launcher):
                String(localized: "Could not load models for “\(launcher)”. The saved value is kept.")
            }
        }
    }

    /// Why an effort field's value may not run as saved.
    enum EffortWarning: Equatable, Sendable {
        /// The model takes no thinking effort at all.
        case modelTakesNone
        /// The model does not take this level.
        case notSupported(effort: String)

        var text: String {
            switch self {
            case .modelTakesNone:
                String(localized: "This model doesn't take a thinking effort setting.")
            case .notSupported(let effort):
                String(localized: "Thinking effort “\(ExtensionModelFields.effortTitle(effort))” isn't supported by this model.")
            }
        }
    }

    /// A level's name as the session pickers say it ("Extra High"); a level this app doesn't know keeps its id.
    static func effortTitle(_ id: String) -> String {
        SessionModes.effort(id)?.title ?? id
    }

    struct ModelState: Equatable, Sendable {
        var policy: Policy
        /// The listed models to offer, in the list's order: no typed ones, no `default` placeholder.
        var choices: [AgentModel]
        /// The listed model the value names (by id, alias or resolved model).
        var matched: AgentModel?
        var warning: ModelWarning?
    }

    struct EffortState: Equatable, Sendable {
        /// The levels to offer, weakest first.
        var supported: [String]
        /// The level the model runs at when none is picked, when the list says.
        var defaultEffort: String?
        var warning: EffortWarning?
        /// The model is a listed one, so `supported` is what it takes.
        var knownModel: Bool
    }

    /// The common thinking efforts (node/modes.go), and Codex's (node/codex_effort.go), weakest first.
    static let standardEfforts = ["low", "medium", "high", "xhigh", "max"]
    static let codexEfforts = ["minimal", "low", "medium", "high", "xhigh", "max", "ultra"]

    /// Agents that start with a thinking effort: Claude Code and Antigravity take any level, Codex and traex their
    /// model's (the web's `takesEffort` without a launcher's listed modes).
    static func takesEffort(agent: String) -> Bool {
        ["claude", "agy", "codex", "traex"].contains(agent)
    }

    static func policy(_ catalog: LauncherModels?) -> Policy {
        catalog?.isFixedModelPolicy == true ? .fixed : .passthrough
    }

    // MARK: Siblings

    /// A sibling field's text in the same object or list row; when the row holds no text there (absent, null or not
    /// a string), that field's default text; "" otherwise.
    static func sibling(_ name: String?, in scope: [String: JSONValue], fields: [ExtensionField]) -> String {
        guard let name, !name.isEmpty else { return "" }
        if case .string(let value)? = scope[name] { return value.trimmingCharacters(in: .whitespacesAndNewlines) }
        if case .string(let value)? = fields.first(where: { $0.name == name })?.default {
            return value.trimmingCharacters(in: .whitespacesAndNewlines)
        }
        return ""
    }

    /// The list a model field reads: its launcher sibling's and, when it has one, its machine sibling's value.
    static func catalogRef(model field: ExtensionField, in scope: [String: JSONValue], fields: [ExtensionField]) -> ExtensionModelCatalogRef? {
        let launcher = sibling(field.launcherField, in: scope, fields: fields)
        guard !launcher.isEmpty else { return nil }
        return ExtensionModelCatalogRef(launcher: launcher, machine: sibling(field.machineField, in: scope, fields: fields))
    }

    /// The list an effort field reads: through its model sibling, that sibling's launcher and machine.
    static func catalogRef(effort field: ExtensionField, in scope: [String: JSONValue], fields: [ExtensionField]) -> ExtensionModelCatalogRef? {
        guard let model = fields.first(where: { $0.name == field.modelField }) else { return nil }
        return catalogRef(model: model, in: scope, fields: fields)
    }

    // MARK: Models

    /// A model's name as the web's `modelName` says it: the list's own name when it is not just the id (without a
    /// context-window qualifier), else the id as people read it ("synth-alpha" → "Synth Alpha").
    static func name(_ model: AgentModel) -> String {
        let name = model.name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? model.id : model.name
        if name.lowercased() != model.id.lowercased() { return ModelNames.withoutContextQualifier(name).name }
        let display = ModelNames.displayName(model.id)
        return display.isEmpty ? model.id : display
    }

    /// A model's name beside its id ("Opus 5.5 (opus)"), or the id alone when they are the same.
    static func label(_ model: AgentModel) -> String {
        let display = name(model).trimmingCharacters(in: .whitespacesAndNewlines)
        guard !display.isEmpty, display.lowercased() != model.id.lowercased() else { return model.id }
        return "\(display) (\(model.id))"
    }

    /// The models to offer: the list's own (no typed ones, no `default` placeholder), each id once, trimmed.
    static func choices(_ catalog: LauncherModels?) -> [AgentModel] {
        var seen: Set<String> = []
        var out: [AgentModel] = []
        for m in catalog?.models ?? [] {
            let id = m.id.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !m.custom, !id.isEmpty, id.lowercased() != "default", seen.insert(id).inserted else { continue }
            var choice = m
            choice.id = id
            out.append(choice)
        }
        return out
    }

    /// The listed model `id` names: by id, then by a folded alias, then by the model an alias stands for.
    static func findModel(_ catalog: LauncherModels?, _ id: String) -> AgentModel? {
        let id = id.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !id.isEmpty else { return nil }
        let official = (catalog?.models ?? []).filter { !$0.custom }
        return official.first { $0.id == id } ?? official.first { ($0.aliases ?? []).contains(id) }
            ?? official.first { $0.resolved == id }
    }

    /// The model the launcher runs when the field is empty: its default row, through the `default` placeholder to the
    /// model it stands for when the list has that one.
    static func defaultModel(_ catalog: LauncherModels?) -> AgentModel? {
        let official = (catalog?.models ?? []).filter { !$0.custom }
        guard let def = official.first(where: \.isDefault) ?? official.first(where: { $0.id.lowercased() == "default" }) else { return nil }
        if def.id.lowercased() == "default", let resolved = def.resolved {
            return findModel(catalog, resolved) ?? def
        }
        return def
    }

    /// What a model field offers and says, from its launcher, its value, the hub's launcher names (nil: not read) and
    /// the launcher's list.
    static func modelState(launcher: String, model: String, launchers: [String]?, entry: ExtensionModelCatalogEntry?) -> ModelState {
        let catalog = entry?.catalog
        let policy = Self.policy(catalog)
        let choices = Self.choices(catalog)
        let matched = model.isEmpty ? nil : findModel(catalog, model)
        var state = ModelState(policy: policy, choices: choices, matched: matched)
        if launcher.isEmpty {
            state.warning = model.isEmpty ? nil : .noLauncher
        } else if let launchers, !launchers.contains(launcher) {
            state.warning = .launcherMissing(launcher: launcher)
        } else if catalog?.locked?.isEmpty == false, !model.isEmpty {
            state.policy = .fixed
            state.warning = .locked(launcher: launcher)
        } else if !model.isEmpty, catalog != nil, policy == .fixed, matched == nil {
            state.warning = .notOffered(model: model, launcher: launcher)
        } else if entry?.error?.isEmpty == false, entry?.loading != true, catalog == nil {
            state.warning = .loadFailed(launcher: launcher)
        }
        return state
    }

    // MARK: Efforts

    /// Every level some listed model takes: the known ones in their order, then the others as listed.
    private static func catalogEfforts(_ catalog: LauncherModels) -> [String] {
        var seen: Set<String> = []
        var extra: [String] = []
        for m in catalog.models where !m.custom {
            for e in m.efforts ?? [] where seen.insert(e).inserted && !codexEfforts.contains(e) {
                extra.append(e)
            }
        }
        return codexEfforts.filter(seen.contains) + extra
    }

    private static func runtimeEfforts(_ catalog: LauncherModels) -> [String] {
        catalog.agent == "codex" ? codexEfforts : standardEfforts
    }

    /// What an effort field offers and says, from its model sibling's launcher and value and the launcher's list. An
    /// empty model takes the launcher's default model's levels; a model the list doesn't have, on a channel that passes
    /// models on, the runtime's standard levels.
    static func effortState(launcher: String, model: String, effort: String, entry: ExtensionModelCatalogEntry?) -> EffortState {
        guard !launcher.isEmpty, let catalog = entry?.catalog else {
            return EffortState(supported: [], knownModel: false)
        }
        let matched = model.isEmpty ? defaultModel(catalog) : findModel(catalog, model)
        var supported: [String] = []
        var knownModel = false
        let typedTakesEffort = !catalog.isFixedModelPolicy && takesEffort(agent: catalog.agent)
        if let matched {
            knownModel = true
            supported = matched.efforts ?? []
        } else if model.isEmpty {
            if catalog.models.contains(where: { !$0.custom }) {
                knownModel = true
                supported = catalogEfforts(catalog)
            } else if typedTakesEffort {
                supported = runtimeEfforts(catalog)
            }
        } else if typedTakesEffort {
            supported = runtimeEfforts(catalog)
        }
        var warning: EffortWarning?
        if !effort.isEmpty {
            if knownModel && supported.isEmpty {
                warning = .modelTakesNone
            } else if !supported.isEmpty && !supported.contains(effort) {
                warning = .notSupported(effort: effort)
            }
        }
        return EffortState(supported: supported, defaultEffort: matched?.defaultEffort, warning: warning, knownModel: knownModel)
    }

    // MARK: Changes the user makes

    /// A row's text at key, trimmed; "" when it holds none (absent, null or not a string).
    static func text(_ row: [String: JSONValue], _ key: String) -> String {
        guard case .string(let value)? = row[key] else { return "" }
        return value.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    /// A launcher edit, picked from the hub's list or typed while that list is not in: what to set in its row now, and
    /// the model list to read before the rest can be cleared (nil: nothing waits). Now: the launcher, and the model and
    /// effort fields following it that no longer apply when its list is known or no launcher is left. Once `pending`
    /// is read, `clearsAfterLauncherChange` names the rest, if the row still names that launcher (`text`).
    /// The launcher the row already names (compared as `text` reads it) is no change: a picker or text field that sets
    /// its value again (the selected launcher tapped again) clears nothing and reads nothing, as on the web, where an
    /// unchanged value fires no change. Only different spacing of the same name is kept as typed.
    static func launcherEdit(_ launcher: String?, field name: String, row: [String: JSONValue], fields: [ExtensionField],
                             catalog: (ExtensionModelCatalogRef) -> LauncherModels?) -> (updates: [String: JSONValue?], pending: ExtensionModelCatalogRef?) {
        let value = launcher.flatMap { $0.isEmpty ? nil : JSONValue.string($0) }
        let newLauncher = launcher?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        if newLauncher == text(row, name) {
            return (row[name] == value ? [:] : [name: value], nil)
        }
        var updates: [String: JSONValue?] = [name: value]
        guard let model = fields.first(where: { $0.format == "model" && $0.launcherField == name }) else { return (updates, nil) }
        let ref = ExtensionModelCatalogRef(launcher: newLauncher, machine: sibling(model.machineField, in: row, fields: fields))
        let known = newLauncher.isEmpty ? nil : catalog(ref)
        guard newLauncher.isEmpty || known != nil else { return (updates, ref) }
        for clear in clearsAfterLauncherChange(fields: fields, row: row, launcherField: name, newLauncher: newLauncher, catalog: known) {
            updates.updateValue(nil, forKey: clear)
        }
        return (updates, nil)
    }

    /// The fields of a row (by name) to clear when the user picks `newLauncher` on `launcherField`: with no launcher,
    /// the models and efforts that follow it; on a fixed channel whose (known) list lacks the model, the model and
    /// then the effort; an effort the remaining model doesn't take. Nothing while the new list is unknown.
    static func clearsAfterLauncherChange(fields: [ExtensionField], row: [String: JSONValue], launcherField: String,
                                          newLauncher: String, catalog: LauncherModels?) -> Set<String> {
        var clears: Set<String> = []
        for modelField in fields where modelField.format == "model" && modelField.launcherField == launcherField {
            let model = text(row, modelField.name)
            let efforts = fields.filter { $0.format == "effort" && $0.modelField == modelField.name }
            if newLauncher.isEmpty {
                if !model.isEmpty { clears.insert(modelField.name) }
                for e in efforts where !text(row, e.name).isEmpty { clears.insert(e.name) }
                continue
            }
            guard let catalog else { continue }
            var effectiveModel = model
            var modelCleared = false
            if !model.isEmpty, catalog.isFixedModelPolicy, findModel(catalog, model) == nil {
                clears.insert(modelField.name)
                effectiveModel = ""
                modelCleared = true
            }
            for e in efforts {
                let effort = text(row, e.name)
                guard !effort.isEmpty else { continue }
                let state = effortState(launcher: newLauncher, model: effectiveModel, effort: effort, entry: .init(catalog: catalog))
                if (state.knownModel && state.supported.isEmpty) || (!state.supported.isEmpty && !state.supported.contains(effort))
                    || (modelCleared && !state.supported.contains(effort)) {
                    clears.insert(e.name)
                }
            }
        }
        return clears
    }

    /// The effort fields of a row (by name) to clear when the user picks `newModel` on `modelField`: the ones whose
    /// level the new model doesn't take. Nothing while the launcher's list is unknown.
    static func clearsAfterModelChange(fields: [ExtensionField], row: [String: JSONValue], modelField: String,
                                       launcher: String, newModel: String, catalog: LauncherModels?) -> Set<String> {
        guard let catalog else { return [] }
        var clears: Set<String> = []
        for e in fields where e.format == "effort" && e.modelField == modelField {
            let effort = text(row, e.name)
            guard !effort.isEmpty else { continue }
            let state = effortState(launcher: launcher, model: newModel, effort: effort, entry: .init(catalog: catalog))
            if (state.knownModel && state.supported.isEmpty) || (!state.supported.isEmpty && !state.supported.contains(effort)) {
                clears.insert(e.name)
            }
        }
        return clears
    }

    // MARK: Lists to read

    /// Every launcher and computer a model field of the form names in `config` (top level, groups, and each row of a
    /// list, its default rows when it has none saved), each once in the order found.
    static func referencedCatalogs(fields: [ExtensionField], config: [String: JSONValue]) -> [ExtensionModelCatalogRef] {
        var out: [ExtensionModelCatalogRef] = []
        func inspect(_ scopeFields: [ExtensionField], _ values: [String: JSONValue]) {
            for f in scopeFields where f.format == "model" && f.launcherField?.isEmpty == false {
                if let ref = catalogRef(model: f, in: values, fields: scopeFields), !out.contains(ref) { out.append(ref) }
            }
        }
        inspect(fields, config)
        for f in fields {
            if f.type == "object", let sub = f.fields, !sub.isEmpty {
                inspect(sub, config[f.name]?.object ?? [:])
            } else if f.type == "array", f.items?.type == "object", let sub = f.items?.fields, !sub.isEmpty {
                let rows = config[f.name]?.array ?? f.default?.array ?? []
                for row in rows { if let object = row.object { inspect(sub, object) } }
            }
        }
        return out
    }
}

/// The model lists an extension form's pickers read (#26266), one per launcher and computer, read once while the form
/// is open; a failed one is read again the next time it is asked for. A second ask while one is being read waits for it.
@Observable final class ExtensionModelCatalogs {
    /// Reads one list: the computer's launcher's when the ref names a computer, else the launcher provider's.
    typealias Loader = @Sendable (ExtensionModelCatalogRef) async throws -> LauncherModels?

    private(set) var entries: [ExtensionModelCatalogRef: ExtensionModelCatalogEntry] = [:]
    @ObservationIgnored private var reads: [ExtensionModelCatalogRef: Task<Void, Never>] = [:]
    @ObservationIgnored private var generation = 0

    func entry(_ ref: ExtensionModelCatalogRef?) -> ExtensionModelCatalogEntry? {
        ref.flatMap { entries[$0] }
    }

    /// Reads `ref`'s list unless it is in; returns once it is in or failed.
    func ensure(_ ref: ExtensionModelCatalogRef, load: @escaping Loader) async {
        guard !ref.launcher.isEmpty else { return }
        if let read = reads[ref] {
            await read.value
            return
        }
        if let entry = entries[ref], (entry.error ?? "").isEmpty, !entry.loading { return }
        entries[ref] = ExtensionModelCatalogEntry(catalog: entries[ref]?.catalog, loading: true)
        let generation = generation
        let read = Task { [weak self] in
            let result: Result<LauncherModels?, any Error>
            do { result = .success(try await load(ref)) } catch { result = .failure(error) }
            guard let self, self.generation == generation else { return }
            self.reads[ref] = nil
            switch result {
            case .success(let catalog): self.entries[ref] = ExtensionModelCatalogEntry(catalog: catalog)
            case .failure(let error): self.entries[ref] = ExtensionModelCatalogEntry(error: error.localizedDescription)
            }
        }
        reads[ref] = read
        await read.value
    }

    /// Reads every list in `refs` at once.
    func ensureAll(_ refs: [ExtensionModelCatalogRef], load: @escaping Loader) async {
        await withTaskGroup(of: Void.self) { group in
            for ref in refs {
                group.addTask { await self.ensure(ref, load: load) }
            }
        }
    }

    /// Forgets every list (another assistant's form); reads still under way land nowhere.
    func reset() {
        generation += 1
        reads = [:]
        entries = [:]
    }
}
