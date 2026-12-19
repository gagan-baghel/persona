import Foundation
import Testing
@testable import Persona
import PersonaWire

/// Regression tests for iPhone Duo fold/unfold state preservation (#22225):
/// 1. `PadSettingsPresentation` latches `.fullScreenCover` vs `.sheet` while Settings is presented in Merged layout.
/// 2. `FoldNavigationCarryover` preserves active Places, Assistant-pushed Agent chats, and Sidebar-selected Agents
///    across `ShellView` <-> `SidebarRoot` tree swaps without letting departing trees erase carryover state.
@MainActor struct TreeSwapFoldTests {
    private let agentKey = SessionKey(machineID: "mac", sessionID: "agent-1")

    // MARK: PadSettingsPresentation

    @Test func padSettingsLatchesFullScreenCoverAcrossFoldInMergedLayout() {
        var presentation = PadSettingsPresentation()
        // Closed on open Duo (phone + regular): prefers fullScreenCover.
        #expect(presentation.activeMode(isPhone: true, isRegularWidth: true) == .fullScreenCover)

        // Open Settings on open Duo -> latches fullScreenCover.
        presentation.update(isPresented: true, isPhone: true, isRegularWidth: true)
        #expect(presentation.latched == .fullScreenCover)

        // Fold Duo to compact while Settings stays open -> stays latched on fullScreenCover (never swaps modifiers).
        #expect(presentation.activeMode(isPhone: true, isRegularWidth: false) == .fullScreenCover)

        // Dismiss Settings -> latch clears; next open on folded Duo uses sheet.
        presentation.update(isPresented: false, isPhone: true, isRegularWidth: false)
        #expect(presentation.latched == nil)
        #expect(presentation.activeMode(isPhone: true, isRegularWidth: false) == .sheet)
    }

    @Test func padSettingsLatchesSheetAcrossUnfoldInMergedLayout() {
        var presentation = PadSettingsPresentation()
        // Open Settings on folded Duo (phone + compact) -> latches sheet.
        presentation.update(isPresented: true, isPhone: true, isRegularWidth: false)
        #expect(presentation.activeMode(isPhone: true, isRegularWidth: false) == .sheet)

        // Unfold Duo to regular while Settings stays open -> stays latched on sheet.
        #expect(presentation.activeMode(isPhone: true, isRegularWidth: true) == .sheet)

        // Dismiss Settings -> latch clears; next open on unfolded Duo uses fullScreenCover.
        presentation.update(isPresented: false, isPhone: true, isRegularWidth: true)
        #expect(presentation.latched == nil)
        #expect(presentation.activeMode(isPhone: true, isRegularWidth: true) == .fullScreenCover)
    }

    @Test func iPadAlwaysUsesSheetRegardlessOfWidthClass() {
        var presentation = PadSettingsPresentation()
        #expect(presentation.activeMode(isPhone: false, isRegularWidth: true) == .sheet)
        #expect(presentation.activeMode(isPhone: false, isRegularWidth: false) == .sheet)
        presentation.update(isPresented: true, isPhone: false, isRegularWidth: true)
        #expect(presentation.latched == .sheet)
    }

    // MARK: FoldNavigationCarryover

    @Test func activePlaceSurvivesShellToSidebarUnfoldAndSidebarToShellFold() {
        var carryover = FoldNavigationCarryover()
        let shellTree = UUID()
        let sidebarTree = UUID()
        let foldedTree = UUID()

        // ShellView opens Inbox.
        carryover.recordPlace(.inbox, tree: shellTree, shown: shellTree)
        #expect(carryover.place == .inbox)

        // Unfold to SidebarRoot: departing ShellView teardown is ignored.
        carryover.recordPlace(nil, tree: shellTree, shown: sidebarTree)
        carryover.clearAssistant(tree: shellTree, shown: sidebarTree)
        #expect(carryover.place == .inbox)

        // Newly mounted SidebarRoot consumes Inbox and takes ownership.
        let unfoldRestore = carryover.consumeAssistantRestore(for: sidebarTree, shown: sidebarTree)
        let secondUnfold = carryover.consumeAssistantRestore(for: sidebarTree, shown: sidebarTree)
        #expect(unfoldRestore == .init(place: .inbox, agent: nil))
        #expect(secondUnfold == nil)

        // Switch to Health in SidebarRoot, then fold back to ShellView.
        carryover.recordPlace(.health, tree: sidebarTree, shown: sidebarTree)
        carryover.recordPlace(nil, tree: sidebarTree, shown: foldedTree) // departing SidebarRoot ignored
        let foldRestore = carryover.consumeAssistantRestore(for: foldedTree, shown: foldedTree)
        #expect(foldRestore == .init(place: .health, agent: nil))
    }

    @Test func assistantPushedAgentSurvivesUnfoldAndFoldWithAndWithoutUnderlyingPlace() {
        var carryover = FoldNavigationCarryover()
        let treeA = UUID()
        let treeB = UUID()
        let treeC = UUID()

        // In ShellView: Inbox (depth 1) -> pushed Agent chat (depth 2).
        carryover.recordPlace(.inbox, tree: treeA, shown: treeA)
        carryover.recordAssistantAgent(key: agentKey, manager: "mgr-1", depth: 2, tree: treeA, shown: treeA)

        // Unfold to SidebarRoot: departing tree path clear (depth 0) is rejected.
        carryover.assistantPathDepthChanged(0, tree: treeA, shown: treeB)
        let toSidebar = carryover.consumeAssistantRestore(for: treeB, shown: treeB)
        #expect(toSidebar?.place == .inbox)
        #expect(toSidebar?.agent == .init(key: agentKey, manager: "mgr-1", depth: 2))

        // SidebarRoot places Inbox as root and pushes the Agent at depth 1.
        carryover.recordPlace(.inbox, tree: treeB, shown: treeB)
        carryover.recordAssistantAgent(key: agentKey, manager: "mgr-1", depth: 1, tree: treeB, shown: treeB)

        // Fold back to ShellView -> preserves both Inbox and the pushed Agent chat.
        let toShell = carryover.consumeAssistantRestore(for: treeC, shown: treeC)
        #expect(toShell?.place == .inbox)
        #expect(toShell?.agent == .init(key: agentKey, manager: "mgr-1", depth: 1))

        // User pops back from the pushed Agent in ShellView -> clears assistantAgent while keeping Inbox.
        carryover.recordAssistantAgent(key: agentKey, manager: "mgr-1", depth: 2, tree: treeC, shown: treeC)
        carryover.assistantPathDepthChanged(1, tree: treeC, shown: treeC)
        #expect(carryover.assistantAgent == nil && carryover.place == .inbox)
    }

    @Test func directionAgentCarriesItsOriginIntoTheNextTree() {
        var carryover = FoldNavigationCarryover()
        let wideTree = UUID()
        let compactTree = UUID()
        carryover.recordAssistantAgent(key: agentKey, manager: nil, depth: 1, fromDirection: true,
                                      tree: wideTree, shown: wideTree)

        carryover.dismissDirectionAgent(agentKey, tree: wideTree, shown: compactTree)
        let restore = carryover.consumeAssistantRestore(for: compactTree, shown: compactTree)
        #expect(restore?.agent == .init(key: agentKey, manager: nil, depth: 1, fromDirection: true))
        #expect(restore?.place == nil)

        carryover.dismissDirectionAgent(agentKey, tree: compactTree, shown: compactTree)
        #expect(carryover.assistantAgent == nil)
    }

    @Test func sidebarSelectedAgentCarriesIntoShellOnFold() {
        var carryover = FoldNavigationCarryover()
        let sidebarTree = UUID()
        let shellTree = UUID()

        // User was on a Place, then picked an Agent in SidebarRoot's Merged sidebar.
        carryover.recordPlace(.knowledge, tree: sidebarTree, shown: sidebarTree)
        carryover.recordSidebarAgent(agentKey, tree: sidebarTree, shown: sidebarTree)
        #expect(carryover.place == nil && carryover.assistantAgent == nil)
        #expect(carryover.sidebarAgent == agentKey)

        // Fold to ShellView: departing SidebarRoot teardown is ignored; ShellView receives sidebarAgent.
        carryover.recordSidebarAgent(nil, tree: sidebarTree, shown: shellTree)
        let first = carryover.consumeSidebarAgent(for: shellTree, shown: shellTree)
        let second = carryover.consumeSidebarAgent(for: shellTree, shown: shellTree)
        #expect(first == agentKey)
        #expect(second == nil)
    }

    @Test func unfoldingFromAgentsTabDoesNotResurrectStaleAssistantPlace() {
        var carryover = FoldNavigationCarryover()
        let shellTree = UUID()
        let sidebarTree = UUID()

        carryover.recordPlace(.todos, tree: shellTree, shown: shellTree)
        carryover.claimAssistantWithoutRestore(for: sidebarTree, shown: sidebarTree)
        #expect(carryover.place == nil && carryover.assistantAgent == nil)
        let restored = carryover.consumeAssistantRestore(for: sidebarTree, shown: sidebarTree)
        #expect(restored == nil)
    }

    @Test func messagesPlaceSignalsShellViewTabSelectionOnFold() {
        var carryover = FoldNavigationCarryover()
        let sidebarTree = UUID()
        let shellTree = UUID()

        carryover.recordPlace(.messages, tree: sidebarTree, shown: sidebarTree)
        #expect(carryover.pendingMessagesPlace(for: shellTree, shown: shellTree))
        carryover.claimAssistantWithoutRestore(for: shellTree, shown: shellTree)
        #expect(!carryover.pendingMessagesPlace(for: shellTree, shown: shellTree))
    }

    @Test func clearAllAndExplicitBackOutPreventResurrectingClosedPages() {
        var carryover = FoldNavigationCarryover()
        let treeA = UUID()
        let treeB = UUID()

        carryover.recordPlace(.machines, tree: treeA, shown: treeA)
        carryover.clearAssistant(tree: treeA, shown: treeA)
        let afterBack = carryover.consumeAssistantRestore(for: treeB, shown: treeB)
        #expect(afterBack == nil)

        carryover.recordPlace(.space("work"), tree: treeB, shown: treeB)
        carryover.clearAll()
        let treeC = UUID()
        let afterClear = carryover.consumeAssistantRestore(for: treeC, shown: treeC)
        #expect(afterClear == nil)
    }
}
