import CoreGraphics
import CryptoKit
import Foundation
import Observation
import PersonaWire

/// The canvas transform: a scale and an offset in screen points, persisted per graph key. Automatic fits are not
/// marked as touched; once the person pans, zooms or explicitly fits, redraws keep this transform.
nonisolated struct ExtensionGraphTransform: Codable, Equatable, Sendable {
    var scale = 1.0
    var x = 0.0
    var y = 0.0

    static let minimumScale = 0.25
    static let maximumScale = 2.0

    func apply(to point: CGPoint) -> CGPoint {
        CGPoint(x: point.x * scale + x, y: point.y * scale + y)
    }

    func zoom(_ factor: Double, around point: CGPoint) -> ExtensionGraphTransform {
        let next = min(max(scale * factor, Self.minimumScale), Self.maximumScale)
        guard next != scale else { return self }
        let ratio = next / scale
        return ExtensionGraphTransform(scale: next,
            x: point.x - (point.x - x) * ratio,
            y: point.y - (point.y - y) * ratio)
    }

    func zoom(_ factor: Double, in viewport: CGSize) -> ExtensionGraphTransform {
        zoom(factor, around: CGPoint(x: viewport.width / 2, y: viewport.height / 2))
    }

    static func fit(_ content: CGSize, in viewport: CGSize, minimum: Double = 0.25,
                    maximum: Double = 1.0) -> ExtensionGraphTransform {
        guard content.width > 0, content.height > 0, viewport.width > 0, viewport.height > 0 else {
            return ExtensionGraphTransform()
        }
        let scale = min(max(min(viewport.width / content.width, viewport.height / content.height), minimum), maximum)
        return ExtensionGraphTransform(scale: scale,
            x: (viewport.width - content.width * scale) / Double(2),
            y: (viewport.height - content.height * scale) / Double(2))
    }
}

nonisolated struct ExtensionGraphSavedState: Codable, Equatable, Sendable {
    var transform: ExtensionGraphTransform
    /// A node's explicit choice, false included: an unfolded default-folded node must stay unfolded.
    var folds: [String: Bool]
    var touched: Bool

    init(transform: ExtensionGraphTransform = ExtensionGraphTransform(), folds: [String: Bool] = [:], touched: Bool = false) {
        self.transform = transform
        self.folds = folds
        self.touched = touched
    }
}

private nonisolated struct ExtensionGraphSavedDocument: Codable, Sendable {
    var recent: [String] = []
    var pages: [String: ExtensionGraphSavedState] = [:]
}

nonisolated struct ExtensionGraphWalkthrough: Equatable {
    static let maximumSteps = 20

    let index: Int?
    let count: Int
    let step: ExtensionGraphStep?
    let nodes: Set<String>
    let edges: Set<ExtensionGraphStepEdge>
    let focusNodes: Set<String>

    init?(_ steps: [ExtensionGraphStep]?, at index: Int?) {
        guard let steps, !steps.isEmpty else { return nil }
        let limit = min(steps.count, Self.maximumSteps)
        count = limit
        self.index = index.map { max(0, min($0, limit - 1)) }
        step = self.index.map { steps[$0] }
        nodes = Set(step?.nodes ?? [])
        edges = Set(step?.edges ?? [])
        focusNodes = nodes.union(edges.flatMap { [$0.from, $0.to] })
    }

    var hasPrevious: Bool { (index ?? 0) > 0 }
    var hasNext: Bool { (index ?? -1) + 1 < count }
}

/// One bounded, actor-serialized state-cache document for every graph. Reads and writes are off the main actor.
private actor ExtensionGraphDiskStore {
    static let shared = ExtensionGraphDiskStore()
    private static let name = "extension-graph-scenes"
    private static let limit = 64
    private var document: ExtensionGraphSavedDocument?

    func state(_ key: String) -> ExtensionGraphSavedState? {
        loadDocument().pages[key]
    }

    func save(_ key: String, _ state: ExtensionGraphSavedState) {
        var document = loadDocument()
        document.pages[key] = state
        document.recent.removeAll { $0 == key }
        document.recent.append(key)
        if document.recent.count > Self.limit {
            let gone = document.recent.prefix(document.recent.count - Self.limit)
            document.recent.removeFirst(document.recent.count - Self.limit)
            for key in gone { document.pages[key] = nil }
        }
        self.document = document
        // The graph model chains its saves; waiting for the actual write here keeps that order on disk too.
        StateCache.saveNow(Self.name, document)
    }

    private func loadDocument() -> ExtensionGraphSavedDocument {
        if let document { return document }
        let loaded = StateCache.load(Self.name, as: ExtensionGraphSavedDocument.self) ?? ExtensionGraphSavedDocument()
        document = loaded
        return loaded
    }
}

/// The state of one graph canvas, shared by its inline drawing and full-screen cover. Graph arrangement and disk
/// restoration happen on reload; a redraw with the same key retains explicit fold choices and a touched transform.
@MainActor @Observable final class ExtensionGraphModel {
    @ObservationIgnored private(set) var graph: ExtensionGraphComponent
    private(set) var nodesByID: [String: ExtensionGraphNode]
    private(set) var parentTitles: [String: String]
    private(set) var layout: ExtensionGraphLayouter.Result?
    private(set) var folded: Set<String>
    private(set) var transform = ExtensionGraphTransform()
    private(set) var touched = false
    private(set) var needsFit = true
    private(set) var layoutVersion = 0
    private(set) var walkthrough: ExtensionGraphWalkthrough?
    private var requiredOpen: Set<String>

    @ObservationIgnored let componentKey: String
    @ObservationIgnored let namespace: String
    @ObservationIgnored let persistenceKey: String
    @ObservationIgnored private let keeps: Bool
    @ObservationIgnored private let onSave: ((ExtensionGraphSavedState) -> Void)?
    @ObservationIgnored private var requestedGraph: ExtensionGraphComponent
    @ObservationIgnored private var requestedStep: Int? = 0
    @ObservationIgnored private var foldChoices: [String: Bool]
    @ObservationIgnored private var restored: Bool
    @ObservationIgnored private var restoreTask: Task<ExtensionGraphSavedState?, Never>?
    @ObservationIgnored private var revision = 0
    @ObservationIgnored private var saveTask: Task<Void, Never>?
    @ObservationIgnored private var wheelSaveTask: Task<Void, Never>?

    /// `keeps: false` is the in-memory store used by tests and share pictures. `restored` injects their starting state.
    init(graph input: ExtensionGraphComponent, namespace: String = "", restored: ExtensionGraphSavedState? = nil,
         keeps: Bool = true, onSave: ((ExtensionGraphSavedState) -> Void)? = nil) {
        let graph = ExtensionGraphLayouter.drawableGraph(input)
        let walkthrough = ExtensionGraphWalkthrough(graph.steps, at: 0)
        let requiredOpen = Self.ancestors(of: walkthrough, in: graph)
        self.graph = graph
        requestedGraph = graph
        nodesByID = Dictionary(uniqueKeysWithValues: graph.nodes.map { ($0.id, $0) })
        parentTitles = Self.parentTitles(graph)
        componentKey = graph.key ?? ""
        self.namespace = namespace
        persistenceKey = Self.makePersistenceKey(graph.key, namespace: namespace)
        self.keeps = keeps
        self.onSave = onSave
        foldChoices = restored?.folds ?? [:]
        self.restored = restored != nil || !keeps || graph.key?.isEmpty != false
        self.requiredOpen = requiredOpen
        folded = Self.folds(for: graph, choices: foldChoices).subtracting(requiredOpen)
        self.walkthrough = walkthrough
        if let restored {
            transform = restored.transform
            touched = restored.touched
            needsFit = !restored.touched
        }
    }

    private static func makePersistenceKey(_ key: String?, namespace: String) -> String {
        guard let key, !key.isEmpty else { return "" }
        guard !namespace.isEmpty else { return key }
        // Component keys are unique only within a page. Hash the hub/page namespace rather than persisting its URL.
        let digest = SHA256.hash(data: Data((namespace + "\n" + key).utf8))
        return key + "-" + digest.prefix(16).map { String(format: "%02x", $0) }.joined()
    }

    /// ImageRenderer is synchronous and never runs `.task`: prepare one still scene per render pass, with no disk state.
    static func picture(_ graph: ExtensionGraphComponent) -> ExtensionGraphModel {
        let model = ExtensionGraphModel(graph: graph, keeps: false)
        model.layout = ExtensionGraphLayouter.layout(model.graph, folded: model.folded)
        return model
    }

    /// Recomputes only when the node arrangement, edges, direction or effective folds change. A state-only redraw
    /// reuses the prepared scene. A superseded computation never replaces a newer fold or view.
    func reload(_ input: ExtensionGraphComponent) async {
        requestedGraph = ExtensionGraphLayouter.drawableGraph(input)
        await updateLayout()
    }

    private func updateLayout() async {
        revision += 1
        let revision = revision
        await restoreIfNeeded()
        guard revision == self.revision else { return }
        let next = requestedGraph
        let nextWalkthrough = ExtensionGraphWalkthrough(next.steps, at: requestedStep)
        let nextRequiredOpen = Self.ancestors(of: nextWalkthrough, in: next)
        let nextFolded = Self.folds(for: next, choices: foldChoices).subtracting(nextRequiredOpen)
        let arrangementChanged = layout == nil || folded != nextFolded || !Self.sameArrangement(graph, next)
        let openingChanged = arrangementChanged || graph.selected != next.selected
        var arranged = layout
        if arrangementChanged {
            arranged = await Self.arrange(next, folded: nextFolded)
        }
        guard revision == self.revision else { return }
        graph = next
        if let nextWalkthrough { requestedStep = nextWalkthrough.index }
        if walkthrough != nextWalkthrough { walkthrough = nextWalkthrough }
        if requiredOpen != nextRequiredOpen { requiredOpen = nextRequiredOpen }
        if folded != nextFolded { folded = nextFolded }
        nodesByID = Dictionary(uniqueKeysWithValues: next.nodes.map { ($0.id, $0) })
        parentTitles = Self.parentTitles(next)
        if let arranged {
            if layout != arranged { layout = arranged }
            if openingChanged {
                layoutVersion += 1
                if !touched { needsFit = true }
            }
        }
    }

    func previousStep() async {
        guard let requestedStep, requestedStep > 0 else { return }
        self.requestedStep = requestedStep - 1
        await updateLayout()
    }

    func nextStep() async {
        let next = (requestedStep ?? -1) + 1
        let count = min(requestedGraph.steps?.count ?? 0, ExtensionGraphWalkthrough.maximumSteps)
        guard next < count else { return }
        requestedStep = next
        await updateLayout()
    }

    func resetSteps() async {
        guard requestedStep != nil else { return }
        requestedStep = nil
        await updateLayout()
    }

    /// Paths needed by a step stay open until the person moves on or resets. The user's fold choices are separate.
    private static func ancestors(of walkthrough: ExtensionGraphWalkthrough?, in graph: ExtensionGraphComponent) -> Set<String> {
        guard let walkthrough, !walkthrough.focusNodes.isEmpty else { return [] }
        let parents = Dictionary(grouping: graph.edges ?? [], by: \.to)
        var open: Set<String> = []
        var pending = Array(walkthrough.focusNodes)
        while let node = pending.popLast() {
            for edge in parents[node] ?? [] where open.insert(edge.from).inserted {
                pending.append(edge.from)
            }
        }
        return open
    }

    private static func folds(for graph: ExtensionGraphComponent, choices: [String: Bool]) -> Set<String> {
        var folds = Set(graph.folded ?? [])
        for (id, folded) in choices {
            if folded { folds.insert(id) } else { folds.remove(id) }
        }
        return folds
    }

    /// Only these fields feed `ExtensionGraphLayouter`: titles, badges, tones, progress and actions may change in place.
    private static func sameArrangement(_ old: ExtensionGraphComponent, _ new: ExtensionGraphComponent) -> Bool {
        guard old.layout == new.layout, old.direction == new.direction, old.edges == new.edges,
              old.nodes.count == new.nodes.count else { return false }
        for (left, right) in zip(old.nodes, new.nodes) where left.id != right.id || left.group != right.group {
            return false
        }
        return true
    }

    private static func parentTitles(_ graph: ExtensionGraphComponent) -> [String: String] {
        let nodes = Dictionary(uniqueKeysWithValues: graph.nodes.map { ($0.id, $0.title) })
        var parents: [String: String] = [:]
        for edge in graph.edges ?? [] where parents[edge.to] == nil {
            if let title = nodes[edge.from] { parents[edge.to] = title }
        }
        return parents
    }

    @concurrent nonisolated private static func arrange(_ graph: ExtensionGraphComponent,
                                                        folded: Set<String>) async -> ExtensionGraphLayouter.Result {
        ExtensionGraphLayouter.layout(graph, folded: folded)
    }

    func canFold(_ id: String) -> Bool {
        layout?.folds[id] != nil && !requiredOpen.contains(id)
    }

    func toggleFold(_ id: String) async {
        guard canFold(id) else { return }
        let next = !folded.contains(id)
        foldChoices[id] = next
        persist()
        await updateLayout()
    }

    func updateTransform(_ next: ExtensionGraphTransform, persist: Bool = false) {
        var next = next
        next.scale = min(max(next.scale, ExtensionGraphTransform.minimumScale), ExtensionGraphTransform.maximumScale)
        guard next != transform || !touched else { return }
        transform = next
        touched = true
        needsFit = false
        if persist { self.persist() }
    }

    /// A gesture's changed callbacks have already installed the final transform; saving it must not depend on a further change.
    /// Discrete wheel notches end separately, so their saves coalesce into one trailing write for the burst.
    func persistCurrent(coalesced: Bool = false) {
        wheelSaveTask?.cancel()
        guard coalesced else {
            writeCurrent()
            return
        }
        wheelSaveTask = Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(150))
            guard !Task.isCancelled else { return }
            self?.writeCurrent()
        }
    }

    func zoom(_ factor: Double, in viewport: CGSize) {
        updateTransform(transform.zoom(factor, in: viewport), persist: true)
    }

    /// Applies a fit calculated by the canvas. Automatic opening fits stay untouched; the Fit button persists its result.
    func applyFit(_ next: ExtensionGraphTransform, explicit: Bool) {
        if explicit {
            updateTransform(next, persist: true)
        } else {
            transform = next
            needsFit = false
        }
    }

    /// Full screen keeps a touched canvas exactly where it was; an untouched one takes its opening fit at the new size.
    func requestOpeningFit() {
        if !touched { needsFit = true }
    }

    private func restoreIfNeeded() async {
        guard !restored else { return }
        let task = restoreTask ?? Task { await ExtensionGraphDiskStore.shared.state(persistenceKey) }
        restoreTask = task
        let saved = await task.value
        guard !restored else { return }
        restored = true
        restoreTask = nil
        if let saved {
            foldChoices = saved.folds
            transform = saved.transform
            touched = saved.touched
            needsFit = !saved.touched
        }
    }

    private func persist() {
        wheelSaveTask?.cancel()
        writeCurrent()
    }

    private func writeCurrent() {
        guard keeps, !persistenceKey.isEmpty else {
            onSave?(ExtensionGraphSavedState(transform: transform, folds: foldChoices, touched: touched))
            return
        }
        let saved = ExtensionGraphSavedState(transform: transform, folds: foldChoices, touched: touched)
        onSave?(saved)
        let previous = saveTask
        saveTask = Task {
            await previous?.value
            await ExtensionGraphDiskStore.shared.save(persistenceKey, saved)
        }
    }
}
