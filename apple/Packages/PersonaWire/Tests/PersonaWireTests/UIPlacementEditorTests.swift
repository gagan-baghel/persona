import Foundation
import PersonaWire
import Testing

@MainActor struct UIPlacementEditorTests {
    private let entry = UIPlacementID("core/conversation.terminal")
    private let regionID = UIPlacementRegionID("core/conversation.header")
    private let owner = UIPlacementOwnerRef(kind: .hubPublic, hubScope: "example-hub", managerId: UIPlacementManagerID("layout"))
    private let binding = UIPlacementBinding(hosts: ["ios", "macos"])

    @Test(arguments: AppleUIPlacementScope.allCases)
    func adoptsOnlyTheCurrentClientAndRestoresItsInheritedVisibility(scope: AppleUIPlacementScope) async throws {
        let reader = reader(for: scope)
        let initial = layout("before")
        let target = UIPlacementTarget(scope: UIPlacementScope(scope.rawValue), regionId: regionID, id: entry)
        var confirmed = initial
        confirmed.revision = UIPlacementRevision("saved")
        confirmed.baseline = [bucket(scope.rawValue, binding: binding, visibility: .more)]
        confirmed.overrides = [bucket(scope.rawValue, visibility: .hidden), bucket("web:regular", visibility: .pinned)]
        var restored = confirmed
        restored.revision = UIPlacementRevision("restored")
        restored.overrides.removeFirst()
        let receipts = [confirmed, restored]
        var patches: [UIPlacementPatch] = []
        await reader.hello(hello, write: { patch in
            patches.append(patch)
            return try JSON.encoder.encode(UIPlacementReceipt(layout: receipts[patches.count - 1]))
        }) { try document(initial) }?.value

        #expect(reader.editor(for: entry).status == .ready)
        #expect(!reader.editor(for: entry).hasOverride)
        await reader.edit(.setVisibility(.hidden), entry: entry)
        let patch = try #require(patches.first)
        #expect(patch.owner == owner)
        #expect(patch.revision == initial.revision)
        #expect(patch.operations == [
            .adoptRecommendation(.init(revision: initial.revision, recommendationDigest: "digest",
                                       confirmed: [.init(target: target, leaf: .binding)])),
            .setVisibility(.init(target: target, visibility: .hidden))
        ])
        #expect(try JSON.decoder.decode(UIPlacementPatch.self, from: JSON.encoder.encode(patch)) == patch)
        #expect(reader.editor(for: entry).visibility == .hidden)
        #expect(reader.editor(for: entry).hasOverride)
        for other in AppleUIPlacementScope.allCases where other != scope {
            let projection = UIPlacementProjection(layout: confirmed, recommendation: recommendation, scope: other, region: region)
            #expect(projection.entries.isEmpty)
        }

        await reader.edit(.restoreDefault, entry: entry)
        #expect(patches.count == 2)
        #expect(patches.last?.revision == confirmed.revision)
        #expect(patches.last?.operations == [.clearOverride(.init(target: target, leaf: .visibility))])
        #expect(reader.editor(for: entry).visibility == .more)
        #expect(!reader.editor(for: entry).hasOverride)
    }

    @Test(arguments: [(409, ""), (400, "recommendation_conflict"), (400, "revision_conflict")])
    func conflictsRereadOnceWithoutReplaying(status: Int, code: String) async throws {
        let reader = reader(for: .iPhone)
        var reads = 0
        var patches: [UIPlacementPatch] = []
        await reader.hello(hello, write: { patch in
            patches.append(patch)
            throw UIPlacementReader.HTTPFailure(status: status, code: code)
        }) {
            reads += 1
            return try document(layout("rev-\(reads)", baseline: [bucket("global", binding: binding, visibility: reads == 1 ? .more : .pinned)]))
        }?.value

        await reader.edit(.setVisibility(.hidden), entry: entry)
        #expect(reads == 2)
        #expect(patches.count == 1)
        #expect(reader.editor(for: entry).visibility == .pinned)
        #expect(reader.editor(for: entry).feedback == .conflict)
        #expect(reader.editor(for: entry).status == .ready)
        await reader.edit(.setVisibility(.hidden), entry: entry)
        #expect(patches.last?.revision == UIPlacementRevision("rev-2"))
    }

    @Test func legacyAndOfflineAreReadOnlyAndKeepTheLastCanonicalPlacement() async throws {
        let reader = reader(for: .iPad)
        var reads = 0
        var writes = 0
        let legacy = UIPlacementHello(features: [], owner: nil)
        let offline = UIPlacementHello(features: [], owner: owner)
        let initial = layout("accepted", baseline: [bucket("global", binding: binding, visibility: .more)])
        let read: UIPlacementReader.Read = {
            reads += 1
            if reads == 2 { throw UIPlacementReader.HTTPFailure(status: 503) }
            return try document(initial)
        }
        let write: UIPlacementReader.Write = { _ in
            writes += 1
            throw UIPlacementReader.HTTPFailure(status: 503)
        }
        #expect(reader.hello(legacy, write: write, read: read) == nil)
        #expect(reader.editor(for: entry).status == .legacyHub)
        await reader.edit(.setVisibility(.hidden), entry: entry)
        #expect(reads == 0 && writes == 0)

        await reader.hello(hello, write: write, read: read)?.value
        await reader.edit(.setVisibility(.hidden), entry: entry)
        #expect(reader.editor(for: entry).visibility == .more)
        #expect(reader.editor(for: entry).status == .unavailable)
        #expect(reader.editor(for: entry).canRetry)
        await reader.edit(.setVisibility(.pinned), entry: entry)
        #expect(reads == 1 && writes == 1)

        await reader.hello(hello, write: write, read: read)?.value
        #expect(reader.editor(for: entry).status == .unavailable)
        #expect(reader.editor(for: entry).visibility == .more)
        #expect(reader.hello(offline, write: write, read: read) == nil)
        #expect(reader.editor(for: entry).status == .unavailable)
        let event = UIPlacementInvalidation(owner: owner, revision: initial.revision)
        await reader.invalidate(event)?.value
        #expect(reader.editor(for: entry).status == .ready)
        #expect(reads == 3)
    }

    @Test func inFlightWritesSerializeAndIgnoreTheReceiptAfterPairingChanges() async throws {
        let reader = reader(for: .mac)
        let initial = layout("accepted", baseline: [bucket("global", binding: binding, visibility: .pinned)])
        var final = initial
        final.revision = UIPlacementRevision("committed")
        final.overrides = [bucket("macos:regular", visibility: .hidden)]
        let encoded = try JSON.encoder.encode(UIPlacementReceipt(layout: final))
        let (starts, started) = AsyncStream.makeStream(of: Void.self)
        var finish: CheckedContinuation<Data, Never>?
        var writes = 0
        await reader.hello(hello, write: { _ in
            writes += 1
            return await withCheckedContinuation {
                finish = $0
                started.yield()
            }
        }) { try document(initial) }?.value
        let writing = Task { await reader.edit(.setVisibility(.hidden), entry: entry) }
        var iterator = starts.makeAsyncIterator()
        await iterator.next()
        #expect(reader.editor(for: entry).status == .saving)
        #expect(reader.editor(for: entry).visibility == .pinned)
        await reader.edit(.setVisibility(.more), entry: entry)
        #expect(writes == 1)

        reader.reset()
        finish?.resume(returning: encoded)
        await writing.value
        #expect(reader.editor(for: entry).status == .loading)
        #expect(reader.editor(for: entry).visibility == nil)
    }

    @Test func editsAndRestoresEachRegionAgainstOnePublicDocument() async throws {
        let footerID = UIPlacementRegionID("core/message.footer")
        let copy = UIPlacementID("core/message.copy")
        let quote = UIPlacementID("core/message.quote")
        let footer = UIPlacementRegion(id: footerID, entries: [copy, quote])
        let reader = UIPlacementReader(scope: .iPhone, region: region, additionalRegions: [footer])
        let recommendedFooter = UIPlacementBucket(scope: UIPlacementScope("global"), regionId: footerID, entries: [
            UIPlacementEntry(id: copy, binding: binding, visibility: .pinned),
            UIPlacementEntry(id: quote, binding: binding, visibility: .more)
        ])
        var rec = recommendation
        rec.baseline.append(recommendedFooter)
        var initial = layout("before", baseline: [
            bucket("global", binding: binding, visibility: .more),
            UIPlacementBucket(scope: UIPlacementScope("global"), regionId: footerID,
                              entries: [UIPlacementEntry(id: quote, binding: binding, visibility: .more)])
        ])
        let other = bucket("ios:compact", visibility: .hidden)
        let regular = UIPlacementBucket(scope: UIPlacementScope("ios:regular"), regionId: footerID,
                                        entries: [UIPlacementEntry(id: quote, visibility: .hidden)])
        initial.overrides = [other, regular]

        var edited = initial
        edited.revision = UIPlacementRevision("edited")
        edited.baseline.append(UIPlacementBucket(scope: UIPlacementScope("ios:compact"), regionId: footerID,
                                                  entries: [UIPlacementEntry(id: copy, binding: binding, visibility: .pinned)]))
        edited.overrides.append(UIPlacementBucket(scope: UIPlacementScope("ios:compact"), regionId: footerID,
                                                  entries: [UIPlacementEntry(id: copy, visibility: .pinned),
                                                            UIPlacementEntry(id: quote, visibility: .hidden)]))
        var restored = edited
        restored.revision = UIPlacementRevision("restored")
        restored.overrides = [other, regular]

        var reads = 0
        var patches: [UIPlacementPatch] = []
        let snapshots = [edited, restored]
        await reader.hello(hello, write: { patch in
            patches.append(patch)
            return try JSON.encoder.encode(UIPlacementReceipt(layout: snapshots[patches.count - 1]))
        }) {
            reads += 1
            return try JSON.encoder.encode(Document(layout: initial, recommendation: rec))
        }?.value

        #expect(reads == 1)
        #expect(reader.editor(for: copy, in: footerID).visibility == nil)
        #expect(reader.projection?.visibility(of: entry) == .hidden)
        #expect(reader.currentProjection(in: footerID)?.deviceVisibility(of: quote) == nil)

        await reader.edit(.setVisibility(.pinned), entry: copy, in: footerID)
        let target = UIPlacementTarget(scope: UIPlacementScope("ios:compact"), regionId: footerID, id: copy)
        #expect(patches.first?.operations == [
            .adoptRecommendation(.init(revision: initial.revision, recommendationDigest: rec.digest,
                                       confirmed: [.init(target: target, leaf: .binding)])),
            .setVisibility(.init(target: target, visibility: .pinned))
        ])
        #expect(reader.currentProjection(in: footerID)?.deviceVisibility(of: copy) == .pinned)
        #expect(reader.editor(in: footerID).hasOverride)

        await reader.restoreDefaults(in: footerID)
        #expect(patches.last?.revision == edited.revision)
        #expect(patches.last?.operations == [copy, quote].map { id in
            .clearOverride(.init(target: .init(scope: UIPlacementScope("ios:compact"), regionId: footerID, id: id), leaf: .visibility))
        })
        #expect(reader.currentProjection(in: footerID)?.visibility(of: copy) == .pinned)
        #expect(reader.currentProjection(in: footerID)?.deviceVisibility(of: copy) == nil)
        #expect(!reader.editor(in: footerID).hasOverride)
        #expect(reader.projection?.visibility(of: entry) == .hidden)

        await reader.hello(hello) { throw UIPlacementReader.HTTPFailure(status: 503) }?.value
        #expect(reader.currentProjection(in: footerID) == nil)
        #expect(reader.editor(in: footerID).status == .unavailable)
        #expect(reader.projection(in: footerID)?.visibility(of: copy) == .pinned)
        await reader.hello(hello) { throw UIPlacementReader.HTTPFailure(status: 404) }?.value
        #expect(reader.editor(in: footerID).status == .legacyHub)
        #expect(reader.currentProjection(in: footerID) == nil)
    }

    @Test(arguments: [AppleUIPlacementScope.iPhone, .iPad])
    func orderedRegionAdoptsAndMovesAtomicallyThenClearsOnlyItsDeviceOverrides(scope: AppleUIPlacementScope) async throws {
        let thinking = UIPlacementID("core/message.thinking-block")
        let answer = UIPlacementID("core/message.answer-body")
        let regionID = UIPlacementRegionID("core/message.process-blocks")
        let scopeID = UIPlacementScope(scope.rawValue)
        let region = UIPlacementRegion(id: regionID, defaultOrder: [thinking, answer], protectedEntries: [answer])
        let other = UIPlacementBucket(scope: .init("global"), regionId: regionID,
                                      entries: [.init(id: thinking, binding: .init(hosts: ["web"]), visibility: .pinned)])
        let recommended = UIPlacementBucket(scope: .init("global"), regionId: regionID,
                                            entries: [thinking, answer].map {
                                                .init(id: $0, binding: .init(hosts: ["web", "ios"]), visibility: .pinned)
                                            })
        let recommendation = UIPlacementRecommendation(digest: "digest", baseline: [recommended])
        let initial = layout("before", baseline: [other])
        let local = UIPlacementBucket(scope: scopeID, regionId: regionID,
                                      entries: recommended.entries)
        let override = UIPlacementBucket(scope: scopeID, regionId: regionID,
                                         entries: [.init(id: thinking, visibility: .hidden), .init(id: answer, visibility: .hidden)],
                                         order: [answer, thinking])
        var edited = initial
        edited.revision = .init("edited")
        edited.baseline.append(local)
        edited.overrides = [override]
        var restored = edited
        restored.revision = .init("restored")
        restored.overrides = []
        let reader = UIPlacementReader(scope: scope, region: region)
        var requests: [UIPlacementPatch] = []
        await reader.hello(hello, write: { patch in
            requests.append(patch)
            return try JSON.encoder.encode(UIPlacementReceipt(layout: requests.count == 1 ? edited : restored))
        }) { try JSON.encoder.encode(Document(layout: initial, recommendation: recommendation)) }?.value

        await reader.edit(.setVisibility(.hidden), entry: answer)
        #expect(requests.isEmpty)
        let answerTarget = UIPlacementTarget(scope: scopeID, regionId: regionID, id: answer)
        let thinkTarget = UIPlacementTarget(scope: scopeID, regionId: regionID, id: thinking)
        await reader.moveBefore(answer, before: thinking, in: regionID)
        #expect(requests.first?.operations == [
            .adoptRecommendation(.init(revision: initial.revision, recommendationDigest: recommendation.digest, confirmed: [
                .init(target: thinkTarget, leaf: .binding), .init(target: answerTarget, leaf: .binding),
                .init(target: answerTarget, leaf: .order),
            ])),
            .moveBefore(.init(target: answerTarget, beforeId: thinking)),
        ])
        #expect(reader.projection?.entries.map(\.id) == [answer, thinking])
        #expect(reader.editor(for: answer).visibility == .pinned)
        #expect(reader.editor().hasOverride)

        await reader.restoreDefaults(in: regionID)
        #expect(requests.count == 2)
        #expect(requests.last?.operations == [answerTarget, thinkTarget].flatMap { target in
            [.clearOverride(.init(target: target, leaf: .visibility)), .clearOverride(.init(target: target, leaf: .order))]
        })
        #expect(reader.projection?.entries.map(\.id) == [thinking, answer])
        #expect(!reader.editor().hasOverride)
    }

    private var hello: UIPlacementHello { UIPlacementHello(features: [UIPlacementHello.feature], owner: owner) }
    private var region: UIPlacementRegion { UIPlacementRegion(id: regionID, entries: [entry]) }
    private var recommendation: UIPlacementRecommendation {
        UIPlacementRecommendation(digest: "digest", baseline: [bucket("global", binding: binding, visibility: .more)])
    }

    private func reader(for scope: AppleUIPlacementScope) -> UIPlacementReader { UIPlacementReader(scope: scope, region: region) }

    private func layout(_ revision: String, baseline: [UIPlacementBucket] = []) -> UIPlacementLayout {
        UIPlacementLayout(owner: owner, revision: UIPlacementRevision(revision), baseline: baseline)
    }

    private func bucket(_ scope: String, binding: UIPlacementBinding? = nil, visibility: UIPlacementVisibility) -> UIPlacementBucket {
        UIPlacementBucket(scope: UIPlacementScope(scope), regionId: regionID,
                          entries: [UIPlacementEntry(id: entry, binding: binding, visibility: visibility)])
    }

    private func document(_ layout: UIPlacementLayout) throws -> Data {
        try JSON.encoder.encode(Document(layout: layout, recommendation: recommendation))
    }

    private struct Document: Encodable {
        let layout: UIPlacementLayout
        let recommendation: UIPlacementRecommendation
    }
}
