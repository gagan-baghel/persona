import Foundation
import PersonaWire
import Testing

@MainActor struct UIPlacementEntryPresentationTests {
    private let owner = UIPlacementOwnerRef(kind: .hubPublic, hubScope: "example", managerId: UIPlacementManagerID("layout"))
    private let model = UIPlacementID("core/composer.model")
    private let region = UIPlacementRegionID("core/composer.actions")
    private let full = UIPlacementEntryVariantID("full")
    private let compact = UIPlacementEntryVariantID("compact")
    private let future = UIPlacementEntryVariantID("future")
    private let slot = UIPlacementSlotID("future-slot")
    private var hello: UIPlacementHello {
        UIPlacementHello(features: [UIPlacementHello.feature, UIPlacementHello.entryPresentationFeature], owner: owner)
    }

    private var registration: UIPlacementRegion {
        .init(id: region, entries: [model], entryVariants: [model: [full, compact]])
    }

    private func bucket(_ scope: String, _ entry: UIPlacementEntry) -> UIPlacementBucket {
        .init(scope: UIPlacementScope(scope), regionId: region, entries: [entry])
    }

    private var baseline: UIPlacementBucket {
        bucket("global", .init(id: model, binding: .init(hosts: ["ios"]), visibility: .pinned, variant: full))
    }

    private func choices(_ scope: String) -> UIPlacementEntryChoices {
        .init(scope: UIPlacementScope(scope), regionId: region, id: model, slots: [slot], variants: [compact, future, full])
    }

    private struct Document: Encodable {
        let layout: UIPlacementLayout
        let recommendation: UIPlacementRecommendation
    }

    private func document(_ layout: UIPlacementLayout, _ choices: [UIPlacementEntryChoices]?) throws -> Data {
        try JSON.encoder.encode(Document(layout: layout,
                                         recommendation: .init(digest: "digest", baseline: [baseline], entryChoices: choices)))
    }

    @Test(arguments: [AppleUIPlacementScope.iPhone, .iPad])
    func scopedChoicesAndAtomicVariantEdits(scope: AppleUIPlacementScope) async throws {
        let reader = UIPlacementReader(scope: scope, region: registration)
        let local = choices(scope.rawValue)
        let initial = UIPlacementLayout(owner: owner, revision: .init("initial"))
        var saved = initial
        saved.revision = .init("saved")
        saved.baseline = [baseline]
        saved.overrides = [bucket(scope.rawValue, .init(id: model, variant: compact))]
        var restored = saved
        restored.overrides = []
        var patches: [UIPlacementPatch] = []
        await reader.hello(hello, write: { patch in
            patches.append(patch)
            return try JSON.encoder.encode(UIPlacementReceipt(layout: patches.count == 1 ? saved : restored))
        }) { try document(initial, [choices("web:compact"), local]) }?.value
        #expect(reader.projection?.entryChoices == [local])
        #expect(reader.editor(for: model).variants == [compact, full])
        await reader.edit(.setEntryVariant(future), entry: model)
        await reader.edit(.restoreEntryVariant, entry: model)
        #expect(patches.isEmpty)
        await reader.edit(.setEntryVariant(compact), entry: model)
        let target = UIPlacementTarget(scope: .init(scope.rawValue), regionId: region, id: model)
        let patch = try #require(patches.first)
        #expect(patch.operations == [
            .adoptRecommendation(.init(revision: initial.revision, recommendationDigest: "digest",
                                       confirmed: [.init(target: target, leaf: .binding)])),
            .setEntryVariant(.init(target: target, variant: compact))
        ])
        #expect(try JSON.decoder.decode(UIPlacementPatch.self, from: JSON.encoder.encode(patch)) == patch)
        #expect(reader.projection?.entries.first?.variant == compact)
        #expect(reader.editor().hasOverride)
        #expect(reader.editor(for: model).hasVariantOverride)
        #expect(!reader.editor(for: model).hasOverride)
        await reader.edit(.restoreEntryVariant, entry: model)
        #expect(patches.count == 2)
        #expect(patches.last?.revision == saved.revision)
        #expect(patches.last?.operations == [.clearOverride(.init(target: target, leaf: .entryVariant))])
        #expect(reader.projection?.entries.first?.variant == full)
        #expect(!reader.editor().hasOverride)
    }

    @Test(arguments: [AppleUIPlacementScope.iPhone, .iPad])
    func mobileModelWithoutSlotsRespectsVisibilityAndResetsBothLeaves(scope: AppleUIPlacementScope) async throws {
        let reader = UIPlacementReader(scope: scope, region: registration)
        let target = UIPlacementTarget(scope: .init(scope.rawValue), regionId: region, id: model)
        var choice = UIPlacementEntryChoices(scope: target.scope, regionId: region, id: model,
                                             variants: [full, compact], visibilities: [.pinned, .more, .hidden])
        let original = UIPlacementLayout(owner: owner, revision: .init("original"), baseline: [baseline])
        var edited = original
        edited.overrides = [bucket(scope.rawValue, .init(id: model, visibility: .more, variant: compact))]
        var patches: [UIPlacementPatch] = []
        let write: UIPlacementReader.Write = { patch in
            patches.append(patch)
            return try JSON.encoder.encode(UIPlacementReceipt(layout: original))
        }
        await reader.hello(hello, write: write) { try document(edited, [choice]) }?.value
        #expect(reader.editor(for: model).variants == [full, compact])
        #expect(reader.editor(for: model).visibilities == [.pinned, .more, .hidden])
        #expect(reader.projection?.entries.first?.slot == nil)
        await reader.restoreDefaults(in: region)
        #expect(patches.first?.operations == [
            .clearOverride(.init(target: target, leaf: .visibility)),
            .clearOverride(.init(target: target, leaf: .entryVariant))
        ])
        #expect(!reader.editor().hasOverride)
        choice.visibilities = [.pinned, .unknown("future")]
        await reader.hello(hello, write: write) { try document(original, [choice]) }?.value
        #expect(reader.editor(for: model).visibilities == [.pinned])
        await reader.edit(.setVisibility(.hidden), entry: model)
        #expect(patches.count == 1)
    }

    @Test func noControlOrWritesWithoutExactSupportedChoicesOrAfterDowngrade() async throws {
        let reader = UIPlacementReader(scope: .iPhone, region: registration)
        let layout = UIPlacementLayout(owner: owner, revision: .init("rev"), baseline: [baseline],
                                       overrides: [bucket("ios:compact", .init(id: model, variant: compact))])
        let local = choices("ios:compact")
        var other = local
        other.regionId = .init("core/other")
        var unsupported = local
        unsupported.variants = [future]
        let reject: UIPlacementReader.Write = { _ in
            Issue.record("Unexpected write")
            return Data()
        }
        for declarations in [nil, [], [choices("ios:regular"), choices("global"), other, unsupported]] {
            await reader.hello(hello, write: reject) { try document(layout, declarations) }?.value
            #expect(reader.projection?.entries.first?.variant == compact)
            #expect(reader.editor(for: model).variants.isEmpty)
            await reader.edit(.setEntryVariant(compact), entry: model)
            await reader.edit(.restoreEntryVariant, entry: model)
            await reader.restoreDefaults(in: region)
        }
        await reader.hello(hello, write: reject) { try document(layout, [local]) }?.value
        #expect(reader.editor(for: model).hasVariantOverride)
        let legacy = UIPlacementHello(features: [UIPlacementHello.feature], owner: owner)
        await reader.hello(legacy, write: reject) { try document(layout, [local]) }?.value
        #expect(reader.projection?.entries.first?.variant == nil)
        #expect(reader.editor(for: model).variants.isEmpty)
        await reader.edit(.setEntryVariant(full), entry: model)
        await reader.restoreDefaults(in: region)
    }

    @Test func sparseUnknownLeavesSurviveVisibilityAndRegionReset() async throws {
        let reader = UIPlacementReader(scope: .iPhone, region: registration)
        let layout = UIPlacementLayout(owner: owner, revision: .init("rev"), baseline: [baseline],
                                       overrides: [bucket("compact", .init(id: model, slot: slot)),
                                                   bucket("ios:compact", .init(id: model, visibility: .more, variant: future))])
        var patches: [UIPlacementPatch] = []
        await reader.hello(hello, write: { patch in
            patches.append(patch)
            return try JSON.encoder.encode(UIPlacementReceipt(layout: layout))
        }) { try document(layout, [choices("ios:compact")]) }?.value
        await reader.edit(.setVisibility(.hidden), entry: model)
        await reader.restoreDefaults(in: region)
        let target = UIPlacementTarget(scope: .init("ios:compact"), regionId: region, id: model)
        #expect(patches.map(\.operations) == [[.setVisibility(.init(target: target, visibility: .hidden))],
                                             [.clearOverride(.init(target: target, leaf: .visibility))]])
        #expect(reader.projection?.entries.first?.variant == future)
        #expect(reader.projection?.entries.first?.slot == slot)
    }
}
