import Testing
import UIKit
import UniformTypeIdentifiers
@testable import Persona

@MainActor struct MessageMenuCopyTests {
    @Test func copyingAReplyOffersTheOriginalMarkdownAndFormattedHTML() throws {
        let board = UIPasteboard.withUniqueName()
        defer { UIPasteboard.remove(withName: board.name) }
        let menu = MessageMenu()
        defer { menu.clearCopyToast() }
        let markdown = """
        ## Agenda

        3. **Review** `draft` & confirm
           - See [notes](https://example.com/notes)
        """

        menu.copy(markdown, to: board)

        #expect(board.numberOfItems == 1)
        #expect(board.string == markdown)
        let data = try #require(board.data(forPasteboardType: UTType.html.identifier))
        let html = try #require(String(data: data, encoding: .utf8))
        #expect(html.contains("<h2>Agenda</h2>"))
        #expect(html.contains("<ol start=\"3\">"))
        #expect(html.contains("<ul>"))
        #expect(html.contains("<strong>Review</strong> <code>draft</code> &amp; confirm"))
        #expect(html.contains("<a href=\"https://example.com/notes\">notes</a>"))
    }

    @Test func copyingAQuoteKeepsItsStructureAndSafeLinkDestination() throws {
        let board = UIPasteboard.withUniqueName()
        defer { UIPasteboard.remove(withName: board.name) }
        let menu = MessageMenu()
        defer { menu.clearCopyToast() }
        let markdown = """
        > 4. **Review** [notes](https://example.com/notes?page=2&sig=temporary)
        >    - ![Preview](https://example.com/preview.png)
        >    - [Private action](app-action:sample)

        <iframe src="https://example.com/preview"></iframe>
        """

        menu.copy(markdown, to: board)

        #expect(board.string == markdown)
        let data = try #require(board.data(forPasteboardType: UTType.html.identifier))
        let html = try #require(String(data: data, encoding: .utf8))
        #expect(html.contains("<blockquote>"))
        #expect(html.contains("<ol start=\"4\">"))
        #expect(html.contains("<ul>"))
        #expect(html.contains("<a href=\"https://example.com/notes?page=2\">notes</a>"))
        #expect(html.contains("Preview"))
        #expect(html.contains("Private action"))
        #expect(!html.contains("sig=temporary"))
        #expect(!html.contains("app-action:"))
        #expect(!html.contains("<img"))
        #expect(!html.contains("<iframe"))
    }

    @Test func copyingSelectedQuoteWordsKeepsExactTextAndAnRTFLink() throws {
        let board = UIPasteboard.withUniqueName()
        defer { UIPasteboard.remove(withName: board.name) }
        let menu = MessageMenu()
        defer { menu.clearCopyToast() }
        let look = ReplyText.Look(.reply(quiet: false), traits: UITraitCollection(preferredContentSizeCategory: .large))
        let words = ReplyText.attributed("> **Review** `draft` and [notes](https://example.com/notes)", look: look, width: 360)

        menu.copySelection(ReplyText.clear(words), to: board)

        #expect(board.numberOfItems == 1)
        #expect(board.string == "Review draft and notes")
        let data = try #require(board.data(forPasteboardType: UTType.rtf.identifier))
        let pasted = try NSAttributedString(data: data, options: [.documentType: NSAttributedString.DocumentType.rtf], documentAttributes: nil)
        let range = (pasted.string as NSString).range(of: "notes")
        try #require(range.location != NSNotFound)
        let link = pasted.attribute(.link, at: range.location, effectiveRange: nil)
        #expect(((link as? URL)?.absoluteString ?? link as? String) == "https://example.com/notes")
    }

    @Test(arguments: ["  git status", "flowchart TD\n  A --> B"])
    func copyingCodeOrDiagramSourceReplacesBothFormatsWithPlainText(_ source: String) {
        let board = UIPasteboard.withUniqueName()
        defer { UIPasteboard.remove(withName: board.name) }
        let menu = MessageMenu()
        defer { menu.clearCopyToast() }

        menu.copy("**Rich reply**", to: board)
        CodeCopy.copy(source + "\n", said: "Copied", to: board)

        #expect(board.string == source)
        #expect(!board.types.contains(UTType.html.identifier))
        #expect(!board.types.contains(UTType.rtf.identifier))
    }

    @Test func copyingAnUnformattedMessageKeepsItsLiteralText() {
        let board = UIPasteboard.withUniqueName()
        defer { UIPasteboard.remove(withName: board.name) }
        let menu = MessageMenu()
        defer { menu.clearCopyToast() }
        let text = "**Use this file literally**\n__init__.py"

        menu.copy("## Rich reply", to: board)
        menu.copy(text, asMarkdown: false, to: board)

        #expect(board.string == text)
        #expect(!board.types.contains(UTType.html.identifier))
        #expect(!board.types.contains(UTType.rtf.identifier))
    }

    @Test func copyingPickedMessagesFormatsRepliesAndKeepsUserTextLiteral() throws {
        let board = UIPasteboard.withUniqueName()
        defer { UIPasteboard.remove(withName: board.name) }
        let messages = [
            ExportMessage(id: "user", role: .user, author: "Reader", text: "Use **literally**", time: nil),
            ExportMessage(id: "reply", role: .agent, author: "Assistant", text: "## Summary\n\n- **Done**", time: nil),
        ]

        ExportText.copyToClipboard(messages, to: board)

        #expect(board.string == ExportText.copy(messages))
        let data = try #require(board.data(forPasteboardType: UTType.html.identifier))
        let html = try #require(String(data: data, encoding: .utf8))
        #expect(html.contains("<p>Use **literally**</p>"))
        #expect(html.contains("<h2>Summary</h2>"))
        #expect(html.contains("<li><strong>Done</strong></li>"))
    }

    @Test func copyingWritesTheTextAndReplacesTheConfirmation() throws {
        let board = UIPasteboard.withUniqueName()
        defer { UIPasteboard.remove(withName: board.name) }
        let menu = MessageMenu()
        defer { menu.clearCopyToast() }

        menu.copy("A sample reply.", to: board)
        #expect(board.string == "A sample reply.")
        let first = try #require(menu.copyToast)
        #expect(first.message == String(localized: "Copied to clipboard"))
        #expect(first.style == .success)
        #expect(ToastCapsule.shown(first) == .milliseconds(1_200))

        menu.copy("sample", to: board)
        #expect(board.string == "sample")
        let second = try #require(menu.copyToast)
        #expect(second.id != first.id)

        menu.clearCopyToast()
        #expect(menu.copyToast == nil)
    }
}
