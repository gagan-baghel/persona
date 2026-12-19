import Foundation
import Testing
@testable import PersonaWire

struct ExtensionConversationTests {
    private func http(_ json: String) throws -> ExtensionActionResult {
        try JSONDecoder().decode(ExtensionPageActionResult.self, from: Data(json.utf8)).result
    }

    private func stream(_ json: String) throws -> ExtensionUIStreamActionResult {
        let data = Data(json.utf8)
        try ExtensionStreamSchema.check(.parse(data), definition: "UIStreamActionResult")
        return try JSONDecoder().decode(ExtensionUIStreamActionResult.self, from: data)
    }

    @Test func optionalFieldsAndBoundsAgreeAcrossChannels() throws {
        let scope = "1" + String(repeating: "-", count: 31)
        let hex = String(repeating: "af", count: 32)
        let minimal = #"{"conversation":{"scope":"a","object_ref":"obj_0a9f"}}"#
        let intent = ExtensionConversationIntent(scope: .init("a"), objectRef: .init("obj_0a9f"))
        #expect(try http(minimal).conversation == intent)
        #expect(try stream(minimal).conversation == intent)
        for mode in ExtensionWorkspacePresentation.all {
            let json = #"{"toast":"OK","conversation":{"scope":"\#(scope)","object_ref":"obj_\#(hex)","context_ref":"ctx_\#(hex)","prompt_id":"a_b-0","presentation":"\#(mode.rawValue)"}}"#
            let expected = ExtensionConversationIntent(scope: .init(scope), objectRef: .init("obj_" + hex),
                contextRef: .init("ctx_" + hex), promptId: .init("a_b-0"), presentation: mode)
            #expect(try http(json).conversation == expected)
            #expect(try stream(json).conversation == expected)
        }
        #expect(try http(#"{"pop":true}"#).pop == true)
        #expect(try stream(#"{"open_url":"https://example.invalid"}"#).conversation == nil)
    }

    @Test func httpIgnoresUnknownIntentFieldsOfAnyType() throws {
        let json = #"""
        {"conversation":{"scope":"note","object_ref":"obj_abcd","presentation":"sheet",
          "revision":2,"send":true,"tags":["one",2],"metadata":{"nested":false},
          "session":"ignored","extra":null}}
        """#
        let expected = ExtensionConversationIntent(scope: .init("note"), objectRef: .init("obj_abcd"), presentation: .sheet)
        #expect(try http(json).conversation == expected)
        // The private stream still checks the complete envelope against its closed schema.
        #expect(throws: (any Error).self) { try stream(json) }
    }

    @Test func invalidFieldsAndConflictingNavigationRejectTheEntireEffect() {
        let valid = #""scope":"note","object_ref":"obj_abcd""#
        let tooLong = String(repeating: "a", count: 65)
        var payloads = ["null", "[]", "false", "{}", #"{"scope":"note"}"#, #"{"object_ref":"obj_abcd"}"#]
        for scope in ["", "A", "_a", "-q", "a.b", "a\\n", String(tooLong.prefix(33))] {
            payloads.append(#"{"scope":"\#(scope)","object_ref":"obj_abcd"}"#)
        }
        for ref in ["obj_abc", "obj_ABCD", "obj_abcz", "ctx_1234", "obj_" + tooLong, "obj_1234\\n"] {
            payloads.append(#"{"scope":"a","object_ref":"\#(ref)"}"#)
        }
        for field in [#""scope":false,"object_ref":"obj_abcd""#, #""scope":"a","object_ref":1234"#] {
            payloads.append("{\(field)}")
        }
        for extra in [#""context_ref":null"#, #""context_ref":[]"#,
                      #""context_ref":"ctx_ABC0""#, #""context_ref":"ctx_\#(tooLong)""#, #""context_ref":"ctx_12""#,
                      #""prompt_id":"Bad""#, #""prompt_id":1"#, #""prompt_id":"\#(tooLong)""#, #""prompt_id":null"#,
                      #""presentation":"fullscreen""#, #""presentation":null"#, #""presentation":false"#] {
            payloads.append("{\(valid),\(extra)}")
        }
        var results = payloads.map { #"{"conversation":\#($0)}"# }
        for conflict in [#""open_url":"""#, #""push":{"ui":"other","state":""}"#, #""pop":false"#, #""pop":true"#, #""push":null"#] {
            results.append(#"{"conversation":{\#(valid)},\#(conflict)}"#)
        }
        for result in results {
            #expect(throws: (any Error).self, "\(result)") { try http(result) }
            #expect(throws: (any Error).self, "\(result)") { try stream(result) }
        }
    }

    @Test func trailingDollarAnchorCountsPrecedingBackslashes() {
        #expect(ExtensionStreamSchema.hasUnescapedTrailingDollar("$"))
        #expect(ExtensionStreamSchema.hasUnescapedTrailingDollar("^[a-z]+$"))
        #expect(!ExtensionStreamSchema.hasUnescapedTrailingDollar(#"\$"#))
        #expect(!ExtensionStreamSchema.hasUnescapedTrailingDollar(#"^[a-z]+\$"#))
        #expect(ExtensionStreamSchema.hasUnescapedTrailingDollar(#"^[a-z]+\\$"#))
        #expect(!ExtensionStreamSchema.hasUnescapedTrailingDollar(#"^[a-z]+\\\$"#))
        #expect(ExtensionStreamSchema.hasUnescapedTrailingDollar(#"^[a-z]+\\\\$"#))
        #expect(!ExtensionStreamSchema.hasUnescapedTrailingDollar("^[a-z]+"))
        #expect(!ExtensionStreamSchema.hasUnescapedTrailingDollar(#"\"#))

        // Unescaped trailing $ rejects trailing newlines per JSON Schema.
        #expect(ExtensionStreamSchema.matchesPattern("abc", pattern: "^[a-z]+$"))
        #expect(!ExtensionStreamSchema.matchesPattern("abc\n", pattern: "^[a-z]+$"))

        // Escaped trailing \$ matches a literal dollar sign, not an end-of-string anchor.
        #expect(ExtensionStreamSchema.matchesPattern("abc$", pattern: #"^[a-z]+\$"#))
        #expect(ExtensionStreamSchema.matchesPattern("abc$\n", pattern: #"^[a-z]+\$"#))
        #expect(!ExtensionStreamSchema.matchesPattern("abc", pattern: #"^[a-z]+\$"#))

        // Even backslashes before $ escape the backslash, leaving $ as an end-of-string anchor.
        #expect(ExtensionStreamSchema.matchesPattern(#"abc\"#, pattern: #"^[a-z]+\\$"#))
        #expect(!ExtensionStreamSchema.matchesPattern("abc\\\n", pattern: #"^[a-z]+\\$"#))

        // Odd backslashes (\\\$) match literal backslash + literal dollar sign.
        #expect(ExtensionStreamSchema.matchesPattern(#"abc\$\#( "\n" )"#, pattern: #"^[a-z]+\\\$"#))
    }
}
