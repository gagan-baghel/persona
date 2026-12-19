import Foundation
import Testing
@testable import PersonaKit

/// Disabling GFM single-tilde strikethrough outside code, math, HTML, URLs, and link destinations (#23667).
struct SingleTildeEscapeTests {
    private static let fixtureURL = URL(fileURLWithPath: #filePath)
        .deletingLastPathComponent()
        .deletingLastPathComponent()
        .deletingLastPathComponent()
        .deletingLastPathComponent()
        .deletingLastPathComponent()
        .deletingLastPathComponent()
        .appendingPathComponent("spec/fixtures/markdown/strikethrough.json")

    private struct FixtureFile: Decodable {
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

    @Test func fastPathReturnsUntouchedWhenNoTilde() {
        let plain = "Plain paragraph with **bold**, `code`, and 14-16 ms."
        #expect(SingleTildeEscape.apply(plain) == plain)
    }

    @Test func replaysSharedStrikethroughFixturesWithAttributedString() throws {
        let data = try Data(contentsOf: Self.fixtureURL)
        let fixture = try JSONDecoder().decode(FixtureFile.self, from: data)
        #expect(!fixture.cases.isEmpty)

        for item in fixture.cases {
            let escaped = SingleTildeEscape.apply(item.input.markdown)
            let parsed = try AttributedString(
                markdown: escaped,
                options: .init(interpretedSyntax: .inlineOnlyPreservingWhitespace)
            )

            let mergedStruck = Self.struckRuns(in: parsed)
            #expect(mergedStruck == item.expected.struck, "struck mismatch for \(item.name)")
            #expect(String(parsed.characters) == item.expected.text, "text mismatch for \(item.name)")
        }
    }

    @Test func fencedCodeBlocksIncludingBlockquotesAndListsStayVerbatim() {
        let backtick = "Before ~1~2\n```swift\nlet range = ~14~16\n```\nAfter ~3~4"
        #expect(SingleTildeEscape.apply(backtick) == "Before \\~1\\~2\n```swift\nlet range = ~14~16\n```\nAfter \\~3\\~4")

        let tildeFence = "~~~md\n~14~16 ms\n~~~\n~14~16 ms"
        #expect(SingleTildeEscape.apply(tildeFence) == "~~~md\n~14~16 ms\n~~~\n\\~14\\~16 ms")

        let quoted = "> ```\n> ~14~16 ms\n> ```\n> ~5~7 ms"
        #expect(SingleTildeEscape.apply(quoted) == "> ```\n> ~14~16 ms\n> ```\n> \\~5\\~7 ms")

        let listed = "1. Steps:\n\n    ```sh\n    cd ~/notes\n    ```\n\n~14~16 ms"
        #expect(SingleTildeEscape.apply(listed) == "1. Steps:\n\n    ```sh\n    cd ~/notes\n    ```\n\n\\~14\\~16 ms")
    }

    @Test func indentedCodeStaysVerbatimWhileParagraphContinuationEscapes() {
        let indentedCode = "Intro\n\n    ~/notes/a.md ~1~2"
        #expect(SingleTildeEscape.apply(indentedCode) == indentedCode)

        let continuation = "Intro\n    ~1~2 ms"
        #expect(SingleTildeEscape.apply(continuation) == "Intro\n    \\~1\\~2 ms")
    }

    @Test func inlineCodeAndMathSpansStayVerbatim() {
        let multiBacktick = "Use `` `~14~16` `` and ~14~16 ms"
        #expect(SingleTildeEscape.apply(multiBacktick) == "Use `` `~14~16` `` and \\~14\\~16 ms")

        let displayMath = "$$\na ~ b ~ c\n$$\n~1~2"
        #expect(SingleTildeEscape.apply(displayMath) == "$$\na ~ b ~ c\n$$\n\\~1\\~2")

        let bracketMath = "\\[\na ~ b\n\\]\n~1~2"
        #expect(SingleTildeEscape.apply(bracketMath) == "\\[\na ~ b\n\\]\n\\~1\\~2")

        let singleLineMath = "$$a ~ b$$"
        #expect(SingleTildeEscape.apply(singleLineMath) == singleLineMath)

        let inlineMath = "Value $a ~ b$ and \\(c ~ d\\) and ~1~2"
        #expect(SingleTildeEscape.apply(inlineMath) == "Value $a ~ b$ and \\(c ~ d\\) and \\~1\\~2")
    }

    @Test func urlsAutolinksHtmlAndLinkDefinitionsStayIntact() {
        let bareURL = "See https://example.com/~user/a~b for ~14~16 ms"
        #expect(SingleTildeEscape.apply(bareURL) == "See https://example.com/~user/a~b for \\~14\\~16 ms")

        let autolink = "See <https://example.com/~user/a~b> and ~14~16 ms"
        #expect(SingleTildeEscape.apply(autolink) == "See <https://example.com/~user/a~b> and \\~14\\~16 ms")

        let html = "<!-- ~hidden~ --> <a href=\"https://example.com/~u\">~14~16</a> and <15~18>"
        #expect(SingleTildeEscape.apply(html) == "<!-- ~hidden~ --> <a href=\"https://example.com/~u\">\\~14\\~16</a> and <15\\~18>")

        let linkDef = "[ref]: https://example.com/~user \"~title~\"\nUse [~ref~][ref] and [Note]: Remaining ~14~16 ms gap"
        #expect(SingleTildeEscape.apply(linkDef) == "[ref]: https://example.com/~user \"~title~\"\nUse [\\~ref\\~][ref] and [Note]: Remaining \\~14\\~16 ms gap")
    }

    @Test func linksWithNestedParensPreserveDestinationAndEscapeLabel() {
        let md = "See [~14~16 ms](https://example.com/~u_(1)/a~b) here"
        #expect(SingleTildeEscape.apply(md) == "See [\\~14\\~16 ms](https://example.com/~u_(1)/a~b) here")
    }

    @Test func pathMarkdownAndCodeCopyMarkdownOrderWorks() {
        let raw = "Files ~/notes/a.md and ~/notes/b.md"
        let paths = PathMarkdown(raw)
        #expect(paths.paths == ["~/notes/a.md", "~/notes/b.md"])
        let linked = paths.linked { _ in true }.markdown
        let escaped = SingleTildeEscape.apply(linked)
        #expect(escaped.contains("[\\~/notes/a.md](persona-path:"))
        #expect(escaped.contains("[\\~/notes/b.md](persona-path:"))

        let codeInput = "Code `~14~16` and ~14~16"
        let codeLinked = CodeCopyMarkdown.linked(codeInput)
        #expect(SingleTildeEscape.apply(codeLinked).hasPrefix("Code [`~14~16`](persona-copy:"))
        #expect(SingleTildeEscape.apply(codeLinked).hasSuffix(" and \\~14\\~16"))
    }

    @Test func crlfAndTableCellsPreserveStructure() {
        let crlf = "a ~1~2\r\n```\r\n~3~4\r\n```\r\n"
        #expect(Array(SingleTildeEscape.apply(crlf).utf8) == Array("a \\~1\\~2\r\n```\r\n~3~4\r\n```\r\n".utf8))

        let table = "| Metric | ~14~16 ms |"
        #expect(SingleTildeEscape.apply(table) == "| Metric | \\~14\\~16 ms |")
    }

    private static func struckRuns(in parsed: AttributedString) -> [String] {
        var result: [String] = []
        var active = ""
        for run in parsed.runs {
            let isStruck = run.inlinePresentationIntent?.contains(.strikethrough) == true
            if isStruck {
                active += String(parsed[run.range].characters)
            } else if !active.isEmpty {
                result.append(active)
                active = ""
            }
        }
        if !active.isEmpty { result.append(active) }
        return result
    }
}
