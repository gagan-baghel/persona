import Foundation

// Shared pure eligibility and historical branch projection rules
// (spec/fixtures/rewind-edit/eligibility.json & branch_view.json, #18238).

nonisolated enum RewindEditActionLabel: String, Codable, Hashable, Sendable {
    case edit
    case editAsNew = "edit_as_new"
    case none
}

nonisolated enum RewindEditBlockReason: String, Codable, Hashable, Sendable {
    case archived
    case readOnly = "read_only"
    case guest
    case nonUserItem = "non_user_item"
    case unsupported
    case retiredSegment = "retired_segment"
    case beforeCompact = "before_compact"
    case offline
    case switching
    case needsYou = "needs_you"
    case working
    case queued
    case imageOnly = "image_only"
    case imagesUnsupported = "images_unsupported"

    /// Whether this block is transient (session can edit in place once idle/online again).
    var isTransient: Bool {
        switch self {
        case .offline, .switching, .needsYou, .working, .queued: true
        default: false
        }
    }

    /// Plain-language short reason for toasts and confirmation dialogs.
    var localizedLabel: String {
        switch self {
        case .offline: StateName.notRunning.text
        case .needsYou: StateName.needsYou.text
        case .working: StateName.working.text
        case .switching: String(localized: "Switching [Rewind Edit]")
        case .queued: String(localized: "Queued [Rewind Edit]")
        case .beforeCompact: String(localized: "Before summary [Rewind Edit]")
        case .retiredSegment: String(localized: "Earlier engine [Rewind Edit]")
        case .unsupported: String(localized: "Not supported [Rewind Edit]")
        case .archived: String(localized: "Archived [Rewind Edit]")
        case .readOnly: String(localized: "View only [Rewind Edit]")
        case .guest: String(localized: "Guest conversation [Rewind Edit]")
        case .nonUserItem: String(localized: "Not editable [Rewind Edit]")
        case .imageOnly: String(localized: "Image only [Rewind Edit]")
        case .imagesUnsupported: String(localized: "Images not supported [Rewind Edit]")
        }
    }
}

nonisolated enum RewindEditConfirmNotice: String, Codable, Hashable, Sendable {
    case agentConversation = "agent_conversation"
    case assistantBaseline = "assistant_baseline"
}

nonisolated struct RewindEditSessionInput: Codable, Hashable, Sendable {
    var sessionID: String
    var assistant: Bool
    var assistantKind: String?
    var agent: String?
    var sourceKind: String?
    var isSubagent: Bool?
    var guest: Bool?
    var archived: Bool?
    var readOnly: Bool?
    var state: String?
    var starting: Bool?
    var pendingInteractions: Int?
    var hasQueuedMessages: Bool?
    var hasPendingInput: Bool?
    var switching: Bool?
    var localSending: Bool?
    var capabilities: SessionCapabilities?

    enum CodingKeys: String, CodingKey {
        case assistant, agent, guest, archived, state, starting, switching, capabilities
        case sessionID = "session_id"
        case assistantKind = "assistant_kind"
        case sourceKind = "source_kind"
        case isSubagent = "is_subagent"
        case readOnly = "read_only"
        case pendingInteractions = "pending_interactions"
        case hasQueuedMessages = "has_queued_messages"
        case hasPendingInput = "has_pending_input"
        case localSending = "local_sending"
    }
}

nonisolated struct RewindEditItemInput: Codable, Hashable, Sendable {
    var id: String
    var role: String
    var kind: String
    var text: String?
    var hasImages: Bool?
    var imageOnly: Bool?
    var queued: Bool?
    var wake: Bool?
    var from: String?
    var injected: Bool?
    var sourceKind: String?
    var beforeCompact: Bool?
    var retiredSegment: Bool?

    enum CodingKeys: String, CodingKey {
        case id, role, kind, text, queued, wake, from, injected
        case hasImages = "has_images"
        case imageOnly = "image_only"
        case sourceKind = "source_kind"
        case beforeCompact = "before_compact"
        case retiredSegment = "retired_segment"
    }
}

nonisolated struct RewindEditEligibilityInput: Codable, Hashable, Sendable {
    var viewerRole: String
    var session: RewindEditSessionInput
    var item: RewindEditItemInput

    enum CodingKeys: String, CodingKey {
        case session, item
        case viewerRole = "viewer_role"
    }
}

nonisolated struct RewindEditEligibility: Codable, Hashable, Sendable {
    var showEditAction: Bool
    var actionLabel: RewindEditActionLabel
    var canEditInPlace: Bool
    var canRewind: Bool
    var canRewindCode: Bool
    var blockReason: RewindEditBlockReason?
    var confirmNotice: RewindEditConfirmNotice?

    enum CodingKeys: String, CodingKey {
        case showEditAction = "show_edit_action"
        case actionLabel = "action_label"
        case canEditInPlace = "can_edit_in_place"
        case canRewind = "can_rewind"
        case canRewindCode = "can_rewind_code"
        case blockReason = "block_reason"
        case confirmNotice = "confirm_notice"
    }

    private static func denied(_ reason: RewindEditBlockReason) -> Self {
        Self(showEditAction: false, actionLabel: .none, canEditInPlace: false,
             canRewind: false, canRewindCode: false, blockReason: reason, confirmNotice: nil)
    }

    private static func editAsNew(_ reason: RewindEditBlockReason, imageOnly: Bool) -> Self {
        Self(showEditAction: !imageOnly, actionLabel: imageOnly ? .none : .editAsNew, canEditInPlace: false,
             canRewind: false, canRewindCode: false, blockReason: reason, confirmNotice: nil)
    }

    private static func transientBlocked(_ reason: RewindEditBlockReason, imageOnly: Bool) -> Self {
        Self(showEditAction: !imageOnly, actionLabel: imageOnly ? .none : .edit, canEditInPlace: false,
             canRewind: false, canRewindCode: false, blockReason: reason, confirmNotice: nil)
    }

    /// Evaluates edit / rewind eligibility per `spec/fixtures/rewind-edit/eligibility.json`.
    static func evaluate(_ input: RewindEditEligibilityInput) -> Self {
        let s = input.session
        let it = input.item
        let caps = s.capabilities
        let imageOnly = it.imageOnly == true

        if s.archived == true { return denied(.archived) }
        if input.viewerRole != "full" || s.readOnly == true || (caps != nil && caps?.send == false) {
            return denied(.readOnly)
        }
        if s.guest == true { return editAsNew(.guest, imageOnly: imageOnly) }

        let isUser = it.role == "user"
            && it.queued != true
            && it.wake != true
            && (it.from ?? "").isEmpty
            && it.injected != true
            && (it.sourceKind ?? "").isEmpty
            && (it.kind == "text" || imageOnly)
        if !isUser { return denied(.nonUserItem) }

        let rewindSupported: Bool
        if s.isSubagent == true || s.sessionID.contains("@") {
            rewindSupported = false
        } else if s.assistant {
            rewindSupported = caps?.rewind == true
        } else if let declared = caps?.rewind {
            rewindSupported = declared
        } else {
            rewindSupported = (s.sourceKind == nil || s.sourceKind?.isEmpty == true)
                && (s.agent == nil || s.agent == "claude")
        }
        if !rewindSupported { return editAsNew(.unsupported, imageOnly: imageOnly) }

        if it.retiredSegment == true { return editAsNew(.retiredSegment, imageOnly: imageOnly) }
        if it.beforeCompact == true { return editAsNew(.beforeCompact, imageOnly: imageOnly) }

        // An idle assistant conversation is listed offline (not running) while its headless process is released, and
        // still rewinds and edits; one that is starting is Working (#22457, `assistant-offline/eligibility.json`).
        if !s.assistant && (s.state == "offline" || s.starting == true) { return transientBlocked(.offline, imageOnly: imageOnly) }
        if s.switching == true { return transientBlocked(.switching, imageOnly: imageOnly) }
        if s.state == "needs_you" || (s.pendingInteractions ?? 0) > 0 { return transientBlocked(.needsYou, imageOnly: imageOnly) }
        if s.state == "working" || s.localSending == true || (s.assistant && s.starting == true) {
            return transientBlocked(.working, imageOnly: imageOnly)
        }
        if s.hasQueuedMessages == true || s.hasPendingInput == true { return transientBlocked(.queued, imageOnly: imageOnly) }

        let canCode: Bool
        if s.assistant {
            canCode = false
        } else if let declaredCode = caps?.rewindCode {
            canCode = declaredCode
        } else {
            canCode = caps == nil || caps?.rewind == nil || caps?.rewind == false
        }

        let notice: RewindEditConfirmNotice = s.assistant ? .assistantBaseline : .agentConversation
        let editInPlace = caps?.editInPlace == true

        if imageOnly {
            return Self(
                showEditAction: false,
                actionLabel: .none,
                canEditInPlace: false,
                canRewind: editInPlace,
                canRewindCode: editInPlace ? canCode : false,
                blockReason: .imageOnly,
                confirmNotice: editInPlace ? notice : nil
            )
        }
        if it.hasImages == true && !editInPlace {
            return Self(
                showEditAction: true,
                actionLabel: .editAsNew,
                canEditInPlace: false,
                canRewind: true,
                canRewindCode: canCode,
                blockReason: .imagesUnsupported,
                confirmNotice: notice
            )
        }
        return Self(
            showEditAction: true,
            actionLabel: .edit,
            canEditInPlace: true,
            canRewind: true,
            canRewindCode: canCode,
            blockReason: nil,
            confirmNotice: notice
        )
    }

    /// Evaluates eligibility for a live `Session` + `Item` inside the current transcript. `localSending`: this device is
    /// sending to the conversation (or rewinding it); `localQueued`: this device's outbox holds a message waiting to go.
    static func evaluate(session: Session?, item: Item, items: [Item],
                         viewerRole: String = "full", localSending: Bool = false, localQueued: Bool = false) -> Self {
        guard let session else { return denied(.unsupported) }
        let entry = item.id.split(separator: "#").first.map(String.init) ?? item.id
        let sameEntry = items.filter { ($0.id.split(separator: "#").first.map(String.init) ?? $0.id) == entry }
        let hasBinaryImage = sameEntry.contains { $0.role == "user" && $0.kind == .image && $0.toolUseID == nil }
            || (item.role == "user" && item.kind == .image && item.toolUseID == nil)
        let hasText = sameEntry.contains { $0.role == "user" && $0.kind == .text && !($0.text ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
            || (item.role == "user" && item.kind == .text && !(item.text ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
        let imageOnly = hasBinaryImage && !hasText
        let hasTextNoteImages = (item.text ?? "").contains("<attached_images>")
        let isInjected = Injected.of(item) != nil
        let sourceKind = MessageSource.of(item)?.kind ?? ""
        let isLoopTick = item.role == "user" && item.kind == .text && (item.text ?? "").hasPrefix("/loop")
        let isGuest = session.guest == true || session.origin == "guest" || session.assistantSpace == "guest"
        // A running compaction is Working, as on the web (#22457); only a waiting undelivered message is still on its way.
        let isBusy = localSending || session.compaction?.state == .running
        let hasQueued = session.ownQueuedCount > 0 || session.hasWaitingUndelivered || localQueued
        let hasPendingInput = session.pendingInput == true
        let readOnly = !session.canSend || session.isStopped || session.isTerminalOnly
        let itemInput = RewindEditItemInput(
            id: item.id,
            role: item.role,
            kind: item.kind.rawValue,
            text: item.text,
            hasImages: hasBinaryImage || hasTextNoteImages,
            imageOnly: imageOnly,
            queued: item.queued,
            wake: item.wake,
            from: isLoopTick ? "/loop" : item.from,
            injected: isInjected,
            sourceKind: sourceKind,
            beforeCompact: item.beforeCompact,
            retiredSegment: item.retiredSegment
        )
        let sessionInput = RewindEditSessionInput(
            sessionID: session.sessionID,
            assistant: session.assistant,
            assistantKind: nil,
            agent: session.agent,
            sourceKind: session.sourceKind,
            isSubagent: session.isSubagent,
            guest: isGuest,
            archived: session.archived,
            readOnly: readOnly,
            state: session.state.rawValue,
            starting: session.starting,
            pendingInteractions: session.pendingInteractions,
            hasQueuedMessages: hasQueued,
            hasPendingInput: hasPendingInput,
            switching: session.switching == true,
            localSending: isBusy,
            capabilities: session.capabilities
        )
        return evaluate(RewindEditEligibilityInput(viewerRole: viewerRole, session: sessionInput, item: itemInput))
    }

    /// Whether a terminal Claude session needs the post-rewind settle delay + `clear_draft` (#4605).
    static func needsTerminalDraftSettle(_ session: Session?) -> Bool {
        guard let session, !session.assistant else { return false }
        return (session.sourceKind == nil || session.sourceKind?.isEmpty == true)
            && (session.agent == nil || session.agent == "claude")
    }

    /// Counts user turns and hidden background/relayed turns after `messageID` for the inline notice.
    static func turnsAfterMessage(_ items: [Item], messageID: String) -> (turnsAfter: Int, backgroundTurnsAfter: Int) {
        let targetEntry = messageID.split(separator: "#").first.map(String.init) ?? messageID
        var seenTarget = false
        var pastTarget = false
        var turnsAfter = 0
        var backgroundTurnsAfter = 0
        var lastEntry = ""
        for it in items {
            let entry = it.id.split(separator: "#").first.map(String.init) ?? it.id
            if !seenTarget {
                if it.id == messageID || entry == targetEntry { seenTarget = true }
                continue
            }
            if !pastTarget {
                if entry == targetEntry { continue }
                pastTarget = true
            }
            guard it.role == "user", it.queued != true,
                  it.kind == .text || (it.kind == .image && it.toolUseID == nil) else { continue }
            if entry == lastEntry { continue }
            lastEntry = entry
            let isBackground = it.wake == true || !(it.from ?? "").isEmpty
                || Injected.of(it) != nil || MessageSource.of(it) != nil
            if isBackground {
                backgroundTurnsAfter += 1
            } else {
                turnsAfter += 1
            }
        }
        return (turnsAfter, backgroundTurnsAfter)
    }
}

nonisolated extension Session {
    /// One of the owner's undelivered messages is waiting to be sent again by itself (a failed one gave up): it holds
    /// rewind and in-place edit as Queued (#22457).
    var hasWaitingUndelivered: Bool { (undelivered ?? []).contains { $0.state == "waiting" } }
}

// MARK: - Historical branch view projection (spec/fixtures/rewind-edit/branch_view.json)

nonisolated struct BranchSelection: Codable, Hashable, Sendable {
    var groupID: String
    var branchID: String

    enum CodingKeys: String, CodingKey {
        case groupID = "group_id"
        case branchID = "branch_id"
    }
}

nonisolated struct BranchSwitcherState: Codable, Hashable, Sendable {
    var groupID: String
    var currentIndex: Int
    var total: Int
    var canPrev: Bool
    var canNext: Bool

    enum CodingKeys: String, CodingKey {
        case total
        case groupID = "group_id"
        case currentIndex = "current_index"
        case canPrev = "can_prev"
        case canNext = "can_next"
    }
}

nonisolated struct BranchBannerState: Codable, Hashable, Sendable {
    var versionIndex: Int
    var total: Int
    var returnVersionIndex: Int

    enum CodingKeys: String, CodingKey {
        case total
        case versionIndex = "version_index"
        case returnVersionIndex = "return_version_index"
    }
}

nonisolated struct TailDisclosureState: Codable, Hashable, Sendable {
    var count: Int
    var branchIDs: [String]

    enum CodingKeys: String, CodingKey {
        case count
        case branchIDs = "branch_ids"
    }
}

nonisolated struct BranchViewProjection: Equatable, Sendable {
    var viewingHistory: Bool
    var composerReadOnly: Bool
    var banner: BranchBannerState?
    var visibleItems: [Item]
    var visibleItemIDs: [String]
    var visibleFeed: [FeedItem]
    var visibleFeedIDs: [String]
    var switchers: [String: BranchSwitcherState]
    var tailDisclosure: TailDisclosureState?
    var activePayload: ConversationBranch?
}

nonisolated enum BranchView {
    private static func switcher(from group: BranchGroup) -> BranchSwitcherState {
        BranchSwitcherState(
            groupID: group.groupID,
            currentIndex: group.currentIndex,
            total: group.total,
            canPrev: group.currentIndex > 1,
            canNext: group.currentIndex < group.total
        )
    }

    private static func slicePrefix(_ items: [Item], anchorItemID: String) -> [Item] {
        guard !anchorItemID.isEmpty, let idx = items.firstIndex(where: { $0.id == anchorItemID }) else { return [] }
        return Array(items.prefix(idx + 1))
    }

    /// Projects active items/feed + optional selected historical branch per `spec/fixtures/rewind-edit/branch_view.json`.
    static func project(
        activeItems: [Item],
        activeFeed: [FeedItem],
        tailBranches: [BranchSummary],
        branchPayloads: [String: ConversationBranch],
        selectedBranch: BranchSelection?,
        conversationID: String = ""
    ) -> BranchViewProjection {
        let payload = selectedBranch.flatMap { branchPayloads[$0.branchID] }

        guard let selectedBranch, let payload else {
            var switchers: [String: BranchSwitcherState] = [:]
            for item in activeItems {
                if let group = item.branchGroup, group.total > 1 {
                    switchers[item.id] = switcher(from: group)
                }
            }
            let tailDisclosure = tailBranches.isEmpty
                ? nil
                : TailDisclosureState(count: tailBranches.count, branchIDs: tailBranches.map(\.branchID))
            return BranchViewProjection(
                viewingHistory: false,
                composerReadOnly: false,
                banner: nil,
                visibleItems: activeItems,
                visibleItemIDs: activeItems.map(\.id),
                visibleFeed: activeFeed,
                visibleFeedIDs: activeFeed.map(\.id),
                switchers: switchers,
                tailDisclosure: tailDisclosure,
                activePayload: nil
            )
        }

        let matchedGroup = activeItems.first { $0.branchGroup?.groupID == selectedBranch.groupID }?.branchGroup
        let anchorID = !payload.anchorItemID.isEmpty ? payload.anchorItemID : (matchedGroup?.anchorItemID ?? "")
        let prefix = slicePrefix(activeItems, anchorItemID: anchorID)
        let prefixIDs = Set(prefix.map(\.id))

        // Keep only active feed entries anchored inside the preserved prefix.
        let prefixEndTs = prefix.last?.ts
        let prefixFeed = activeFeed.filter { entry in
            if let afterID = entry.afterItemID { return prefixIDs.contains(afterID) }
            guard !prefix.isEmpty else { return false }
            if let endTs = prefixEndTs { return entry.at <= endTs }
            return false
        }

        let payloadItems = payload.items
        let payloadFeed = payload.feed.enumerated().map { idx, entry in
            entry.asFeedItem(items: payloadItems, conversationID: conversationID, index: idx)
        }
        let visibleItems = prefix + payloadItems
        let visibleFeed = prefixFeed + payloadFeed

        var switchers: [String: BranchSwitcherState] = [:]
        for item in prefix {
            if let group = item.branchGroup, group.total > 1 {
                switchers[item.id] = switcher(from: group)
            }
        }

        let total: Int
        let returnVersionIndex: Int
        var activeVersionIndex = payload.versionIndex
        if let matchedGroup, matchedGroup.total > 1 {
            total = matchedGroup.total
            returnVersionIndex = matchedGroup.currentIndex
            if let matchedVersion = matchedGroup.versions.first(where: { $0.branchID == selectedBranch.branchID }) {
                activeVersionIndex = matchedVersion.versionIndex
            }
            let rawTarget = payload.replacedItemID
            let rawPrefix = rawTarget.split(separator: "#").first.map(String.init) ?? rawTarget
            let targetItemID: String?
            if !rawTarget.isEmpty, payloadItems.contains(where: { $0.id == rawTarget }) {
                targetItemID = rawTarget
            } else if !rawTarget.isEmpty, let byEntry = payloadItems.first(where: { ($0.id.split(separator: "#").first.map(String.init) ?? $0.id) == rawPrefix })?.id {
                targetItemID = byEntry
            } else {
                targetItemID = payloadItems.first?.id ?? (rawTarget.isEmpty ? nil : rawTarget)
            }
            if let targetItemID {
                switchers[targetItemID] = BranchSwitcherState(
                    groupID: matchedGroup.groupID,
                    currentIndex: activeVersionIndex,
                    total: total,
                    canPrev: activeVersionIndex > 1,
                    canNext: activeVersionIndex < total
                )
            }
        } else {
            total = max(2, activeVersionIndex + 1)
            returnVersionIndex = total
        }

        return BranchViewProjection(
            viewingHistory: true,
            composerReadOnly: true,
            banner: BranchBannerState(
                versionIndex: activeVersionIndex,
                total: total,
                returnVersionIndex: returnVersionIndex
            ),
            visibleItems: visibleItems,
            visibleItemIDs: visibleItems.map(\.id),
            visibleFeed: visibleFeed,
            visibleFeedIDs: visibleFeed.map(\.id),
            switchers: switchers,
            tailDisclosure: nil,
            activePayload: payload
        )
    }

    /// Resolves clicking prev/next on a `BranchGroup` into either a `BranchSelection` or `nil` (current active version).
    static func selectVersion(in group: BranchGroup, targetIndex: Int) -> BranchSelection? {
        guard targetIndex >= 1, targetIndex <= group.total, targetIndex != group.currentIndex else { return nil }
        guard let entry = group.versions.first(where: { $0.versionIndex == targetIndex }),
              entry.current != true, let branchID = entry.branchID, !branchID.isEmpty else { return nil }
        return BranchSelection(groupID: group.groupID, branchID: branchID)
    }
}
