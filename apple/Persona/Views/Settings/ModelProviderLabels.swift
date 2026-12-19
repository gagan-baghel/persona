import Foundation

/// Display names for settings pickers. Selections always carry the hub's original provider or launcher ID.
nonisolated enum ModelProviderLabels {
    private static let launcherPrefix = "launcher."

    static func launcherID(_ providerID: String) -> String {
        providerID.hasPrefix(launcherPrefix) ? String(providerID.dropFirst(launcherPrefix.count)) : providerID
    }

    static func agent(_ provider: ModelProvider) -> String {
        let raw = ModelProfilesLogic.trim(provider.agent)
        if let raw, Session.providerEngines.contains(raw.lowercased()) {
            return AssistantModelChoice.agentID(launcherID(provider.id))
        }
        return AssistantModelChoice.agentID(raw ?? ModelProfilesLogic.effortAgent(providerID: provider.id, provider: provider))
    }

    /// Flat pickers qualify a repeated provider name by Agent, then by launcher ID when needed.
    static func optionLabels(_ providers: [ModelProvider]) -> [String: String] {
        let titles = providers.map(title)
        let duplicates = repeated(titles)
        let labels = zip(providers, titles).map { provider, title in
            if duplicates.contains(title), provider.kind == "launcher" || ModelProfilesLogic.trim(provider.agent) != nil {
                return [title, AssistantModelChoice.otherEngineName(agent(provider))].joined(separator: " · ")
            }
            return title
        }
        return uniqueLabels(providers, labels: labels)
    }

    /// Keep a saved source editable when the hub hides it or omits it from the current catalog.
    static func roleSources(_ providers: [ModelProvider], selectedID: String, selectedName: String? = nil) -> [ModelProvider] {
        var sources = providers.filter {
            $0.kind == "launcher" && $0.id.hasPrefix(launcherPrefix) && ($0.hidden != true || $0.id == selectedID)
        }
        if selectedID.hasPrefix(launcherPrefix), !sources.contains(where: { $0.id == selectedID }) {
            sources.append(ModelProvider(id: selectedID, name: selectedName ?? launcherID(selectedID), kind: "launcher"))
        }
        return sources
    }

    /// In the source picker the Agent is already named above the source choices.
    static func sourceLabels(_ sources: [ModelProvider]) -> [String: String] {
        let builtIn = String(localized: "Built-in")
        let labels = sources.map { source in
            let native = source.source == "builtin" || (source.source != "persona" && launcherID(source.id) == agent(source))
            return native ? builtIn : title(source)
        }
        return uniqueLabels(sources, labels: labels)
    }

    private static func title(_ provider: ModelProvider) -> String {
        let id = launcherID(provider.id)
        if Session.isTraeCLIName(id) { return Session.traeCLIName }
        return ModelProfilesLogic.trim(provider.name) ?? id
    }

    private static func repeated(_ labels: [String]) -> Set<String> {
        var seen: Set<String> = []
        return Set(labels.filter { !seen.insert($0).inserted })
    }

    private static func uniqueLabels(_ providers: [ModelProvider], labels: [String]) -> [String: String] {
        let duplicates = repeated(labels)
        var used = Set(labels)
        var result: [String: String] = [:]
        for (provider, title) in zip(providers, labels) {
            var label = title
            if duplicates.contains(title) {
                repeat { label += " (\(launcherID(provider.id)))" } while !used.insert(label).inserted
            }
            result[provider.id] = label
        }
        return result
    }
}
