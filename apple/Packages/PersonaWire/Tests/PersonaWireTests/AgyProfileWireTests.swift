import Foundation
import Testing
@testable import PersonaWire

struct AgyProfileWireTests {
    private func data(_ s: String) -> Data { Data(s.utf8) }

    @Test func poolModeEncodesKnownValuesAndUnknownSurvives() throws {
        #expect(String(data: try JSONEncoder().encode(AgyPoolMode.explicit), encoding: .utf8) == "\"explicit\"")
        #expect(String(data: try JSONEncoder().encode(AgyPoolMode.autoFallback), encoding: .utf8) == "\"auto_fallback\"")
        #expect(String(data: try JSONEncoder().encode(AgyPoolMode.pooled), encoding: .utf8) == "\"pooled\"")

        #expect(try JSONDecoder().decode(AgyPoolMode.self, from: data("\"explicit\"")) == .explicit)
        #expect(try JSONDecoder().decode(AgyPoolMode.self, from: data("\"auto_fallback\"")) == .autoFallback)
        #expect(try JSONDecoder().decode(AgyPoolMode.self, from: data("\"pooled\"")) == .pooled)
        let future = try JSONDecoder().decode(AgyPoolMode.self, from: data("\"coming_next\""))
        if case .unknown("coming_next") = future { } else { Issue.record("expected .unknown(coming_next), got \(future)") }
    }

    @Test func crossAccountFlagMatchesServerDefinition() {
        #expect(!AgyPoolMode.explicit.crossAccount)
        #expect(AgyPoolMode.autoFallback.crossAccount)
        #expect(AgyPoolMode.pooled.crossAccount)
        #expect(!AgyPoolMode.unknown("x").crossAccount)
    }

    @Test func profilesListDecodesOlderAndNewerHubs() throws {
        let older = try JSONDecoder().decode(AgyProfilesList.self, from: data("""
        {"profiles":[{"id":"main","display_name":"Main Agy","launcher":"agy","unrelated":42}],
         "future_field":"ignored"}
        """))
        #expect(older.profiles.count == 1)
        #expect(older.profiles[0].title == "Main Agy")
        #expect(older.poolMode == nil)

        let newer = try JSONDecoder().decode(AgyProfilesList.self, from: data("""
        {"profiles":[{"id":"sandbox","display_name":"Sandbox",
          "enabled":true,"signed_in":true,"active_sessions":2,
          "isolation_mode":"file","pool_mode":"explicit",
          "gemini_5h":3.5,"claude_gpt_5h":1.2},
         {"id":"work","launcher":"agy@work","isolation_mode":"keychain"}],
         "pool_mode":"auto_fallback"}
        """))
        #expect(newer.poolMode == .autoFallback)
        let p = newer.profiles[0]
        #expect(p.enabled == true)
        #expect(p.signedIn == true)
        #expect(p.activeSessions == 2)
        #expect(p.isolationMode == "file")
        #expect(p.poolMode == .explicit)
        #expect(p.gemini5h == 3.5)
        #expect(p.claudeGPT5h == 1.2)
        #expect(newer.profiles[1].isolationMode == "keychain")
    }

    @Test func emptyListAndNoPoolModeDefaultsGracefully() throws {
        let empty = try JSONDecoder().decode(AgyProfilesList.self, from: data("{}"))
        #expect(empty.profiles.isEmpty)
        #expect(empty.poolMode == nil)

        let bare = try JSONDecoder().decode(AgyProfilesList.self, from: data("""
        {"profiles":[{"id":"p"}]}
        """))
        #expect(bare.profiles.first?.id == "p")
        #expect(bare.profiles.first?.title == "p")
    }

    @Test func patchBodyEncodesAndFlagsConfirmation() throws {
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys]

        let explicit = AgyProfilesPatchBody(poolMode: .explicit)
        let explicitJson = try encoder.encode(explicit)
        #expect(String(data: explicitJson, encoding: .utf8) == #"{"pool_mode":"explicit"}"#)
        #expect(!explicit.needsConfirmation())

        let risky = AgyProfilesPatchBody(poolMode: .autoFallback)
        #expect(risky.needsConfirmation())
        let pooledRisky = AgyProfilesPatchBody(poolMode: .pooled)
        #expect(pooledRisky.needsConfirmation())

        let withConfirm = AgyProfilesPatchBody(poolMode: .pooled, confirmNonIsolated: true)
        let json = try encoder.encode(withConfirm)
        #expect(String(data: json, encoding: .utf8) == #"{"confirm_non_isolated":true,"pool_mode":"pooled"}"#)
    }

    @Test func profileWritesKeepFalseAndOmitSchedulingFields() throws {
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys]
        let add = try encoder.encode(AgyProfileAddBody(id: "work", displayName: "Work"))
        #expect(String(decoding: add, as: UTF8.self) == #"{"display_name":"Work","id":"work"}"#)
        let minimal = try encoder.encode(AgyProfileAddBody(id: "work"))
        #expect(String(decoding: minimal, as: UTF8.self) == #"{"id":"work"}"#)
        let patch = AgyProfilesPatchBody(id: "work", displayName: "", enabled: false)
        #expect(!patch.needsConfirmation())
        let update = try encoder.encode(patch)
        #expect(String(decoding: update, as: UTF8.self) == #"{"display_name":"","enabled":false,"id":"work"}"#)
    }

    @Test func defaultHasNoIDAndZeroUsageIsDifferentFromMissing() throws {
        let response = try JSONDecoder().decode(AgyProfilesList.self, from: data("""
        {"profiles":[{"launcher":"agy","signed_in":true,"gemini_5h":0,"active_sessions":0},
          {"id":"work","launcher":"agy@work","duplicate_of":"agy","claude_gpt_5h":92.5,
           "login_command":"login work","headless_login_command":"login work --no-browser"}]}
        """))
        let first = try #require(response.profiles.first)
        #expect(first.id == nil && first.launcher == "agy")
        #expect(first.signedIn == true && first.activeSessions == 0)
        #expect(first.gemini5h == 0 && first.claudeGPT5h == nil)
        let other = try #require(response.profiles.last)
        #expect(other.duplicateOf == "agy" && other.claudeGPT5h == 92.5)
        #expect(other.loginCommand == "login work")
        #expect(other.headlessLoginCommand == "login work --no-browser")
    }
}
