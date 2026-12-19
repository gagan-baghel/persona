import MarkdownUI
import PersonaKit
import SwiftUI
import Testing
import UIKit
@testable import Persona

/// Markdown replies resolve `MarkdownUI.BlockNode: SwiftUI.View` (`BlockNode+View.swift`) across every block kind
/// (#17178): a static-archive link that omits `BlockNode+View.o` drops that conformance from `__TEXT,__swift5_proto`
/// and aborts inside `swift_getAssociatedTypeWitnessSlow` as soon as SwiftUI builds `Markdown.body`.
@MainActor
struct MarkdownBlockConformanceTests {
    /// Exercises every `MarkdownUI.BlockNode` case (`heading`, `paragraph`, `blockquote`, `bulletedList`,
    /// `numberedList`, `taskList`, `codeBlock`, `htmlBlock`, `table`, `thematicBreak`) plus inline formatting.
    static let allBlocksDocument = """
    # Heading One

    Plain paragraph with **bold**, *italic*, `inlineCode()`, and [link](https://example.com).

    > Quoted note across **MarkdownUI** blocks.

    - Bullet one
    - Bullet two

    1. First numbered step
    2. Second numbered step

    - [x] Completed task item
    - [ ] Pending task item

    ```swift
    struct Check { let ok = true }
    ```

    <div>Inline HTML block</div>

    | Column | Status |
    | --- | --- |
    | BlockNode | Ready |

    ---
    """

    private func renderSizeAndInk(_ view: some View, width: CGFloat = 390) async throws -> (height: CGFloat, inkPixels: Int) {
        let box = ConformanceHeightBox()
        let hosted = view
            .frame(width: width, alignment: .topLeading)
            .fixedSize(horizontal: false, vertical: true)
            .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { box.height = $0 }
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            .background(Color.white)
            .ignoresSafeArea()
            .environment(\.colorScheme, .light)
        let scene = UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first
        let window = scene.map { UIWindow(windowScene: $0) } ?? UIWindow()
        window.frame = CGRect(x: 0, y: 0, width: width, height: 2400)
        window.windowLevel = .alert + 1
        window.rootViewController = UIHostingController(rootView: hosted)
        window.makeKeyAndVisible()
        defer { window.isHidden = true }

        var last: CGFloat = -1
        var steady = 0
        for _ in 0..<60 where steady < 4 {
            try await Task.sleep(for: .milliseconds(50))
            window.layoutIfNeeded()
            steady = box.height == last && box.height > 0 ? steady + 1 : 0
            last = box.height
        }
        let height = box.height
        #expect(height > 0)

        let format = UIGraphicsImageRendererFormat()
        format.scale = 2
        let image = UIGraphicsImageRenderer(size: CGSize(width: width, height: ceil(height)), format: format).image { _ in
            window.drawHierarchy(in: window.bounds, afterScreenUpdates: true)
        }
        let cg = try #require(image.cgImage)
        var pixels = [UInt8](repeating: 0, count: cg.width * cg.height * 4)
        let context = try #require(CGContext(
            data: &pixels,
            width: cg.width,
            height: cg.height,
            bitsPerComponent: 8,
            bytesPerRow: cg.width * 4,
            space: CGColorSpaceCreateDeviceRGB(),
            bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue
        ))
        context.draw(cg, in: CGRect(x: 0, y: 0, width: cg.width, height: cg.height))
        let ink = stride(from: 0, to: pixels.count, by: 4).reduce(into: 0) { count, offset in
            if pixels[offset] < 245 || pixels[offset + 1] < 245 || pixels[offset + 2] < 245 {
                count += 1
            }
        }
        return (height, ink)
    }

    @Test func markdownRendersAllBlockNodeVariantsWithoutWitnessAbort() async throws {
        let view = Markdown(MarkdownMemo.content(Self.allBlocksDocument))
            .markdownTheme(.persona)
            .markdownSoftBreakMode(.lineBreak)
            .frame(maxWidth: .infinity, alignment: .leading)
        let result = try await renderSizeAndInk(view)
        #expect(result.height > 200)
        #expect(result.inkPixels > 100)
    }

    @Test func assistantRichMarkdownNoticeRendersThroughAppPipeline() async throws {
        let notice = "Session notice: synced `3` updates."
        let rowText = AssistantRowText(notice)
        let model = AppModel(stateFolder: FileManager.default.temporaryDirectory.appendingPathComponent("markdown-conformance-\(UUID().uuidString)"))
        let view = AssistantRichMarkdown(text: notice, itemID: "notice#0", memo: rowText, memoKey: "notice#0")
            .markdownTheme(.persona)
            .environment(model)
        let result = try await renderSizeAndInk(view)
        #expect(result.height > 10)
        #expect(result.inkPixels > 20)
    }

    @Test func singleTildeStrikethroughConformsToSharedFixtures() throws {
        struct FixtureFile: Decodable {
            struct Case: Decodable {
                struct Input: Decodable { let markdown: String }
                struct Expected: Decodable {
                    let struck: [String]
                    let text: String
                }
                let name: String
                let input: Input
                let expected: Expected
            }
            let cases: [Case]
        }

        let fixtureURL = URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent()
            .deletingLastPathComponent()
            .deletingLastPathComponent()
            .appending(path: "spec/fixtures/markdown/strikethrough.json")
        let fixture = try JSONDecoder().decode(FixtureFile.self, from: Data(contentsOf: fixtureURL))
        #expect(!fixture.cases.isEmpty)

        for item in fixture.cases {
            let escaped = SingleTildeEscape.apply(item.input.markdown)
            let content = MarkdownContent(escaped)
            let html = content.renderHTML()
            let struck = try Self.extractDelSpans(from: html)

            #expect(struck == item.expected.struck, "MarkdownUI struck mismatch for \(item.name): \(html)")
            #expect(Self.plainText(fromHTML: html) == item.expected.text, "MarkdownUI HTML text mismatch for \(item.name): \(html)")
            if item.expected.struck.isEmpty {
                #expect(content.renderPlainText() == item.expected.text, "MarkdownUI plainText mismatch for \(item.name)")
            }
            if item.name == "tilde_in_link_label_and_url" {
                #expect(html.contains("href=\"https://example.com/~user/a~b\""))
            }
        }

        let memoContent = MarkdownMemo.content("Remaining ~14~16 ms gap")
        #expect(try Self.extractDelSpans(from: memoContent.renderHTML()).isEmpty)
        #expect(memoContent.renderPlainText() == "Remaining ~14~16 ms gap")

        let row = AssistantRowText("Files ~/notes/a.md and ~/notes/b.md")
        #expect(try Self.extractDelSpans(from: row.markdown.renderHTML()).isEmpty)
        #expect(row.markdown.renderPlainText() == "Files ~/notes/a.md and ~/notes/b.md")
        #expect(row.paths.paths == ["~/notes/a.md", "~/notes/b.md"])
    }

    private static func extractDelSpans(from html: String) throws -> [String] {
        let regex = try NSRegularExpression(pattern: "<del>(.*?)</del>", options: [.dotMatchesLineSeparators])
        let ns = html as NSString
        return regex.matches(in: html, range: NSRange(location: 0, length: ns.length)).map { match in
            ns.substring(with: match.range(at: 1))
        }
    }

    private static func plainText(fromHTML html: String) -> String {
        let stripped = html.replacingOccurrences(of: "<[^>]+>", with: "", options: .regularExpression)
        return stripped
            .replacingOccurrences(of: "&amp;", with: "&")
            .replacingOccurrences(of: "&lt;", with: "<")
            .replacingOccurrences(of: "&gt;", with: ">")
            .replacingOccurrences(of: "&quot;", with: "\"")
            .replacingOccurrences(of: "&#39;", with: "'")
            .trimmingCharacters(in: .whitespacesAndNewlines)
    }
}

private final class ConformanceHeightBox {
    var height: CGFloat = 0
}
