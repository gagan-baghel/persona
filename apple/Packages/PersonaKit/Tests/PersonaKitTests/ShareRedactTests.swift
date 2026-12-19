import Foundation
import PersonaKit
import Testing

struct ShareRedactTests {
    // Use synthetic credentials and reserved example addresses.
    private static let apiKey = "sk-" + String(repeating: "SampleAlpha1234", count: 2)
    private static let jwt = ["eyJhbGciOiJub25lIn0", "eyJzdWIiOiJzYW1wbGUifQ", "fake-signature"].joined(separator: ".")
    private static let email = "sample+tag@example.test"
    private static let ip = [198, 51, 100, 24].map(String.init).joined(separator: ".")
    private static let phone = "138" + "0013" + "8000"

    private static let apiKeyExamples: [(String, String)] = [
        (apiKey, "sk-••••"),
        ("ghp_" + String(repeating: "x1", count: 18), "<token>"),
        ("gho_" + String(repeating: "x2", count: 18), "<token>"),
        ("github_pat_" + String(repeating: "x3", count: 20), "<token>"),
        ("AKIA" + String(repeating: "X4", count: 8), "<token>"),
        ("xoxb-" + "1200-4800-fakeToken", "<token>"),
        ("AIza" + String(repeating: "x", count: 35), "<token>"),
        ("A8brFf0Kw2XsD1Le" + "G4HpJ7LmN5QuT6Yz", "<token>"),
    ]

    @Test(arguments: apiKeyExamples) func apiKeys(value: String, replacement: String) throws {
        let source = "Use (\(value))."
        let result = try ShareRedact.analyze(source)
        let match = try #require(result.matches.first)
        #expect(result.matches.count == 1)
        #expect(match.category == .secrets)
        #expect(match.utf16Range == 5..<(5 + value.utf16.count))
        #expect(try ShareRedact.redactPlainText(source) == "Use (\(replacement)).")
    }

    private static let credentialExamples: [(String, String)] = [
        ("Authorization: Bearer " + jwt, "Authorization: Bearer ••••"),
        ("Bearer opaque-value-123.", "Bearer ••••."),
        ("Basic " + "c2FtcGxlOnBhc3M=", "Basic ••••"),
        ("Token demo-value", "Token ••••"),
        (jwt, "••••"),
        ("\"api_key\": \"" + apiKey + "\"", "\"api_key\": \"••••\""),
        (#"password: "quoted \"sample\" phrase""#, #"password: "••••""#),
        ("access_token=stub-value", "access_token=••••"),
        ("passwd='two words'", "passwd='••••'"),
        ("pwd=short; status=ok", "pwd=••••; status=ok"),
        ("client_secret = example", "client_secret = ••••"),
        ("DATABASE_PASSWORD=\"sample passphrase\"", "DATABASE_PASSWORD=\"••••\""),
        ("cookie=session-value", "cookie=••••"),
        ("Cookie: sid=demo; login=another", "Cookie: ••••"),
        ("Authorization: Basic alphavalue", "Authorization: Basic ••••"),
        ("postgresql://sample-user:sample-value@example.test/db", "postgresql://••••@example.test/db"),
        ("redis://:sample-value@example.test", "redis://••••@example.test"),
    ]

    @Test(arguments: credentialExamples) func credentialSyntax(source: String, expected: String) throws {
        let result = try ShareRedact.analyze(source)
        #expect(result.matches.map(\.category) == [.secrets])
        #expect(result.summary.totalByCategory[.secrets] == 1)
        #expect(try ShareRedact.redactPlainText(source) == expected)
    }

    @Test func masksTheWholePrivateKeyBlock() throws {
        let key = ["-----BEGIN OPENSSH PRIVATE KEY-----", "c3ludGhldGljLWZpeHR1cmU=", "-----END OPENSSH PRIVATE KEY-----"]
            .joined(separator: "\n")
        let source = "Before\n\(key)\nAfter"
        let result = try ShareRedact.analyze(source)
        let match = try #require(result.matches.first)
        #expect(result.matches.count == 1)
        #expect(match.category == .secrets)
        #expect(source[match.range] == key)
        #expect(try ShareRedact.redactPlainText(source) == "Before\n••••\nAfter")
    }

    @Test func masksSensitiveQueryValuesAsCredentials() throws {
        let source = "https://example.test/?token=abc&limit=10&token=def&%73ig=秘密&auth=#password=fragment /view?ticket=ghi"
        let result = try ShareRedact.analyze(source, options: .init(enabledCategories: [.secrets]))
        #expect(result.matches.map(\.category) == Array(repeating: .secrets, count: 4))
        #expect(result.matches.map { String(source[$0.range]) } == ["abc", "def", "秘密", "ghi"])
        let expected = "https://example.test/?token=••••&limit=10&token=••••&%73ig=••••&auth=#password=fragment /view?ticket=••••"
        #expect(try ShareRedact.redactPlainText(source, options: .init(enabledCategories: [.secrets])) == expected)
        #expect(try ShareRedact.redactPlainText(source, options: .init(enabledCategories: [.networkPaths])) == source)
    }

    // A hub's short-lived signature has the shape `v1.<claims>.<mac>`; these are synthetic.
    private static let signature = "v1." + "eyJwIjoiL2FwaS92MSJ9" + "." + "c2FtcGxlLW1hYy12YWx1ZQ"

    /// Hub links: the short-lived `sig` that replaced the device token in links, and the legacy `token`, are hidden on
    /// absolute links, on the web's relative `/file?…` and `/api/v1/…?…` links and on signed socket addresses. The rest
    /// of the link stays readable.
    private static let hubLinkExamples: [(String, String)] = [
        ("https://hub.example.com/api/v1/machines/m1/files/download?path=notes.txt&sig=" + signature,
         "https://hub.example.com/api/v1/machines/m1/files/download?path=notes.txt&sig=••••"),
        ("/file?machine=m1&path=report.pdf&download=1&sig=" + signature, "/file?machine=m1&path=report.pdf&download=1&sig=••••"),
        ("Open [the report](/file?machine=m1&path=report.pdf&sig=\(signature)) now",
         "Open [the report](/file?machine=m1&path=report.pdf&sig=••••) now"),
        ("/api/v1/sessions/s1/image?name=a.png&SIG=" + signature, "/api/v1/sessions/s1/image?name=a.png&SIG=••••"),
        ("wss://hub.example.com/api/v1/machines/m1/ports/5900/connect?pair=p1&sig=" + signature,
         "wss://hub.example.com/api/v1/machines/m1/ports/5900/connect?pair=p1&sig=••••"),
        ("https://hub.example.com/api/v1/ws?token=jd_sample&features=managers", "https://hub.example.com/api/v1/ws?token=••••&features=managers"),
        ("/file?path=a.pdf&token=jd_sample&sig=" + signature, "/file?path=a.pdf&token=••••&sig=••••"),
    ]

    @Test(arguments: hubLinkExamples) func hubLinkCredentials(source: String, expected: String) throws {
        let secretsOnly = ShareRedact.Options(enabledCategories: [.secrets])
        let result = try ShareRedact.analyze(source, options: secretsOnly)
        #expect(!result.matches.isEmpty)
        #expect(result.matches.allSatisfy { $0.category == .secrets })
        #expect(result.matches.allSatisfy { !source[$0.range].contains("=") && !source[$0.range].contains("&") },
                "only the values are hidden, never a key or the next parameter")
        #expect(try ShareRedact.redactPlainText(source, options: secretsOnly) == expected)
        #expect(try ShareRedact.redactPlainText(source) == expected, "the default options hide them too")
    }

    private static let personalInformationExamples: [(String, String)] = [
        (email, "[email]"),
        (phone, "[phone]"),
        ("+86 " + phone, "[phone]"),
        ("+1 (415) 555-0100", "[phone]"),
        ("+44 20 7946 0958", "[phone]"),
        ("+819012345678", "[phone]"),
        ("415-555-0100", "[phone]"),
        (["4111", "1111", "1111", "1111"].joined(separator: " "), "[card]"),
        (["110105", "19491231", "002X"].joined(), "[ID]"),
        (["123", "45", "6789"].joined(separator: "-"), "[ID]"),
    ]

    @Test(arguments: personalInformationExamples) func personalInformation(value: String, replacement: String) throws {
        let source = "Contact (\(value))."
        let result = try ShareRedact.analyze(source)
        #expect(result.matches.map(\.category) == [.pii])
        #expect(result.matches.map { String(source[$0.range]) } == [value])
        #expect(try ShareRedact.redactPlainText(source) == "Contact (\(replacement)).")
    }

    private static let networkExamples: [(String, String)] = [
        (ip, "[IP]"),
        ("[2001:db8::1]:443", "[IP]:443"),
        ("2001:db8:0:1:2:3:4:5", "[IP]"),
        ("fe80::1%eth0", "[IP]"),
        ("::ffff:" + ip, "[IP]"),
        ("[::]", "[IP]"),
        ("/Users/" + "sample-user/report.md", "~/report.md"),
        ("/home/" + "sample-user", "~"),
        ("/data00/home/" + "sample-user/notes", "~/notes"),
        (#"C:\Users\"# + #"Sample User\notes.txt"#, "~/notes.txt"),
        ("\"C:\\Users\\" + "Sample User\"", "\"~\""),
    ]

    @Test(arguments: networkExamples) func networkAndHomePaths(source: String, expected: String) throws {
        let result = try ShareRedact.analyze(source)
        #expect(result.matches.map(\.category) == [.networkPaths])
        #expect(result.summary.totalByCategory[.networkPaths] == 1)
        #expect(try ShareRedact.redactPlainText(source) == expected)
    }

    @Test func leavesOrdinaryTextAndMalformedIdentifiersVisible() throws {
        let source = [
            "v1.2.3 v2.1.0.5 99.302.1.1 1.2.3.4.example.test",
            "12:34:56 2001:db8::1::2 2001:db8:::1 std::vector ::before",
            "1700012345678 50138001380005 my\(Self.phone)suffix 4111 1111 1111 1112",
            "Some grouped numbers, 2026 1234 5670.",
            "Token distribution. Basic authentication. sk-short",
            "ssh://git@example.test/repos/example",
            "Supercalifragilisticexpialidocious OrdinaryLongDescriptiveMethod2026",
            "abcABC123abcABC123abcABC123abcABC123 https://example.test/docs/A8brFf0Kw2XsD1LeG4HpJ7LmN5QuT6Yz/",
        ].joined(separator: "\n")
        let result = try ShareRedact.analyze(source)
        #expect(result.matches.isEmpty)
        #expect(result.summary.total == 0)
        #expect(try ShareRedact.redactPlainText(source) == source)
    }

    @Test func customTermsAreLiteralCaseInsensitiveAndMayOverlapThemselves() throws {
        let source = "Use (A+B), (aaab), É and Plan-Alpha."
        let options = ShareRedact.Options(customTerms: [" ", "  (a+b)  ", "aa", "é", "PLAN-ALPHA", "(A+B)"])
        let result = try ShareRedact.analyze(source, options: options)
        #expect(result.matches.map { String(source[$0.range]) } == ["(A+B)", "aaa", "É", "Plan-Alpha"])
        #expect(result.summary.totalByCategory[.custom] == 4)
        #expect(try ShareRedact.redactPlainText(source, options: options) ==
                "Use [redacted], ([redacted]b), [redacted] and [redacted].")
    }

    @Test func coversCrossingAndNestedMatchesInPriorityOrder() throws {
        let source = "\(Self.apiKey) password=\(Self.email) /home/\(Self.email)/ access_token=\(Self.ip) abcdefg"
        let terms = ["samplealpha", "abc", "bcdef", "cde"]
        let result = try ShareRedact.analyze(source, options: .init(customTerms: terms))
        let reordered = try ShareRedact.analyze(source, options: .init(customTerms: terms.reversed()))
        #expect(result == reordered)
        #expect(result.matches.map(\.category) == [.custom, .secrets, .pii, .secrets, .custom])
        #expect(result.matches.map { String(source[$0.range]) } ==
                [Self.apiKey, Self.email, "/home/\(Self.email)/", Self.ip, "abcdef"])
        #expect(try ShareRedact.redactPlainText(source, options: .init(customTerms: terms)) ==
                "[redacted] password=•••• [email] access_token=•••• [redacted]g")
    }

    @Test func categoryCountsPersistAcrossModesAndToggles() throws {
        let source = "\(Self.email) password=\(Self.email) \(Self.ip) project-alias"
        var options = ShareRedact.Options(customTerms: ["project-alias"])
        let enabled = try ShareRedact.analyze(source, options: options)
        #expect(enabled.summary.totalByCategory == [.secrets: 1, .pii: 2, .networkPaths: 1, .custom: 1])
        #expect(enabled.summary.activeByCategory == [.secrets: 1, .pii: 1, .networkPaths: 1, .custom: 1])
        #expect(enabled.summary.total == 5)
        #expect(enabled.summary.active == 4)

        options.enabledCategories = [.pii]
        let filtered = try ShareRedact.analyze(source, options: options)
        #expect(filtered.summary.totalByCategory == enabled.summary.totalByCategory)
        #expect(filtered.summary.activeByCategory == [.secrets: 0, .pii: 2, .networkPaths: 0, .custom: 0])
        #expect(filtered.matches.first?.id == enabled.matches.first?.id)
        #expect(Set(filtered.matches.map(\.id)).count == 2)

        options.mode = .off
        let off = try ShareRedact.analyze(source, options: options)
        #expect(off.summary.totalByCategory == enabled.summary.totalByCategory)
        #expect(off.summary.active == 0)
        #expect(off.matches.isEmpty)
        #expect(off.slices(in: source) == [.text(source)])
        #expect(try ShareRedact.redactPlainText(source, options: options) == source)
    }

    @Test func slicesUseCharacterBoundariesAndPreserveExactUTF16Offsets() throws {
        let prefix = "👩🏿‍🔬メール"
        let accented = "e\u{301}"
        let suffix = "🇺🇳終"
        let source = prefix + Self.email + "|" + accented + suffix
        let options = ShareRedact.Options(mode: .solidMask, customTerms: ["e"])
        let emailSource = prefix + Self.email + suffix
        let emailResult = try ShareRedact.analyze(emailSource, options: .init(mode: .solidMask, enabledCategories: [.pii]))
        let emailMatch = try #require(emailResult.matches.first)
        #expect(emailResult.slices(in: emailSource) == [.text(prefix), .redacted(emailMatch), .text(suffix)])
        #expect(emailMatch.utf16Range == prefix.utf16.count..<(prefix.utf16.count + Self.email.utf16.count))

        let result = try ShareRedact.analyze(source, options: options)
        let accentMatch = try #require(result.matches.last)
        #expect(source[accentMatch.range] == accented)
        #expect(NSRange(accentMatch.range, in: source) == NSRange(accentMatch.utf16Range))
        #expect(result.slices(in: source).last == .text(suffix))
        #expect(result.matches.map { String(source[$0.range]) } == [Self.email, accented])
    }

    @Test func semanticAndVisualModesShareStableSpansAndCallerLabels() throws {
        let source = "\(Self.email), \(Self.email)"
        let options = ShareRedact.Options(placeholders: [.email: "[mail]"])
        let baseline = try ShareRedact.analyze(source, options: options)
        try #require(baseline.matches.count == 2)
        for mode in [ShareRedact.Mode.semantic, .solidMask, .mosaicMask] {
            var settings = options
            settings.mode = mode
            let result = try ShareRedact.analyze(source, options: settings)
            #expect(result.mode == mode)
            #expect(result.matches == baseline.matches)
            #expect(result.slices(in: source) ==
                    [.redacted(baseline.matches[0]), .text(", "), .redacted(baseline.matches[1])])
            #expect(try ShareRedact.redactPlainText(source, options: settings) == "[mail], [mail]")
        }
    }

    @Test func senderAnonymizationUsesRoleLabelsAndTrimsDisplayNames() {
        #expect(ShareRedact.anonymizeSender(role: .user, name: "Sample Name", anonymous: true) == "User")
        #expect(ShareRedact.anonymizeSender(role: .assistant, name: "Sample Assistant", anonymous: true) == "Persona")
        #expect(ShareRedact.anonymizeSender(role: .assistant, name: "Sample Assistant", anonymous: true,
                                           fallback: "Assistant") == "Assistant")
        #expect(ShareRedact.anonymizeSender(role: .user, name: "  Sample Name\n", anonymous: false) == "Sample Name")
        #expect(ShareRedact.anonymizeSender(role: .user, name: " \t", anonymous: false) == "User")
        #expect(ShareRedact.anonymizeSender(role: .assistant, anonymous: false) == "Persona")
    }

    @Test func handlesEmptyTextAndFindsAMatchNearTheEndOfALongTranscript() throws {
        let empty = try ShareRedact.analyze("", options: .init(customTerms: [""]))
        #expect(empty.matches.isEmpty)
        #expect(empty.slices(in: "").isEmpty)
        #expect(empty.summary.total == 0)
        let prefix = String(repeating: "Ordinary transcript line.\n", count: 2_000)
        #expect(try ShareRedact.redactPlainText(prefix + Self.email) == prefix + "[email]")
    }

    @Test func anExpiredScanNeverProducesPartialRedaction() {
        #expect(throws: ShareRedact.ScanError.deadlineExceeded) {
            try ShareRedact.analyze(Self.email, until: .now - .milliseconds(1))
        }
    }
}
