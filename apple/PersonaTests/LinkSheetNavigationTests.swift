import Foundation
import Testing
import WebKit
@testable import Persona

struct LinkSheetNavigationTests {
    @Test func classifiesURLs() throws {
        let cases: [(String, LinkSheetNavigation.LinkKind)] = [
            ("http://example.com", .page),
            ("https://example.com", .page),
            ("HTTPS://example.com", .page),
            ("lark://open", .app),
            ("FeIsHu://open", .app),
            ("maps://?q=Cupertino", .app),
            ("mailto:me@example.com", .app),
            ("tel:5550100", .app),
            ("a+bc-de.1://example.com", .app),
            ("about:blank", .refused),
            ("data:text/plain,hello", .refused),
            ("blob:https://example.com/id", .refused),
            ("javascript:void(0)", .refused),
            ("file:///tmp/example.html", .refused),
            ("vbscript:example", .refused),
            ("persona://tab/inbox", .refused),
            ("\(LegacyNames.urlScheme)://tab/inbox", .refused),
            ("/relative/path", .refused),
        ]
        for (text, expected) in cases {
            let url = try #require(URL(string: text))
            #expect(LinkSheetNavigation.kind(for: url) == expected, "\(text)")
        }
    }

    @Test(arguments: ["", "1maps", "+maps", "map_s"])
    func refusesInvalidSchemes(_ scheme: String) {
        #expect(LinkSheetNavigation.kind(forScheme: scheme) == .refused)
    }

    @Test(arguments: [true, false])
    func downloadsWhenRequested(_ canHandleScheme: Bool) {
        #expect(LinkSheetNavigation.defaultPolicy(canHandleScheme: canHandleScheme, shouldPerformDownload: true) == .download)
    }

    @Test func allowsHandledSchemes() {
        #expect(LinkSheetNavigation.defaultPolicy(canHandleScheme: true, shouldPerformDownload: false) == .allow)
    }

    @Test func cancelsUnhandledSchemes() {
        #expect(LinkSheetNavigation.defaultPolicy(canHandleScheme: false, shouldPerformDownload: false) == .cancel)
    }

    @Test func requiresAPresentedPageForAppHandoff() {
        #expect(LinkSheetNavigation.appHandoff(isPresented: false, isMainFrame: true, isLinkActivated: true) == .ignore)
        #expect(LinkSheetNavigation.appHandoff(isPresented: false, isMainFrame: true, isLinkActivated: false) == .ignore)
    }

    @Test func opensActivatedLinksFromEitherFrame() {
        #expect(LinkSheetNavigation.appHandoff(isPresented: true, isMainFrame: true, isLinkActivated: true) == .open)
        #expect(LinkSheetNavigation.appHandoff(isPresented: true, isMainFrame: false, isLinkActivated: true) == .open)
    }

    @Test func asksBeforeOtherMainFrameNavigations() {
        #expect(LinkSheetNavigation.appHandoff(isPresented: true, isMainFrame: true, isLinkActivated: false) == .confirm)
    }

    @Test func ignoresOtherSubframeNavigations() {
        #expect(LinkSheetNavigation.appHandoff(isPresented: true, isMainFrame: false, isLinkActivated: false) == .ignore)
    }
}
