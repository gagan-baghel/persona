import Foundation
import Testing
@testable import Persona
import PersonaWire

/// Personal agents' Gemini providers and attachment blocks (#31778): the same names, marks and rules as the web's
/// (web/src/lib/agents.test.ts "attachment blocks").
@MainActor struct PersonalAgentAttachmentTests {
    private func block(_ json: String) throws -> PersonalAgentBlock {
        try JSON.decoder.decode(PersonalAgentBlock.self, from: Data(json.utf8))
    }

    @Test func geminiProvidersAreNamedAndMarked() {
        #expect(PersonalAgentArrange.providerLabel("gemini_app") == "Gemini for Mac")
        #expect(PersonalAgentArrange.providerLabel("gemini_tasks") == "Gemini")
        #expect(PersonalAgentArrange.providerBrand("gemini_app") == Theme.Brand.gemini)
        #expect(PersonalAgentArrange.providerBrand("gemini_tasks") == Theme.Brand.gemini)
        #expect(PersonalAgentArrange.providerBrand("claude_duet") == Theme.Brand.claude)
        for other in ["grok_bot", "dots", "muse", "cue", "some_new_bot", ""] {
            #expect(PersonalAgentArrange.providerBrand(other) == nil)
        }
    }

    @Test func safeImageKeepsItsAddress() throws {
        let b = try block(#"{"type":"attachment","kind":"image","name":"Generated image 1","url":"https://example.com/i/1.png"}"#)
        #expect(b.kind == "image" && b.url == "https://example.com/i/1.png")
        #expect(PersonalAgentAttachment(b) == PersonalAgentAttachment(name: "Generated image 1", isImage: true, url: "https://example.com/i/1.png"))
        let named = try block(#"{"type":"attachment","kind":"image/png","url":"https://example.com/a/cat%20photo.png?x=1"}"#)
        #expect(PersonalAgentAttachment(named).name == "cat photo.png")
    }

    @Test func localFileShowsItsBaseNameOnly() throws {
        let b = try block(#"{"type":"attachment","kind":"image/png","name":"/Users/someone/Pictures/gemini/out-2.png"}"#)
        #expect(PersonalAgentAttachment(b) == PersonalAgentAttachment(name: "out-2.png", isImage: true, url: nil))
        let windows = try block(#"{"type":"attachment","kind":"file","name":"C:\\Users\\someone\\report.pdf"}"#)
        #expect(PersonalAgentAttachment(windows) == PersonalAgentAttachment(name: "report.pdf", isImage: false, url: nil))
        #expect(PersonalAgentAttachment(try block(#"{"type":"attachment"}"#)) == PersonalAgentAttachment(name: "", isImage: false, url: nil))
    }

    @Test func onlyHTTPSIsEverUsed() {
        for bad in ["javascript:alert(1)", "JAVASCRIPT:alert(1)", "data:image/png;base64,AAAA", "file:///etc/passwd", "http://example.com/a.png",
                    "//example.com/a.png", "/api/v1/x", "https://user:pw@example.com/a.png", "https://", "", nil] as [String?] {
            #expect(PersonalAgentAttachment.safeURL(bad) == nil, "\(bad ?? "nil")")
        }
        #expect(PersonalAgentAttachment.safeURL(" https://example.com/x.png ") == "https://example.com/x.png")
    }

    @Test func kindsAndNamesAreReadDefensively() {
        #expect(["image", "IMAGE", " image/jpeg ", "image/webp"].allSatisfy { PersonalAgentAttachment.isImageKind($0) })
        #expect(![nil, "", "imagery", "application/pdf", "file"].contains { PersonalAgentAttachment.isImageKind($0) })
        #expect(PersonalAgentAttachment.displayName("a\u{0}b\nc.png", url: nil) == "abc.png")
        #expect(PersonalAgentAttachment.displayName(String(repeating: "x", count: 300), url: nil).count == 200)
        #expect(PersonalAgentAttachment.displayName("", url: "https://example.com/p/%E5%9B%BE.png") == "图.png") // i18n-ignore
    }
}
