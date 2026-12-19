import Foundation
import PersonaWire
import Testing

struct UIPlacementProjectionTests {
    private let header = UIPlacementRegionID("core/conversation.header")
    private let tasks = UIPlacementID("core/conversation.tasks")
    private let find = UIPlacementID("core/conversation.find")
    private let library = UIPlacementRegionID("core/library.toolbar")

    @Test func frozenAppleViewsMatchBothSharedRecommendations() throws {
        let cases = try placementFixtures("upgrades", as: Upgrade.self)
        for test in cases {
            for view in test.expected.views {
                guard let scope = AppleUIPlacementScope(rawValue: view.scope.rawValue) else { continue }
                for bucket in view.projection {
                    // Treat newly recommended entries as implemented, so the fixture detects any accidental additions.
                    let entries = Set(([test.input.before, test.input.after].flatMap(\.baseline)
                        .filter { $0.regionId == bucket.regionId }.flatMap { $0.entries ?? [] }).map(\.id))
                    let variants = Set([test.input.before, test.input.after].flatMap(\.baseline)
                        .filter { $0.regionId == bucket.regionId }.compactMap(\.variant) + [bucket.variant].compactMap { $0 })
                    let region = UIPlacementRegion(id: bucket.regionId, entries: entries, variants: variants)
                    for recommendation in [test.input.before, test.input.after] {
                        let projection = UIPlacementProjection(layout: test.input.layout, recommendation: recommendation,
                                                               scope: scope, region: region)
                        compare(projection, with: bucket, host: view.host)
                        let visible = projection.entries.filter { $0.visibility != .hidden }.map(\.id)
                        #expect(visible == view.visible.filter { $0.regionId == bucket.regionId }.map(\.id),
                                "\(test.name) at \(scope.rawValue)")
                    }
                }
            }
        }
    }

    @Test func sixSparseLayersResolveInOrderOnEveryAppleScope() throws {
        let test = try #require(placementFixtures("upgrades", as: Upgrade.self).first {
            $0.name == "three_layers_resolve_each_sheet_before_applying_the_next"
        })
        let variants = Set(["standard", "spacious", "slim", "dense"].map { UIPlacementVariantID($0) })
        let region = UIPlacementRegion(id: header, entries: [tasks], variants: variants)
        var layout = test.input.layout
        var recommendation = test.input.after
        // Give the existing shared entry an iOS binding in both the accepted layout and current availability.
        layout.baseline[0].entries?[0].binding?.hosts.append("ios")
        recommendation.baseline[0].entries?[0].binding?.hosts.append("ios")
        for (scope, formLimit, clientLimit) in [(AppleUIPlacementScope.iPhone, 7, 11), (.iPad, 2, 12), (.mac, 2, 13)] {
            var scoped = layout
            let form: UIPlacementScope = UIPlacementScope(scope == .iPhone ? "compact" : "regular")
            if scope == .iPhone {
                let index = try #require(scoped.baseline.firstIndex { $0.regionId == header && $0.scope == form })
                scoped.baseline[index].limit = formLimit
            }
            let override = scoped.overrides
            scoped.overrides = []
            let native = UIPlacementScope(scope.rawValue)
            func project() -> UIPlacementProjection {
                UIPlacementProjection(layout: scoped, recommendation: recommendation, scope: scope, region: region)
            }
            #expect(project().limit == formLimit)
            scoped.baseline.append(UIPlacementBucket(scope: native, regionId: header, limit: clientLimit))
            #expect(project().limit == clientLimit)
            scoped.overrides = [try #require(override.first { $0.regionId == header && $0.scope == UIPlacementScope("global") })]
            #expect(project().limit == 4)
            #expect(project().entries.map(\.visibility) == [.hidden])
            scoped.overrides.append(UIPlacementBucket(scope: form, regionId: header, limit: 5))
            #expect(project().limit == 5)
            scoped.overrides.append(UIPlacementBucket(scope: native, regionId: header,
                                                     entries: [UIPlacementEntry(id: tasks, visibility: .more)], limit: 0))
            #expect(project().limit == 0)
            #expect(project().entries.map(\.visibility) == [.more])

            let withoutSiblingClients = project()
            scoped.overrides += override.filter { $0.scope == UIPlacementScope("web:regular") }
            scoped.overrides += AppleUIPlacementScope.allCases.filter { $0 != scope }.map { other in
                UIPlacementBucket(scope: UIPlacementScope(other.rawValue), regionId: header,
                                  entries: [UIPlacementEntry(id: tasks, visibility: .hidden)], limit: 99)
            }
            #expect(project() == withoutSiblingClients)
        }
    }

    @Test func sharedFutureIDsEnumsAndScopesAreSkipped() throws {
        let cases = try placementFixtures("writes", as: WriteCase.self)
        var future = try #require(cases.first { $0.name == "original_writer_keeps_newer_unknown_leaves" }?.expected.layout)
        let knownButUnknownVisibility = UIPlacementID("ext/example/search")
        let unknownID = UIPlacementID("peer/example/details")
        // Supplying a recommendation that knows both entries isolates the client's knowledge of IDs and visibility.
        let region = UIPlacementRegion(id: header, entries: [tasks, find, knownButUnknownVisibility],
                                       variants: [UIPlacementVariantID("standard")])
        #expect(future.baseline.flatMap { $0.entries ?? [] }.contains { $0.id == unknownID })
        #expect(future.overrides.flatMap { $0.entries ?? [] }.contains {
            $0.id == knownButUnknownVisibility && $0.visibility == .unknown("glance")
        })
        // A perfectly valid visibility on an unregistered ID still cannot create an action.
        let layer = try #require(future.overrides.firstIndex { $0.regionId == header })
        let index = try #require(future.overrides[layer].entries?.firstIndex { $0.id == unknownID })
        future.overrides[layer].entries?[index].visibility = .more
        future.overrides[layer].variant = future.overrides.first { $0.regionId != header }?.variant
        let recommended = UIPlacementRecommendation(digest: "fixture", baseline: future.baseline)
        let projection = UIPlacementProjection(layout: future, recommendation: recommended, scope: .iPhone, region: region)
        #expect(projection.entries.map(\.id) == [find, tasks])
        #expect(projection.entries.map(\.visibility) == [.pinned, .pinned])
        #expect(projection.variant == UIPlacementVariantID("standard"))

        let clients = try #require(cases.first { $0.name == "clients_edit_only_their_own_layers_and_keep_future_scopes" })
        let record = try #require(clients.expected.layout)
        let mac = try #require(clients.expected.views?.first { $0.scope == UIPlacementScope("macos:regular") }?.projection.first)
        let declaration = try #require(clients.input.recommendation)
        let toolbar = UIPlacementRegion(id: library, entries: Set((mac.entries ?? []).map(\.id)),
                                        variants: [UIPlacementVariantID("standard")])
        let native = UIPlacementProjection(layout: record, recommendation: declaration, scope: .mac, region: toolbar)
        compare(native, with: mac, host: "macos")
        let untouched = UIPlacementProjection(layout: record, recommendation: declaration, scope: .iPad, region: toolbar)
        #expect(untouched.entries.isEmpty)
        #expect(untouched.limit == 4)
    }

    private func compare(_ actual: UIPlacementProjection, with bucket: UIPlacementBucket, host: String) {
        let expected = (bucket.entries ?? []).filter { $0.binding?.hosts.contains(host) == true }
        #expect(actual.entries.map(\.id) == expected.map(\.id))
        #expect(actual.entries.map(\.visibility).map(Optional.some) == expected.map(\.visibility))
        #expect(actual.entries.map(\.group) == expected.map { $0.binding?.group })
        #expect(actual.limit == bucket.limit)
        #expect(actual.variant == bucket.variant)
    }

    private struct Upgrade: Decodable {
        let name: String
        let input: Input
        let expected: Expected
        struct Input: Decodable {
            let layout: UIPlacementLayout
            let before: UIPlacementRecommendation
            let after: UIPlacementRecommendation
        }
        struct Expected: Decodable {
            let views: [View]
            struct View: Decodable {
                let host: String
                let scope: UIPlacementScope
                let projection: [UIPlacementBucket]
                let visible: [Visible]
                struct Visible: Decodable {
                    let id: UIPlacementID
                    let regionId: UIPlacementRegionID
                    enum CodingKeys: String, CodingKey { case id; case regionId = "region_id" }
                }
            }
        }
    }

    private struct WriteCase: Decodable {
        let name: String
        let input: Input
        let expected: Expected
        struct Input: Decodable { let recommendation: UIPlacementRecommendation? }
        struct Expected: Decodable {
            let layout: UIPlacementLayout?
            let views: [View]?
            struct View: Decodable {
                let scope: UIPlacementScope
                let projection: [UIPlacementBucket]
            }
        }
    }
}

private struct PlacementFixtures<Fixture: Decodable>: Decodable { let cases: [Fixture] }

func placementFixtures<Fixture: Decodable>(_ name: String, as: Fixture.Type) throws -> [Fixture] {
    let url = URL(fileURLWithPath: #filePath).deletingLastPathComponent()
        .appendingPathComponent("../../../../../spec/fixtures/ui-placements/\(name).json")
    return try JSON.decoder.decode(PlacementFixtures<Fixture>.self, from: Data(contentsOf: url)).cases
}
