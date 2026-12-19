import PersonaModuleAPI
import PersonaWire
import Testing

struct ComposerModelVariantTests {
    @Test(arguments: [AppleUIPlacementScope.iPhone, .iPad])
    func onlyAcceptedInComposerVariantsChangeTheModelButton(scope: AppleUIPlacementScope) {
        let model = ComposerActionPlacement.model.id
        let region = ComposerActionPlacement.region
        let baseline = UIPlacementBucket(scope: .init("global"), regionId: region.id, entries: [
            .init(id: model, binding: .init(hosts: ["ios"]), visibility: .pinned)
        ])
        func variant(_ raw: String?, slot: String? = nil, negotiated: Bool = true) -> ComposerModelVariant {
            let entry = UIPlacementEntry(id: model, slot: slot.map { .init($0) }, variant: raw.map { .init($0) })
            let local = UIPlacementBucket(scope: .init(scope.rawValue), regionId: region.id, entries: [entry])
            let projection = UIPlacementProjection(layout: .init(baseline: [baseline], overrides: [local]),
                                                   recommendation: .init(baseline: [baseline]), scope: scope,
                                                   region: region, entryPresentation: negotiated)
            return ComposerModelVariant(in: projection)
        }
        #expect(ComposerModelVariant(in: nil) == .full)
        #expect(variant(nil) == .full)
        #expect(variant("full") == .full)
        #expect(variant("compact") == .compact)
        #expect(variant("compact", slot: "in-composer") == .compact)
        #expect(variant("compact", negotiated: false) == .full)
        #expect(variant("compact", slot: "bottom-bar") == .full)
        #expect(variant("compact", slot: "future") == .full)
        #expect(variant("future") == .full)
    }
}
