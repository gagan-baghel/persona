import Foundation
import PersonaWire
import SwiftUI
import Testing
import UIKit
@testable import Persona

/// UI version 16 `Header.thumbnail` tests: wide/square cover sizing, source validation, hub image loading,
/// broken-image fallback semantics, and version advertisement boundaries.
@MainActor
struct ExtensionHeaderThumbnailTests {
    private static func exampleData(_ name: String) throws -> Data {
        let url = URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent()
            .deletingLastPathComponent()
            .deletingLastPathComponent()
            .appending(path: "schema/extension/examples/\(name)")
        return try Data(contentsOf: url)
    }

    private static func validPNG(width: Int, height: Int) throws -> Data {
        let format = UIGraphicsImageRendererFormat()
        format.scale = 1
        let data = UIGraphicsImageRenderer(size: CGSize(width: width, height: height), format: format).image { ctx in
            UIColor.systemBlue.setFill()
            ctx.fill(CGRect(x: 0, y: 0, width: width, height: height))
        }.pngData()
        return try #require(data)
    }

    @Test func decodesV16HeaderThumbnailExampleAndBuildsHeaderBlock() throws {
        let view = try JSONDecoder().decode(ExtensionView.self, from: try Self.exampleData("View.v16-header-thumbnail.json"))
        let blocks = CodePageBlocks.of(view, sections: [0], state: CodePageState.scratch(), look: .unified, canComment: false)
        guard case .header(_, let header) = blocks.first else {
            Issue.record("Expected header block as first item")
            return
        }
        #expect(header.title == "Field recordings")
        #expect(header.subtitle == "Sounds of the coast")
        #expect(header.thumbnail?.ref == "coast-cover")
        #expect(header.thumbnail?.aspect == ExtensionThumbnailAspect.wide)
        #expect(header.avatar == nil)
    }

    @Test func resolvesWideAndSquareThumbnailSizesThroughThemeTokens() {
        let wide = ExtensionThumbnail(url: "https://example.com/wide.jpg", aspect: ExtensionThumbnailAspect.wide)
        let square = ExtensionThumbnail(url: "https://example.com/square.jpg", aspect: ExtensionThumbnailAspect.square)
        let omitted = ExtensionThumbnail(url: "https://example.com/default.jpg")

        #expect(CodeHeaderThumbnailSpec.isWide(wide))
        #expect(CodeHeaderThumbnailSpec.width(wide) == Theme.Size.box110)
        #expect(CodeHeaderThumbnailSpec.height == Theme.Size.box64)

        #expect(!CodeHeaderThumbnailSpec.isWide(square))
        #expect(CodeHeaderThumbnailSpec.width(square) == Theme.Size.box64)

        #expect(!CodeHeaderThumbnailSpec.isWide(omitted))
        #expect(CodeHeaderThumbnailSpec.width(omitted) == Theme.Size.box64)
    }

    @Test func rejectsUnloadableSourcesForCleanTextFallback() {
        let validRemote = ExtensionThumbnail(url: "https://example.com/cover.jpg", aspect: ExtensionThumbnailAspect.wide)
        #expect(CodeHeaderThumbnailSpec.source(for: validRemote, hasController: false) == .remote(URL(string: "https://example.com/cover.jpg")!))

        let insecureHTTP = ExtensionThumbnail(url: "http://example.com/cover.jpg", aspect: ExtensionThumbnailAspect.wide)
        #expect(CodeHeaderThumbnailSpec.source(for: insecureHTTP, hasController: true) == nil)

        let credentialed = ExtensionThumbnail(url: "https://user:pass@example.com/cover.jpg", aspect: ExtensionThumbnailAspect.square)
        #expect(CodeHeaderThumbnailSpec.source(for: credentialed, hasController: true) == nil)

        let unsignedRef = ExtensionThumbnail(aspect: ExtensionThumbnailAspect.wide, ref: "coast-cover")
        #expect(CodeHeaderThumbnailSpec.source(for: unsignedRef, hasController: true) == nil)

        let signedPath = ExtensionThumbnail(ref: "coast-cover", path: "/api/v1/extensions/audio/-/image/tok_1")
        #expect(CodeHeaderThumbnailSpec.source(for: signedPath, hasController: true) == .hub("/api/v1/extensions/audio/-/image/tok_1"))
        #expect(CodeHeaderThumbnailSpec.source(for: signedPath, hasController: false) == nil)
    }

    @Test func hubThumbnailLoadsValidImageAndFallsBackOnBrokenBytesOrError() async throws {
        let hub = FakeHub()
        let png = try Self.validPNG(width: 160, height: 90)
        let goodPath = "/api/v1/extensions/catalog/-/image/header_ok"
        let corruptPath = "/api/v1/extensions/catalog/-/image/header_corrupt"
        let missingPath = "/api/v1/extensions/catalog/-/image/header_missing"
        hub.on("POST", "/api/v1/plugins/catalog/-/ui/detail", json: #"{"view":{"sections":[]}}"#)
        hub.on("GET", goodPath) { _ in png }
        hub.on("GET", corruptPath) { _ in Data("not-a-valid-image".utf8) }
        hub.on("GET", missingPath) { _ in throw APIError(status: 404, message: "not found") }

        let model = ExtensionViewModel(plugin: "catalog", ui: "detail", deps: .init(api: { hub.client }))
        let loaded = await ExtensionPicture.loadHubImage(path: goodPath, model: model, pixels: 220)
        #expect(loaded != nil)
        #expect(hub.sent("GET", goodPath).last?.query["w"] == "220")

        let corrupt = await ExtensionPicture.loadHubImage(path: corruptPath, model: model, pixels: 220)
        #expect(corrupt == nil, "corrupt image bytes must return nil so the header collapses to text")

        let missing = await ExtensionPicture.loadHubImage(path: missingPath, model: model, pixels: 220)
        #expect(missing == nil, "hub error must return nil so the header collapses to text")
    }

    @Test func advertisesVersion18ForAppPagesAndCards() {
        #expect(ExtensionUIContext.pageVersion == 18)
        #expect(ExtensionUIContext.cardVersion == 18)
        #expect(ExtensionUIContext.here().forPage().uiVersion == 18)
        #expect(ExtensionUIContext.here(size: "compact").drawnByApp().uiVersion == 18)
        #expect(ExtensionPageStream.uiVersion == 18)
        #expect(ExtensionSurfaceStreamReducer.uiVersion == 15)
        #expect(ExtensionUIContext.here().uiVersion == 3)
    }

    @Test func headerViewsRenderWideSquareAndFallbackInLightAndDark() {
        let wide = ExtensionHeaderComponent(
            title: "Field recordings",
            subtitle: "Sounds of the coast recorded at dawn across three rocky coves.",
            badges: [ExtensionBadge(text: "New", tone: "positive")],
            facts: [ExtensionFact(label: "Tracks", value: "8")],
            thumbnail: ExtensionThumbnail(url: "https://example.com/wide.jpg", aspect: ExtensionThumbnailAspect.wide)
        )
        let square = ExtensionHeaderComponent(
            title: "Morning edition",
            subtitle: "Daily essays and audio notes.",
            thumbnail: ExtensionThumbnail(url: "https://example.com/square.jpg", aspect: ExtensionThumbnailAspect.square)
        )
        let unloadable = ExtensionHeaderComponent(
            title: "Fallback title",
            subtitle: "Degrades cleanly to pure text.",
            thumbnail: ExtensionThumbnail(aspect: ExtensionThumbnailAspect.wide, ref: "unsigned-cover")
        )

        for scheme in [ColorScheme.light, ColorScheme.dark] {
            for header in [wide, square, unloadable] {
                let host = UIHostingController(rootView: CodeHeaderView(header: header).environment(\.colorScheme, scheme))
                let size = host.sizeThatFits(in: CGSize(width: 390, height: 400))
                #expect(size.width > 0 && size.height > 0)
            }
        }
    }
}
