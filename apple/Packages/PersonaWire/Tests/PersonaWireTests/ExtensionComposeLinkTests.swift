import Foundation
import Testing
import PersonaWire

struct ExtensionComposeLinkTests {
    private func text(_ raw: String) -> String? {
        ExtensionComposeLink.text(raw) { ["persona", "older"].contains($0?.lowercased() ?? "") }
    }

    @Test func readsBothOrdersAndSchemesAndPreservesDecodedText() {
        #expect(text("persona://compose?prompt=today&text=What%20happened%20today%3F") == "What happened today?")
        #expect(text("OLDER://COMPOSE/?text=+a%2Bb%26c%3Dd%23e%0A%20&pr%6Fmpt=one%2Dtwo") == " a+b&c=d#e\n ")
        #expect(text("persona://compose?prompt=note&text=%2520") == "%20")
    }

    @Test(arguments: [
        "https://compose?prompt=a&text=b",
        "persona:compose?prompt=a&text=b",
        "persona:/compose?prompt=a&text=b",
        "persona:///compose?prompt=a&text=b",
        "persona://composes?prompt=a&text=b",
        "persona://%63ompose?prompt=a&text=b",
        "persona://compose/path?prompt=a&text=b",
        "persona://compose//?prompt=a&text=b",
        "persona://compose/%2F?prompt=a&text=b",
        "persona://compose/%2e?prompt=a&text=b",
        "persona://user:pass@compose?prompt=a&text=b",
        "persona://user@compose?prompt=a&text=b",
        "persona://@compose?prompt=a&text=b",
        "persona://compose:443?prompt=a&text=b",
        "persona://compose:?prompt=a&text=b",
        "persona://compose?prompt=a&text=b#",
        "persona://compose?prompt=a&text=b#top",
        "persona://compose",
        "persona://compose?",
        "persona://compose?prompt=a",
        "persona://compose?text=b",
        "persona://compose?prompt&text=b",
        "persona://compose?prompt=a&text",
        "persona://compose?prompt=a&text=b&other=1",
        "persona://compose?prompt=a&text=b&%74ext=c",
        "persona://compose?prompt=a&prompt=b&text=c",
        "persona://compose?prompt=a&text=b&",
        "persona://compose?prompt=a&&text=b",
        "persona://compose?&prompt=a&text=b",
        "persona://compose?Prompt=a&text=b",
        "persona://compose?prompt=&text=b",
        "persona://compose?prompt=a&text=",
        "persona://compose?prompt=a+b&text=c",
        "persona://compose?prompt=a%09b&text=c",
        "persona://compose?prompt=a%C2%A0b&text=c",
        "persona://compose?prompt=a&text=+%20%0A%09%E3%80%80%C2%A0",
        "persona://compose?prompt=a&text=raw space",
        "persona://compose?prompt=a&text=%",
        "persona://compose?prompt=a&text=%zz",
        "persona://compose?prompt=%FF&text=b",
        "persona://compose?prompt=a&text=%C0%AF",
        "older://compose?prompt=a&text=b#",
    ]) func rejectsInvalidShape(_ raw: String) {
        #expect(text(raw) == nil)
    }

    @Test func countsUnicodeScalarsIncludingNonBMPAndCombiningMarks() throws {
        let emoji = "\u{1F680}"
        let combined = "a\u{301}"
        let prompt = String(repeating: emoji, count: 64)
        let draft = String(repeating: combined, count: 4_000)
        func link(prompt: String, draft: String) throws -> String {
            let id = try #require(prompt.addingPercentEncoding(withAllowedCharacters: .alphanumerics))
            let encoded = try #require(draft.addingPercentEncoding(withAllowedCharacters: .alphanumerics))
            return "persona://compose?prompt=\(id)&text=\(encoded)"
        }

        #expect(text(try link(prompt: prompt, draft: draft)) == draft)
        #expect(text(try link(prompt: prompt + emoji, draft: draft)) == nil)
        #expect(text(try link(prompt: prompt, draft: draft + "a")) == nil)
        let nonBMPDraft = String(repeating: emoji, count: 8_000)
        #expect(text(try link(prompt: "a", draft: nonBMPDraft)) == nonBMPDraft)
        #expect(text(try link(prompt: "a", draft: nonBMPDraft + emoji)) == nil)
    }
}
