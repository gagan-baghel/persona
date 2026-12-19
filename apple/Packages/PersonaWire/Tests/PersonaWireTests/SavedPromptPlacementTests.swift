import Foundation
import PersonaWire
import Testing

@MainActor struct SavedPromptPlacementTests {
    private let a = UIPlacementManagerID("assistant-a")
    private let b = UIPlacementManagerID("assistant-b")
    private let prompt = SavedPrompt(id: "shared-id", name: "Plan", text: "Review the plan.")
    private let publicOwner = UIPlacementOwnerRef(kind: .hubPublic, hubScope: "example-hub", managerId: UIPlacementManagerID("layout"))

    @Test(arguments: AppleUIPlacementScope.allCases)
    func firstEditAdoptsOnlyThisDeviceScopeAndDeletedPromptsDisappear(_ scope: AppleUIPlacementScope) async throws {
        let reader = UIPlacementReader(scope: scope, region: SavedPromptPlacement.region)
        let entry = SavedPromptPlacement.entry(prompt.id)
        let target = UIPlacementTarget(scope: UIPlacementScope(scope.rawValue), regionId: SavedPromptPlacement.region.id, id: entry)
        let initial = layout(a, "before")
        var committed = layout(a, "after")
        committed.baseline = [bucket(scope.rawValue, entries: [recommended(entry)])]
        committed.overrides = [bucket(scope.rawValue, entries: [.init(id: entry, visibility: .pinned)])]
        var patches: [UIPlacementPatch] = []
        // A different assistant may keep serving its private layout while the public owner is offline.
        await reader.hello(hello, privateManager: a, write: {
            patches.append($0)
            return try JSON.encoder.encode(UIPlacementReceipt(layout: committed))
        }) { try answer(initial) }?.value
        #expect(reader.editor(for: entry).status == .ready)
        #expect(SavedPromptPlacement.visibility(prompt.id, in: reader.projection) == .more)
        #expect(SavedPromptPlacement.pinned(in: reader.projection, library: [prompt]).isEmpty)
        #expect(reader.editor(for: UIPlacementID("saved-prompt/send/shared-id")).status == .readOnly)

        await reader.edit(.setVisibility(.pinned), entry: entry)
        #expect(patches == [UIPlacementPatch(owner: initial.owner, revision: initial.revision, operations: [
            .adoptRecommendation(.init(revision: initial.revision, recommendationDigest: "digest",
                                       confirmed: [.init(target: target, leaf: .binding)])),
            .setVisibility(.init(target: target, visibility: .pinned))
        ])])
        #expect(SavedPromptPlacement.pinned(in: reader.projection, library: [prompt]) == [prompt])
        #expect(SavedPromptPlacement.pinned(in: reader.projection, library: []).isEmpty)
        for other in AppleUIPlacementScope.allCases where other != scope {
            let projection = UIPlacementProjection(layout: committed, recommendation: recommendation, scope: other,
                                                   region: SavedPromptPlacement.region)
            #expect(SavedPromptPlacement.visibility(prompt.id, in: projection) == .more)
        }
        await reader.hello(hello, privateManager: a) { try answer(committed, active: .init(digest: "deleted")) }?.value
        #expect(reader.projection?.entries.isEmpty == true)
    }

    @Test func switchingAssistantsCancelsAnEditAndIgnoresItsLateReceipt() async throws {
        let reader = UIPlacementReader(scope: .mac, region: SavedPromptPlacement.region)
        let entry = SavedPromptPlacement.entry(prompt.id)
        let first = layout(a, "first")
        let second = layout(b, "second")
        var late = layout(a, "committed")
        late.baseline = [bucket("global", entries: [recommended(entry)])]
        late.overrides = [bucket("macos:regular", entries: [.init(id: entry, visibility: .pinned)])]
        let receipt = try JSON.encoder.encode(UIPlacementReceipt(layout: late))
        let (starts, started) = AsyncStream.makeStream(of: Void.self)
        var held: CheckedContinuation<Data, Never>?
        var cancelled = false
        await reader.hello(hello, privateManager: a, write: { _ in
            let answer = await withCheckedContinuation {
                held = $0
                started.yield()
            }
            cancelled = Task.isCancelled
            return answer
        }) { try answer(first) }?.value
        let edit = Task { await reader.edit(.setVisibility(.pinned), entry: entry) }
        for await _ in starts { break }
        #expect(reader.editor().status == .saving)
        let next = reader.hello(hello, privateManager: b) { try answer(second) }
        #expect(reader.projection == nil)
        #expect(reader.invalidate(UIPlacementInvalidation(owner: first.owner, revision: late.revision)) == nil)
        #expect(reader.invalidate(UIPlacementInvalidation(owner: publicOwner, revision: late.revision)) == nil)
        await next?.value
        held?.resume(returning: receipt)
        await edit.value
        #expect(cancelled)
        #expect(SavedPromptPlacement.visibility(prompt.id, in: reader.projection) == .more)
        #expect(reader.projection?.entries.isEmpty == true)
    }

    @Test func privateReadOnlyFallbackAndNamedPath() async throws {
        let reader = UIPlacementReader(scope: .mac, region: SavedPromptPlacement.region)
        let legacy = UIPlacementHello(features: [], owner: nil)
        #expect(reader.hello(legacy, privateManager: a) { Issue.record("Legacy Hub received a private read"); return Data() } == nil)
        #expect(reader.editor().status == .legacyHub)
        for (status, expected) in [(404, UIPlacementReader.Status.legacyHub), (503, .unavailable), (403, .readOnly)] {
            await reader.hello(hello, privateManager: a) { throw UIPlacementReader.HTTPFailure(status: status) }?.value
            #expect(reader.editor().status == expected)
        }
        #expect(try UIPlacementHello.privatePath(a) == "/api/v1/managers/assistant-a/navigation/placements")
        #expect(try UIPlacementHello.privatePath(UIPlacementManagerID("team/assistant")) ==
                "/api/v1/managers/team%2Fassistant/navigation/placements")
    }

    private var hello: UIPlacementHello { .init(features: [], owner: publicOwner) }
    private var recommendation: UIPlacementRecommendation {
        .init(digest: "digest", baseline: [bucket("global", entries: [
            recommended(SavedPromptPlacement.entry(prompt.id)), recommended(UIPlacementID("saved-prompt/send/shared-id")),
        ])])
    }

    private func layout(_ id: UIPlacementManagerID, _ revision: String) -> UIPlacementLayout {
        .init(owner: .init(kind: .assistantPrivate, hubScope: publicOwner.hubScope, managerId: id), revision: .init(revision))
    }

    private func bucket(_ scope: String, entries: [UIPlacementEntry]) -> UIPlacementBucket {
        .init(scope: UIPlacementScope(scope), regionId: SavedPromptPlacement.region.id, entries: entries)
    }

    private func recommended(_ id: UIPlacementID) -> UIPlacementEntry {
        .init(id: id, binding: .init(hosts: ["ios", "macos"]), visibility: .more)
    }

    private func answer(_ layout: UIPlacementLayout, active: UIPlacementRecommendation? = nil) throws -> Data {
        try JSON.encoder.encode(Document(layout: layout, recommendation: active ?? recommendation))
    }

    private struct Document: Encodable {
        let layout: UIPlacementLayout
        let recommendation: UIPlacementRecommendation
    }
}
