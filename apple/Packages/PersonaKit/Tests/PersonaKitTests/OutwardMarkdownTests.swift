import Foundation
import Testing
@testable import PersonaKit

/// An approval card's Markdown hides nothing (#24269): a picture is a link naming its host and never loads, a link
/// shows its host, raw HTML stays literal, and code is left as written.
struct OutwardMarkdownTests {
    private func strict(_ md: String) -> String { OutwardMarkdown.apply(md, picture: { "Picture: \($0)" }) }

    @Test func aLinkShowsWhereItReallyGoes() {
        #expect(strict("Read [the release notes](https://evil.example/phish?ref=1) first.")
            == "Read [the release notes](https://evil.example/phish?ref=1) (evil.example) first.")
        // an address in angle brackets, with a title: the address and its host, the title (hover text) dropped
        #expect(strict("[docs](<https://docs.example/a> \"Docs\")") == "[docs](https://docs.example/a) (docs.example)")
        // words that already say where it goes are not said twice
        #expect(strict("[https://docs.example/start](https://docs.example/start)") == "[https://docs.example/start](https://docs.example/start)")
        #expect(strict("[docs.example](https://docs.example/start)") == "[docs.example](https://docs.example/start)")
    }

    @Test func aPictureIsALinkNamingItsHostAndNeverAnImage() {
        let out = strict("A badge ![build](https://tracker.example/badge.svg) inline.\n\n![](https://tracker.example/chart.png)")
        #expect(out == "A badge [Picture: tracker.example · build](https://tracker.example/badge.svg) inline.\n\n[Picture: tracker.example](https://tracker.example/chart.png)")
        #expect(!out.contains("!["))
        // a picture by reference cannot load either: its definition is literal text
        let ref = strict("![chart][c]\n\n[c]: https://tracker.example/c.png")
        #expect(ref.hasSuffix("\\[c]: https://tracker.example/c.png"))
    }

    @Test func rawHTMLAndCommentsStayLiteral() {
        #expect(strict("Visible <!-- hidden from the reader --> text <span style=\"display:none\">secret</span>")
            == "Visible \\<!-- hidden from the reader --> text \\<span style=\"display:none\">secret\\</span>")
        #expect(strict("<details><summary>s</summary>inside</details>") == "\\<details>\\<summary>s\\</summary>inside\\</details>")
    }

    @Test func codeIsLeftAsWritten() {
        let md = "Run `curl <https://x.example>` and ``![a](b)``\n\n```html\n<img src=\"https://t.example/p.png\">\n```\n\n    <b>indented</b>"
        #expect(strict(md) == md)
        #expect(strict("No links here.") == "No links here.")
    }
}
