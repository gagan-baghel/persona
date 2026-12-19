import Foundation
import Testing
@testable import Persona
import PersonaWire

/// `requested_model` (#26373) and the model a session's rows name (#27911): the same answer as the web's
/// `sessionDisplayModel` (web/src/lib/session-models.ts), so a session started with a model names it before its first reply.
struct SessionDisplayModelTests {
    private static func session(_ fields: String) throws -> Session {
        let json = #"{"machine_id":"m","session_id":"s","title":"t","cwd":"/w","status":"idle"\#(fields)}"#
        return try JSON.decoder.decode(Session.self, from: Data(json.utf8))
    }

    // MARK: Decoding

    @Test func decodesRequestedModel() throws {
        #expect(try Self.session(#","requested_model":"claude-opus-5-5""#).requestedModel == "claude-opus-5-5")
    }

    @Test func anEmptyRequestedModelStaysEmpty() throws {
        // "" is the launcher's default, not unknown.
        #expect(try Self.session(#","requested_model":"""#).requestedModel == "")
    }

    @Test func aMissingRequestedModelIsNil() throws {
        #expect(try Self.session("").requestedModel == nil)
        #expect(try Self.session(#","requested_model":null"#).requestedModel == nil)
    }

    @Test func anOddRequestedModelNeverDropsTheSession() throws {
        for odd in ["42", "true", #"{"model":"x"}"#, #"["x"]"#] {
            let s = try Self.session(#","model":"gpt-6.2","requested_model":\#(odd)"#)
            #expect(s.sessionID == "s")
            #expect(s.requestedModel == nil)
            #expect(s.model == "gpt-6.2")
        }
    }

    @Test func requestedModelSurvivesTheCache() throws {
        for value in ["claude-opus-5-5", ""] {
            let s = try Self.session(#","requested_model":"\#(value)""#)
            let again = try JSON.decoder.decode(Session.self, from: JSON.encoder.encode(s))
            #expect(again.requestedModel == value)
        }
        let none = try Self.session("")
        #expect(try JSON.decoder.decode(Session.self, from: JSON.encoder.encode(none)).requestedModel == nil)
    }

    // MARK: displayModel, as the web's sessionDisplayModel

    @Test func displayModelMatchesTheWeb() throws {
        // (model, requested_model) → what sessionDisplayModel returns; nil: the field is absent.
        let cases: [(model: String?, requested: String?, expected: String?)] = [
            (nil, "claude-opus-5-5", "claude-opus-5-5"), // started with a model, before its first reply
            ("", "claude-opus-5-5", "claude-opus-5-5"),
            ("gateway/opus-echo", "claude-opus-5-5", "claude-opus-5-5"), // the pick, never a gateway's echo (#26534)
            (nil, "", ""), // the launcher's default
            ("claude-sonnet-5-5", "", ""),
            ("claude-sonnet-5-5", nil, "claude-sonnet-5-5"), // an older node: what the replies name
            ("", nil, nil), // unknown
            (nil, nil, nil),
        ]
        for c in cases {
            var fields = ""
            if let m = c.model { fields += #","model":"\#(m)""# }
            if let r = c.requested { fields += #","requested_model":"\#(r)""# }
            #expect(try Self.session(fields).displayModel == c.expected, "model \(c.model ?? "-"), requested \(c.requested ?? "-")")
        }
    }

    // MARK: shownModel, what rows, tabs, cards and avatars name

    @Test func shownModelNamesTheRequestedModelBeforeTheFirstReply() throws {
        #expect(try Self.session(#","requested_model":"claude-opus-5-5""#).shownModel == "claude-opus-5-5")
        #expect(try Self.session(#","model":"","requested_model":"claude-opus-5-5""#).shownModel == "claude-opus-5-5")
    }

    @Test func shownModelPrefersThePickToTheRepliesModel() throws {
        #expect(try Self.session(#","model":"gateway/opus-echo","requested_model":"claude-opus-5-5""#).shownModel == "claude-opus-5-5")
    }

    @Test func theLauncherDefaultNamesWhatTheRepliesNameOrNothing() throws {
        #expect(try Self.session(#","requested_model":"""#).shownModel == nil)
        #expect(try Self.session(#","model":"","requested_model":"""#).shownModel == nil)
        #expect(try Self.session(#","model":"claude-sonnet-5-5","requested_model":"""#).shownModel == "claude-sonnet-5-5")
    }

    @Test func anOlderNodeKeepsTheRepliesModel() throws {
        #expect(try Self.session(#","model":"claude-sonnet-5-5""#).shownModel == "claude-sonnet-5-5")
        #expect(try Self.session(#","model":"""#).shownModel == nil)
        #expect(try Self.session("").shownModel == nil)
    }

    @Test func blankNamesNameNothing() throws {
        #expect(try Self.session(#","requested_model":"  ""#).shownModel == nil)
        #expect(try Self.session(#","model":" ","requested_model":" claude-opus-5-5 ""#).shownModel == "claude-opus-5-5")
    }

    @Test func aRowNamesTheRequestedModelThroughFmt() throws {
        let s = try Self.session(#","requested_model":"deepseek/v4.1-flash""#)
        #expect(Fmt.model(s.shownModel) == "v4.1-flash")
        let launcherDefault = try Self.session(#","requested_model":"""#)
        #expect(Fmt.model(launcherDefault.shownModel) == nil)
    }

    // MARK: The Agents row's model chip (AgentRowStyles)

    @Test func theRowsModelChipNamesTheRequestedModelBeforeTheFirstReply() throws {
        // The launcher is claude: before #27911 the chip fell back to it while the replies named no model.
        #expect(try Self.session(#","launcher":"claude","requested_model":"claude-fable-5-2""#).modelShortName == "claude-fable-5-2")
        #expect(try Self.session(#","launcher":"claude","model":"","requested_model":"claude-fable-5-2""#).modelShortName == "claude-fable-5-2")
    }

    @Test func theRowsModelChipFollowsShownModelsOrder() throws {
        // A gateway's echo in the replies never replaces the model asked for.
        let echoed = try Self.session(#","launcher":"claude","model":"gateway/claude-fable-5-2-routed","requested_model":"claude-fable-5-2""#)
        #expect(echoed.modelShortName == "claude-fable-5-2")
        #expect(echoed.modelShortName == echoed.shownModel)
        // The launcher's default: the replies' model once there is one, else the launcher.
        #expect(try Self.session(#","launcher":"claude","model":"claude-opus-5-5","requested_model":"""#).modelShortName == "claude-opus-5-5")
        #expect(try Self.session(#","launcher":"claude","requested_model":"""#).modelShortName == "claude")
        // An older node: the replies' model, else the launcher; nothing at all names nothing.
        #expect(try Self.session(#","launcher":"claude","model":"claude-sonnet-5-5""#).modelShortName == "claude-sonnet-5-5")
        #expect(try Self.session(#","launcher":" claude ""#).modelShortName == "claude")
        #expect(try Self.session("").modelShortName == "")
    }

    // MARK: The avatar

    @Test func anUnknownAgentsAvatarTakesTheRequestedModelsVendor() throws {
        // Before the first reply the only model known is the one asked for.
        let before = CodingAgentIdentity(try Self.session(#","agent":"my-cli","requested_model":"kimi-k2""#))
        #expect(before.brand == Theme.Brand.kimi)
        #expect(before.model == "kimi-k2")
        // A known Agent keeps its own mark whatever it runs (Principle 5).
        let claude = CodingAgentIdentity(try Self.session(#","agent":"claude","requested_model":"kimi-k2""#))
        #expect(claude.brand == Theme.Brand.claude)
    }
}
