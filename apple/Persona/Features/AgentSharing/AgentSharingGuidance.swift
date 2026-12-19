import Foundation

/// Structured plain-language sharing prerequisites, errors, and hints aligned with Web (#26515, #26752).
/// Never uses internal terms ("enrolled", "verified owner", "primary hub", or "trusted administrator").
nonisolated struct AgentSharingGuidance: Equatable, Sendable {
    enum Code: String, Equatable, Sendable {
        case ownershipUnbound = "ownership_unbound"
        case ownerEnrollmentRequired = "owner_enrollment_required"
        case managerOwnerUnbound = "manager_owner_unbound"
        case hubOutdated = "hub_outdated"
    }

    var code: Code
    var title: LocalizedStringResource
    var why: LocalizedStringResource
    var nextStep: LocalizedStringResource

    static func forCode(_ code: String?) -> AgentSharingGuidance? {
        switch code {
        case Code.ownershipUnbound.rawValue:
            return AgentSharingGuidance(
                code: .ownershipUnbound,
                title: "Ask who this conversation belongs to [Agent Sharing]",
                why: "This hub has more than one person, and nobody is recorded for this conversation yet. [Agent Sharing]",
                nextStep: "Ask the person who manages this hub to assign it under Hub Admin › Sharing. [Agent Sharing]"
            )
        case Code.ownerEnrollmentRequired.rawValue:
            return AgentSharingGuidance(
                code: .ownerEnrollmentRequired,
                title: "Allow this device to share [Agent Sharing]",
                why: "This hub has more than one person, so a new device needs approval. [Agent Sharing]",
                nextStep: "Ask the person who manages this hub to allow it under Hub Admin › Devices. [Agent Sharing]"
            )
        case Code.managerOwnerUnbound.rawValue:
            return AgentSharingGuidance(
                code: .managerOwnerUnbound,
                title: "Turn on sharing for this assistant [Agent Sharing]",
                why: "Nobody is assigned to share this assistant's conversations yet. [Agent Sharing]",
                nextStep: "Ask the person who manages this hub to choose who can share this assistant's conversations, under Hub Admin › Sharing. [Agent Sharing]"
            )
        case Code.hubOutdated.rawValue:
            return AgentSharingGuidance(
                code: .hubOutdated,
                title: "Update Persona on this hub [Agent Sharing]",
                why: "This hub is running an older version that doesn't support sharing this conversation yet. [Agent Sharing]",
                nextStep: "Update Persona on the hub to the latest version, then check again. [Agent Sharing]"
            )
        default:
            return nil
        }
    }

    /// Plain-language title and body for each prerequisite shown in the open sheet's "Before you can share" list.
    static func prerequisiteTitle(for prerequisite: AgentSharePrerequisite, computer: String, site: AgentSharingSite?) -> LocalizedStringResource {
        switch prerequisite.kind {
        case .device:
            "Allow this device to share [Agent Sharing]"
        case .site:
            if site?.origin.isEmpty == false || site?.reason == "private_network" {
                "Sharing isn't available right now [Agent Sharing]"
            } else {
                "Set a sharing address [Agent Sharing]"
            }
        case .claim:
            "Confirm this conversation is yours [Agent Sharing]"
        case .ownership:
            "Ask who this conversation belongs to [Agent Sharing]"
        case .assistant:
            "Turn on sharing for this assistant [Agent Sharing]"
        case .offline:
            "Turn on \(computer) [Agent Sharing]"
        case .outdated:
            "Update Persona on \(computer) [Agent Sharing]"
        case .mesh, .notOwner, .unsupported:
            "This conversation can't be shared [Agent Sharing]"
        case .empty:
            "Nothing here can be shared yet [Agent Sharing]"
        case .unavailable:
            prerequisite.reason == Code.hubOutdated.rawValue
                ? "Update Persona on this hub [Agent Sharing]"
                : "Sharing isn't available right now [Agent Sharing]"
        }
    }

    static func prerequisiteBody(for prerequisite: AgentSharePrerequisite, computer: String) -> LocalizedStringResource {
        switch prerequisite.kind {
        case .device:
            "This hub has more than one person, so a new device needs approval. Ask the person who manages this hub to allow it under Hub Admin › Devices. [Agent Sharing]"
        case .site:
            "Ask the person who manages this hub to set a sharing address. [Agent Sharing]"
        case .claim:
            "It was started outside the Persona app, so Persona checks with you before sharing it. [Agent Sharing]"
        case .ownership:
            "This hub has more than one person, and nobody is recorded for this conversation yet. Ask the person who manages this hub to assign it under Hub Admin › Sharing. [Agent Sharing]"
        case .assistant:
            "Ask the person who manages this hub to choose who can share this assistant's conversations, under Hub Admin › Sharing. [Agent Sharing]"
        case .offline:
            "This conversation is on \(computer), which is offline. Sharing reads it from there. [Agent Sharing]"
        case .outdated:
            "Sharing this conversation needs a newer version of Persona on that computer. [Agent Sharing]"
        case .mesh:
            "Sharing isn't available yet for computers connected through another hub. [Agent Sharing]"
        case .empty:
            "Everything in this conversation is kept out of shared links, such as private context and automated messages. [Agent Sharing]"
        case .notOwner:
            "Only the person this conversation belongs to can share it. [Agent Sharing]"
        case .unsupported:
            errorResource(for: prerequisite.reason ?? "source_unsupported")
        case .unavailable:
            switch prerequisite.reason {
            case Code.hubOutdated.rawValue:
                "This hub needs an update before assistant conversations can be shared. Update Persona on the hub, then try again. [Agent Sharing]"
            case "member_hub":
                "This hub is linked to another hub. Open this conversation on that hub to share it. [Agent Sharing]"
            default:
                "Persona couldn't reach the part of the hub that makes links. Try again in a moment. [Agent Sharing]"
            }
        }
    }

    /// Plain-language copy for sharing-site save errors (`PUT /api/v1/sharing/site`).
    static func siteErrorResource(for code: String?) -> LocalizedStringResource {
        switch code.flatMap(AgentSharingSiteErrorCode.init(rawValue:)) {
        case .invalid:
            "Enter a web address such as https://persona.example.com, without a path. [Agent Sharing]"
        case .privateAddress:
            "Enter an address people on the internet can open, such as https://persona.example.com. Private or local network addresses can't be opened outside your network. [Agent Sharing]"
        case .sameAsApp:
            "Use a different address from the one Persona opens at, so shared pages stay apart from your account. [Agent Sharing]"
        case .conflict:
            "This address is already used for published pages or previews on this hub. Choose another one. [Agent Sharing]"
        case .privateNetwork:
            "Sharing links are off because this hub only works on your private network. [Agent Sharing]"
        case .config:
            "The sharing address is set in the hub's configuration file. Change it there. [Agent Sharing]"
        case .memberHub:
            "This hub is linked to another hub. Set the sharing address on that hub. [Agent Sharing]"
        case .needsAdmin:
            "Only the person who manages this hub can change it. [Agent Sharing]"
        case .unavailable, nil:
            "Couldn't save the address. Check the connection and try again. [Agent Sharing]"
        }
    }

    static func siteErrorText(for code: String?) -> String {
        String(localized: siteErrorResource(for: code))
    }

    static let siteUnready: LocalizedStringResource =
        "A sharing address is set, but the hub can't open shared pages yet. Ask the person who manages this hub to update it. [Agent Sharing]"

    static func siteReadOnlyResource(for reason: String?) -> LocalizedStringResource {
        switch reason {
        case "config", "private_network", "member_hub":
            siteErrorResource(for: reason.map { "site_\($0)" })
        case "unavailable":
            "Sharing isn't available right now [Agent Sharing]"
        default:
            "Only the person who manages this hub can change it. [Agent Sharing]"
        }
    }

    /// Plain-language reason displayed beside a disabled Create link / Save changes button.
    static func blockerResource(for blocker: AgentSharingModel.SaveBlocker) -> LocalizedStringResource {
        switch blocker {
        case .incomplete:
            "Persona couldn't read the whole conversation. Check again before sharing. [Agent Sharing]"
        case .stale:
            "The conversation changed. Check again to continue. [Agent Sharing]"
        case .unselected:
            "Choose at least one message. [Agent Sharing]"
        case .pickFrom:
            "Pick the message to start from. [Agent Sharing]"
        case .unchanged:
            "Nothing changed yet. [Agent Sharing]"
        case .cannotWiden:
            "This change needs the conversation to be readable now. [Agent Sharing]"
        case .empty:
            "Nothing in this selection can be shared. [Agent Sharing]"
        }
    }

    /// Maps structural server/client sharing codes to plain-language localized messages without leaking raw error text.
    static func errorResource(for code: String?) -> LocalizedStringResource {
        guard let code, !code.isEmpty else {
            return "Couldn't load or save sharing. Check the connection and retry. [Agent Sharing]"
        }
        switch code {
        case "ownership_unbound":
            return "This hub has more than one person, and nobody is recorded for this conversation yet. Ask the person who manages this hub to assign it under Hub Admin › Sharing. [Agent Sharing]"
        case "owner_enrollment_required":
            return "This hub has more than one person, so a new device needs approval. Ask the person who manages this hub to allow it under Hub Admin › Devices. [Agent Sharing]"
        case "manager_owner_unbound":
            return "Ask the person who manages this hub to choose who can share this assistant's conversations, under Hub Admin › Sharing. [Agent Sharing]"
        case "empty_after_filter":
            return "Nothing here can be shared yet. Everything in this conversation is kept out of shared links. [Agent Sharing]"
        case "conversation_cleared":
            return "Future sharing paused because the conversation was cleared with /clear. [Agent Sharing]"
        case "conversation_archived":
            return "Future sharing paused because the conversation was archived. [Agent Sharing]"
        case "hub_outdated":
            return "This hub needs an update before assistant conversations can be shared. Update Persona on the hub, then try again. [Agent Sharing]"
        case "not_owner":
            return "Only the person this conversation belongs to can share it. [Agent Sharing]"
        case "source_unsupported", "source_incomplete":
            return "This kind of conversation can't be shared. [Agent Sharing]"
        case "source_limit":
            return "This conversation exceeds secure sharing limits. [Agent Sharing]"
        case "node_outdated":
            return "Sharing this conversation needs a newer version of Persona on that computer. [Agent Sharing]"
        case "machine_offline":
            return "The computer this conversation is on is offline. You can still take messages off or stop sharing. [Agent Sharing]"
        case "mesh_machine_unsupported":
            return "Sharing isn't available yet for computers connected through another hub. [Agent Sharing]"
        case "source_changed":
            return "The conversation changed while claiming ownership. Try again. [Agent Sharing]"
        case "ownership_conflict":
            return "Someone else already shared this conversation as theirs. Check again to continue. [Agent Sharing]"
        case "member_hub":
            return "This hub is linked to another hub. Open this conversation on that hub to share it. [Agent Sharing]"
        case "authority_unavailable":
            return "To add messages or turn options on, the conversation has to be readable now. You can still take messages off or stop sharing. [Agent Sharing]"
        case "manager_unsupported":
            return "This assistant doesn't support sharing yet. [Agent Sharing]"
        case "public_origin_unavailable":
            return "Sharing needs an internet address that reaches this hub. [Agent Sharing]"
        case "share_link_unrecoverable":
            return "Couldn't retrieve a copy of this link. Your previously shared links were kept. [Agent Sharing]"
        case "insecure_transport_ack_required":
            return "This sharing address uses HTTP. Try again to create the link anyway. [Agent Sharing]"
        case "scope_changed":
            return "The connection or assistant changed. Close this sheet and reopen it for the current conversation. [Agent Sharing]"
        case "lost", "creation_uncertain", "creation_already_committed", "idempotency_conflict":
            return "Couldn't confirm the link was made. Check the links above before making another one. [Agent Sharing]"
        case "unavailable":
            return "Sharing isn't available right now. Persona couldn't reach the part of the hub that makes links. [Agent Sharing]"
        default:
            if code.contains("conflict") || code.contains("expired") || code.contains("changed") || code.contains("stale") {
                return "Sharing changed elsewhere or this snapshot expired. Refresh and try again. [Agent Sharing]"
            }
            return "Couldn't load or save sharing. Check the connection and retry. [Agent Sharing]"
        }
    }

    static func errorText(for code: String?) -> String {
        String(localized: errorResource(for: code))
    }

    static func omissionResource(for code: String) -> LocalizedStringResource {
        switch code {
        case "unknown_provenance":
            return "Messages Persona couldn't trace to you or the assistant [Agent Sharing]"
        case "unfinished_turn":
            return "Reply still in progress (wait for it to finish, then refresh) [Agent Sharing]"
        case "unassociated_execution":
            return "Tool output not linked to a message [Agent Sharing]"
        case "component_incomplete":
            return "External or incomplete tool records not stored inline [Agent Sharing]"
        case "component_limit":
            return "Records exceeding the 1 MB per-item limit [Agent Sharing]"
        case "unsupported_content":
            return "Unsupported item types (such as search cards or subagent events) [Agent Sharing]"
        case "context_snapshot":
            return "Context snapshots and injected system context [Agent Sharing]"
        case "forwarded_content":
            return "Forwarded originals and attached context [Agent Sharing]"
        case "relayed_turn":
            return "Relayed messages and their replies [Agent Sharing]"
        case "tool_output":
            return "Tool calls, results, and intermediate work [Agent Sharing]"
        case "unattended_turn":
            return "Unattended or background turns [Agent Sharing]"
        case "compaction_summary":
            return "Context compaction summaries [Agent Sharing]"
        case "card_or_approval":
            return "Approval and interactive cards [Agent Sharing]"
        case "delegation_brief":
            return "Internal delegation brief [Agent Sharing]"
        case "incomplete_or_unclosed":
            return "Truncated or unclosed content [Agent Sharing]"
        default:
            return "Other content that can't be shared [Agent Sharing]"
        }
    }

    static func omissionText(for code: String) -> String {
        String(localized: omissionResource(for: code))
    }

    static func omissionLine(for code: String, count: Int?) -> String {
        let label = omissionText(for: code)
        if let count, count > 0 {
            return String(localized: "\(label) (\(count)) [Agent Sharing]")
        }
        return label
    }

    static func pauseReasonResource(for reason: String?) -> LocalizedStringResource {
        switch reason {
        case "conversation_cleared":
            return "Future sharing paused because the conversation was cleared with /clear. Sealed history is kept; save with future messages on to resume. [Agent Sharing]"
        case "conversation_archived":
            return "Future sharing paused because the conversation was archived. Sealed history is kept. [Agent Sharing]"
        case "source_changed":
            return "Future sharing paused because the conversation was edited, rewound, or changed. Sealed history is kept; save with future messages on to resume. [Agent Sharing]"
        default:
            return "New messages stopped because the conversation changed or reached a limit. Earlier messages stay on the link; turn on new messages and save to resume. [Agent Sharing]"
        }
    }

    /// Uses the hub's bounded localized HTTP warning when valid, falling back to local copy.
    static func transportWarning(_ raw: String?) -> String {
        if let trimmed = raw?.trimmingCharacters(in: .whitespacesAndNewlines), !trimmed.isEmpty, trimmed.count <= 1000 {
            return trimmed
        }
        return String(localized: "This sharing address uses HTTP, so the link and messages travel without encryption. [Agent Sharing]")
    }
}

/// Extension point inside the sharing sheet's ownership flow for delegated-session
/// pending-claim preview and explicit candidate confirmation.
nonisolated enum AgentSharingOwnershipExtensionSlot: Equatable, Sendable {
    case none
    case candidateClaim
}
