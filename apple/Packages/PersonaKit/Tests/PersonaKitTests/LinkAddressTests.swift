import Foundation
import Testing
@testable import PersonaKit

/// What a long press on a link shows (`LinkAddress`) and when its words claim another site (`LinkLookalike`).
struct LinkAddressTests {
    private func address(_ s: String) -> LinkAddress? { URL(string: s).flatMap(LinkAddress.init) }

    @Test func hostFirstHTTPSLeftOutHTTPShown() {
        let a = address("https://docs.example.com/guide/install?lang=zh-Hans&from=chat#macos")
        #expect(a?.scheme == "")
        #expect(a?.host == "docs.example.com")
        #expect(a?.rest == "/guide/install?lang=zh-Hans&from=chat#macos")
        #expect(address("http://example.com/a")?.scheme == "http://")
        #expect(address("https://Example.COM:8443/")?.host == "example.com:8443")
        #expect(address("https://example.com/")?.rest == "")
        #expect(address("https://example.com")?.rest == "")
    }

    @Test func userNameBeforeTheHostIsNotShown() {
        let a = address("https://example.com@other.example.net/login")
        #expect(a?.host == "other.example.net")
        #expect(a?.rest == "/login")
    }

    @Test func escapesDecodedUnlessTheyHideText() {
        #expect(address("https://example.com/%E6%96%87%E6%A1%A3?q=%E4%B8%AD")?.rest == "/文档?q=中")
        // A line break kept escaped: decoded, it would push the rest of the address out of sight.
        #expect(address("https://example.com/a%0Ab")?.rest == "/a%0Ab")
    }

    @Test func onlyWebLinks() {
        #expect(address("mailto:me@example.com") == nil)
        #expect(address("persona-path:/tmp/a") == nil)
        #expect(address("javascript:alert(1)") == nil)
    }

    private func mismatch(_ words: String, _ url: String) -> (String, String)? {
        LinkLookalike.mismatch(words: words, url: URL(string: url)!).map { ($0.said, $0.opens) }
    }

    @Test func wordsNamingAnotherSiteWarn() {
        let m = mismatch("example.com/account", "https://account-example.example.net/login?next=%2Fsettings")
        #expect(m?.0 == "example.com")
        #expect(m?.1 == "example.net")
        #expect(mismatch("https://www.example.com", "https://example.org/") != nil)
        #expect(mismatch("www.example.com", "https://example.org/") != nil)
        #expect(mismatch("example.com.cn", "https://example.cn/")?.0 == "example.com.cn")
    }

    @Test func sameSiteOrOrdinaryWordsDoNot() {
        #expect(mismatch("example.com", "https://docs.example.com/guide") == nil)
        #expect(mismatch("www.example.com/a", "https://example.com/b") == nil)
        #expect(mismatch("官方文档", "https://docs.example.com/") == nil)
        #expect(mismatch("the docs", "https://docs.example.com/") == nil)
        #expect(mismatch("这里", "https://example.net/") == nil)
        // File names in a coding chat are not addresses, though `.md` and `.py` are country codes.
        #expect(mismatch("README.md", "https://github.com/example/app/blob/main/README.md") == nil)
        #expect(mismatch("app.py", "https://github.com/example/app/blob/main/app.py") == nil)
        #expect(mismatch("v1.2", "https://example.com/releases") == nil)
        // The words are the address itself.
        #expect(mismatch("https://data.example.org/x.csv", "https://data.example.org/x.csv") == nil)
    }

    @Test func registrableSite() {
        #expect(LinkLookalike.site(of: "a.b.example.com") == "example.com")
        #expect(LinkLookalike.site(of: "www.example.co.uk") == "example.co.uk")
        #expect(LinkLookalike.site(of: "example.com.cn") == "example.com.cn")
        #expect(LinkLookalike.site(of: "example.com") == "example.com")
    }
}
